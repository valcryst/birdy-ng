package birdcfg

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"syscall"
)

var (
	errGlobTooBroad    = errors.New("include glob has too many matches")
	errGlobUnsupported = errors.New("unsupported include pattern")
)

// The classes glibc knows in the C locale; regexp accepts more, such as "word".
var globClassNames = []string{
	"alnum", "alpha", "blank", "cntrl", "digit", "graph",
	"lower", "print", "punct", "space", "upper", "xdigit",
}

// includeGlob follows glibc glob() as BIRD 3.3.4 calls it (GLOB_ERR |
// GLOB_NOESCAPE, C locale): backslash is literal, a leading dot needs a literal
// dot, and an unreadable or missing directory is an error, not an empty match.
// fs.Glob differs in all three. Paths stay uncleaned so that the root resolves
// ".." after symlinks, like the kernel does.
type includeGlob struct {
	tree *os.Root
}

// Matches are ordered by their whole path, not directory by directory, and omit
// "." and "..". On error the returned string is the path that failed.
func (g includeGlob) matches(pattern string) ([]string, string, error) {
	found, failed, err := g.walk(pattern, false)
	if err != nil {
		return nil, failed, err
	}
	found = slices.DeleteFunc(found, func(match string) bool {
		return path.Base(match) == "." || path.Base(match) == ".."
	})
	slices.Sort(found)
	return found, "", nil
}

func (g includeGlob) walk(pattern string, asDirs bool) ([]string, string, error) {
	dir, name := path.Split(pattern)
	dir = strings.TrimRight(dir, "/")
	// For "x/" with a literal x, glibc does not check that x is a directory, so
	// BIRD reads a regular file of that name. An unclosed "[" still finds nothing.
	if name == "" && dir != "" && !strings.ContainsAny(path.Base(dir), "*?[") {
		return g.walk(dir, asDirs)
	}
	dirs := []string{dir}
	wildDir := hasGlobMeta(dir)
	if wildDir {
		var failed string
		var err error
		if dirs, failed, err = g.walk(dir, true); err != nil {
			return nil, failed, err
		}
	}
	var found []string
	for _, parent := range dirs {
		names, failed, err := g.matchName(parent, name, wildDir)
		if err != nil {
			return nil, failed, err
		}
		// glibc drops such a link only where a wildcard selected it; a literal
		// name, or the final match, still fails.
		if asDirs && hasGlobMeta(name) {
			names = slices.DeleteFunc(names, g.leadsNowhere)
		}
		if found = append(found, names...); len(found) > maxIncludeReads {
			return nil, pattern, errGlobTooBroad
		}
	}
	return found, "", nil
}

func (g includeGlob) matchName(dir, name string, wildDir bool) ([]string, string, error) {
	if hasGlobMeta(name) {
		return g.matchDir(dir, name)
	}
	return g.matchLiteral(dir, name, wildDir)
}

func (g includeGlob) matchDir(dir, name string) ([]string, string, error) {
	listed := cmp.Or(dir, ".")
	info, err := g.tree.Stat(listed)
	if errors.Is(err, syscall.ENOTDIR) || err == nil && !info.IsDir() {
		return nil, "", nil
	}
	if err != nil {
		return nil, listed, err
	}
	entries, err := g.readNames(listed)
	if err != nil {
		return nil, listed, err
	}
	matcher, err := compileGlobName(name)
	if err != nil {
		return nil, joinGlobPath(dir, name), err
	}
	hidden := strings.HasPrefix(name, ".")
	if hidden {
		entries = append(entries, ".", "..")
	}
	var found []string
	for _, entry := range entries {
		if (hidden || !strings.HasPrefix(entry, ".")) && matcher.MatchString(byteRunes(entry)) {
			found = append(found, joinGlobPath(dir, entry))
		}
	}
	return found, "", nil
}

// A link out of the root is not "nowhere": listing it has to report the escape.
// os.Root gives up after fewer links than the kernel, so its ELOOP is confirmed.
func (g includeGlob) leadsNowhere(name string) bool {
	_, err := g.tree.Stat(name)
	if errors.Is(err, syscall.ELOOP) {
		links := 0
		_, _, err = followLinks(g.tree, strings.Split(name, "/"), &links)
		return errors.Is(err, syscall.ELOOP) || errors.Is(err, fs.ErrNotExist)
	}
	return errors.Is(err, fs.ErrNotExist)
}

// A name missing below a wildcard directory is no match; below a fixed one the
// directory itself still has to exist.
func (g includeGlob) matchLiteral(dir, name string, wildDir bool) ([]string, string, error) {
	if !wildDir {
		if _, err := g.tree.Stat(cmp.Or(dir, ".")); err != nil {
			return nil, cmp.Or(dir, "."), err
		}
	}
	full := joinGlobPath(dir, name)
	_, err := g.tree.Lstat(full)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) ||
		wildDir && errors.Is(err, syscall.ELOOP) && g.leadsNowhere(full) {
		return nil, "", nil
	}
	if err != nil {
		return nil, full, err
	}
	return []string{full}, "", nil
}

func (g includeGlob) readNames(dir string) ([]string, error) {
	handle, err := g.tree.Open(dir)
	if err != nil {
		return nil, err
	}
	names, err := handle.Readdirnames(-1)
	return names, errors.Join(err, handle.Close())
}

func joinGlobPath(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

// glibc treats "[" as a wildcard only when a "]" follows it.
func hasGlobMeta(pattern string) bool {
	if strings.ContainsAny(pattern, "*?") {
		return true
	}
	_, after, bracket := strings.Cut(pattern, "[")
	return bracket && strings.Contains(after, "]")
}

// The C locale matches bytes, so each byte becomes one rune for regexp.
func byteRunes(s string) string {
	runes := make([]rune, len(s))
	for i := range len(s) {
		runes[i] = rune(s[i])
	}
	return string(runes)
}

func compileGlobName(name string) (*regexp.Regexp, error) {
	pattern := []rune(byteRunes(name))
	var expr strings.Builder
	expr.WriteString("(?s)^")
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '*':
			expr.WriteString(".*")
		case '?':
			expr.WriteString(".")
		case '[':
			class, end, err := globClass(pattern, i)
			if err != nil {
				return nil, err
			}
			expr.WriteString(class)
			i = end
		default:
			expr.WriteString(regexp.QuoteMeta(string(pattern[i])))
		}
	}
	expr.WriteString("$")
	matcher, err := regexp.Compile(expr.String())
	if err != nil {
		return nil, fmt.Errorf("%w %q: %w", errGlobUnsupported, name, err)
	}
	return matcher, nil
}

// globClass translates the bracket expression opening at pattern[open] and
// returns the index of its last rune; an unclosed "[" is a literal. Forms whose
// glibc result regexp cannot express are refused rather than approximated.
func globClass(pattern []rune, open int) (string, int, error) {
	var class strings.Builder
	class.WriteString("[")
	i := open + 1
	if i < len(pattern) && (pattern[i] == '!' || pattern[i] == '^') {
		class.WriteString("^")
		i++
	}
	for first := i; i < len(pattern); i++ {
		if pattern[i] == ']' && i > first {
			class.WriteString("]")
			return class.String(), i, nil
		}
		item, end, err := globClassItem(pattern, i)
		if err != nil {
			return "", 0, err
		}
		class.WriteString(item.expr)
		i = end
		if !item.startsRange(pattern, end) {
			continue
		}
		last, end, err := globClassItem(pattern, end+2)
		if err != nil {
			return "", 0, err
		}
		if !last.isChar || last.char < item.char {
			return "", 0, fmt.Errorf("%w %q: invalid range", errGlobUnsupported, string(pattern))
		}
		class.WriteString("-" + last.expr)
		i = end
	}
	return `\[`, open, nil
}

// globItem is one member of a bracket expression; only a character or collating
// symbol can bound a range.
type globItem struct {
	expr   string
	char   rune
	isChar bool
}

func (g globItem) startsRange(pattern []rune, end int) bool {
	return g.isChar && end+2 < len(pattern) && pattern[end+1] == '-' && pattern[end+2] != ']'
}

func globCharItem(char rune) globItem {
	return globItem{expr: fmt.Sprintf(`\x{%x}`, char), char: char, isChar: true}
}

func globClassItem(pattern []rune, i int) (globItem, int, error) {
	rest := string(pattern[i:])
	switch {
	case strings.HasPrefix(rest, "[:") && strings.Contains(rest[2:], ":]"):
		name, _, _ := strings.Cut(rest[2:], ":]")
		if !slices.Contains(globClassNames, name) {
			return globItem{}, 0, fmt.Errorf("%w %q: unknown character class", errGlobUnsupported, string(pattern))
		}
		return globItem{expr: "[:" + name + ":]"}, i + len(name) + 3, nil
	case strings.HasPrefix(rest, "[.") || strings.HasPrefix(rest, "[="):
		// The C locale only has single-byte collating symbols and equivalences.
		if i+4 >= len(pattern) || pattern[i+3] != pattern[i+1] || pattern[i+4] != ']' {
			return globItem{}, 0, fmt.Errorf("%w %q: collating symbol is not one byte", errGlobUnsupported, string(pattern))
		}
		item := globCharItem(pattern[i+2])
		item.isChar = pattern[i+1] == '.'
		return item, i + 4, nil
	default:
		return globCharItem(pattern[i]), i, nil
	}
}
