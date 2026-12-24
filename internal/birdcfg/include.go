package birdcfg

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// maxIncludeDepth is BIRD's include nesting limit (MAX_INCLUDE_DEPTH), which
// counts the entry file as the first level.
const maxIncludeDepth = 8

// ParseConfigTree parses the config entry file and every file its includes pull in.
//
// root anchors absolute include paths: a running BIRD resolves them against "/",
// while a test passes the directory that stands in for the tree, so
// "/etc/bird/bird.conf" becomes "<root>/etc/bird/bird.conf". entry is the path BIRD
// would be given with -c and is interpreted the same way.
//
// Files are parsed once and listed entry first, depth-first at the first include
// site. Every later include of a file shares that *File, so a consumer that needs
// BIRD's reading order walks Node.Include instead of Files.
// Wildcards expand as BIRD's glob() does: an unmatched wildcard is not an error,
// while a plain path and every directory a wildcard lists must exist. A tree that expands beyond the include budget
// is reported and left incomplete.
//
// A ".." steps up from where the symlinks before it lead, as for BIRD, and such a
// file is listed under that physical path.
//
// Every read goes through an os.Root, so a path that leaves root through ".." or a
// symlink fails at the read itself; a cycle and a depth beyond maxIncludeDepth are
// reported without a read. os.Root does not
// follow an absolute symlink, even one pointing back into root, so a tree linked
// with absolute targets is reported instead of read.
func ParseConfigTree(root, entry string) *ParsedConfig {
	l := &includeLoader{parsed: make(map[string]*File), nesting: make(map[*File]int), expanded: make(map[*File]includeSize)}
	if err := l.setRoot(root); err != nil {
		l.report(Span{File: root}, err.Error())
		return &ParsedConfig{Diagnostics: l.diagnostics}
	}
	defer l.close()

	rel, err := l.resolveIncludePath("", entry)
	if err != nil {
		l.report(Span{File: entry}, err.Error())
		return &ParsedConfig{Diagnostics: l.diagnostics}
	}
	rootFile := l.load(rel, 1, includeDirective{grammar: kindGlobal})
	return &ParsedConfig{Files: l.files, Root: rootFile, Diagnostics: l.diagnostics}
}

// resolvedRoot is the root with its symlinks resolved, which a diagnostic compares
// a link target against: a root reached through a symlink would otherwise make
// every link look escaped.
func (l *includeLoader) setRoot(root string) error {
	abs, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("include error: cannot resolve the config root: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return fmt.Errorf("include error: cannot resolve the config root: %w", err)
	}
	tree, err := os.OpenRoot(abs)
	if err != nil {
		return fmt.Errorf("include error: cannot open the config root: %w", err)
	}
	l.root = abs
	l.resolvedRoot = resolved
	l.tree = tree
	l.dir = tree.FS()
	return nil
}

// The parse has already returned every byte it read, so a close error has nothing left to change.
func (l *includeLoader) close() {
	_ = l.tree.Close()
}

// Paths inside the loader are root-relative slash paths; dir is the os.Root view,
// so no absolute path reaches the file system.
type includeLoader struct {
	root         string
	resolvedRoot string
	tree         *os.Root
	dir          fs.FS
	parsed       map[string]*File
	// nesting is the include levels below a file, so reuse at a deeper site is still limited.
	nesting     map[*File]int
	expanded    map[*File]includeSize
	budget      includeBudget
	files       []*File
	open        []string
	diagnostics []Diagnostic
}

func (l *includeLoader) report(span Span, message string) {
	l.diagnostics = append(l.diagnostics, Diagnostic{Span: span, Message: message})
}

// includeDirective is what a diagnostic names; it is empty for the entry file.
type includeDirective struct {
	path    string
	span    Span
	grammar blockKind
}

func (l *includeLoader) load(rel string, depth int, at includeDirective) *File {
	if l.budget.exhausted {
		return nil
	}
	if slices.Contains(l.open, rel) {
		l.reportAt(at, rel, fmt.Sprintf("include error: include cycle: %q is already open", rel))
		return nil
	}
	if depth > maxIncludeDepth {
		l.reportAt(at, rel, includeDepthMessage())
		return nil
	}
	if file, seen := l.parsed[rel]; seen {
		return l.reuse(file, rel, depth, at)
	}
	data, ok := l.readConfigFile(rel, at)
	before := l.budget.used
	if !ok || !l.charge(includeSize{reads: 1, bytes: len(data)}, at, rel) {
		return nil
	}
	file, diags := parseGrammarFile(l.displayPath(rel), string(data), at.grammar)
	l.diagnostics = append(l.diagnostics, diags...)
	l.parsed[rel] = file
	l.files = append(l.files, file)
	l.open = append(l.open, rel)
	l.followIncludes(file.Nodes, rel, depth)
	l.open = l.open[:len(l.open)-1]
	l.nesting[file] = l.levelsBelow(file.Nodes)
	l.expanded[file] = includeSize{reads: l.budget.used.reads - before.reads, bytes: l.budget.used.bytes - before.bytes}
	return file
}

func (l *includeLoader) reuse(file *File, rel string, depth int, at includeDirective) *File {
	if !includeGrammarFits(file, at.grammar) {
		l.reportAt(at, rel, fmt.Sprintf(includeGrammarMessage, rel))
		return nil
	}
	if !l.charge(l.expanded[file], at, rel) {
		return nil
	}
	if depth+l.nesting[file] > maxIncludeDepth {
		l.reportAt(at, rel, includeDepthMessage())
	}
	return file
}

// Loading stops at the first level beyond the limit, so the depth is always that one.
func includeDepthMessage() string {
	return fmt.Sprintf("include error: include depth %d exceeds the limit of %d", maxIncludeDepth+1, maxIncludeDepth)
}

func (l *includeLoader) charge(size includeSize, at includeDirective, rel string) bool {
	if l.budget.take(size) {
		return true
	}
	l.reportAt(at, rel, includeBudgetMessage())
	return false
}

func (l *includeLoader) levelsBelow(nodes []*Node) int {
	levels := 0
	for _, node := range nodes {
		levels = max(levels, l.levelsBelow(node.nestedNodes()))
		// An include without matches still counts as a level for BIRD.
		if node.Kind == NodeInclude {
			levels = max(levels, 1)
		}
		for _, included := range node.Include {
			levels = max(levels, l.nesting[included]+1)
		}
	}
	return levels
}

// IncludeUseCounts tells whether BIRD reads each file of a config never, once or
// more than once: counts saturate at 2. files[0] is the entry; an include that
// closes a cycle is not counted.
func IncludeUseCounts(files []*File) map[*File]int {
	uses := make(map[*File]int, len(files))
	if len(files) > 0 {
		countIncludeUses(files[0], uses, make(map[*File]bool))
	}
	return uses
}

func countIncludeUses(file *File, uses map[*File]int, open map[*File]bool) {
	// A second walk already carried "more than once" to everything below.
	if open[file] || uses[file] == 2 {
		return
	}
	open[file] = true
	defer delete(open, file)
	uses[file]++
	countNodeIncludeUses(file.Nodes, uses, open)
}

func countNodeIncludeUses(nodes []*Node, uses map[*File]int, open map[*File]bool) {
	for _, node := range nodes {
		for _, included := range node.Include {
			countIncludeUses(included, uses, open)
		}
		countNodeIncludeUses(node.nestedNodes(), uses, open)
	}
}

// BIRD splices an include wherever it stands, so nested blocks are followed too.
func (l *includeLoader) followIncludes(nodes []*Node, from string, depth int) {
	for _, node := range nodes {
		if node.Kind == NodeInclude {
			node.Include = l.expandInclude(from, depth, includeDirective{path: includePattern(node), span: node.Span, grammar: node.grammar})
			continue
		}
		l.followIncludes(node.nestedNodes(), from, depth)
	}
}

// Only the directive's own path decides whether it is a wildcard, so a
// metacharacter in the including directory keeps a plain path required.
func (l *includeLoader) expandInclude(from string, depth int, at includeDirective) []*File {
	if at.path == "" || !strings.ContainsAny(at.path, "*?[") {
		if file := l.loadInclude(from, at.path, depth, at); file != nil {
			return []*File{file}
		}
		return nil
	}
	// BIRD checks the depth before it globs, so matching nothing does not help.
	if depth >= maxIncludeDepth {
		l.report(at.span, includeDepthMessage())
		return nil
	}
	var files []*File
	for _, match := range l.globInclude(from, at) {
		info, statErr := l.tree.Stat(match)
		if statErr == nil && info.IsDir() {
			continue // BIRD skips directories a wildcard matched
		}
		// A match that cannot be stat'ed is loaded anyway: the read through the
		// root reports why, and a symlink out of the root fails there.
		if file := l.loadInclude("", match, depth, at); file != nil {
			files = append(files, file)
		}
	}
	return files
}

func (l *includeLoader) loadInclude(from, includePath string, depth int, at includeDirective) *File {
	rel, err := l.resolveIncludePath(from, includePath)
	if err != nil {
		l.reportResolve(at, err)
		return nil
	}
	return l.load(rel, depth+1, at)
}

func (l *includeLoader) globInclude(from string, at includeDirective) []string {
	pattern := strings.TrimLeft(at.path, "/")
	if pattern == at.path && path.Dir(from) != "." {
		pattern = path.Dir(from) + "/" + pattern
	}
	matches, failed, err := includeGlob{tree: l.tree}.matches(pattern)
	switch {
	case errors.Is(err, errGlobTooBroad):
		l.report(at.span, includeBudgetMessage())
	case errors.Is(err, errGlobUnsupported):
		l.report(at.span, fmt.Sprintf("include error: include %q: %v", at.path, err))
	case err != nil:
		l.report(at.span, l.readErrorMessage(at, path.Clean(failed), err))
	}
	return matches
}

// os.Root refuses every path that resolves outside it, so this read is the
// containment check and no check-then-read gap remains.
func (l *includeLoader) readConfigFile(rel string, at includeDirective) ([]byte, bool) {
	data, err := fs.ReadFile(l.dir, rel)
	if err != nil {
		l.reportAt(at, rel, l.readErrorMessage(at, rel, err))
		return nil, false
	}
	return data, true
}

// Root does not say which target it declined to follow, so the diagnostic resolves
// the link for the operator; that lookup is a message aid, not a second
// containment check.
func (l *includeLoader) readErrorMessage(at includeDirective, rel string, err error) string {
	prefix := "include error: "
	if at.path != "" {
		prefix += fmt.Sprintf("include %q: ", at.path)
	}
	full := l.displayPath(rel)
	if errors.Is(err, syscall.ELOOP) {
		links := 0
		if _, _, followErr := followLinks(l.tree, strings.Split(rel, "/"), &links); followErr == nil {
			return prefix + fmt.Sprintf("%q needs %d symbolic links, more than the %d Birdy follows under config root %q; shorten the link chain", rel, links, maxRootLinks, l.root)
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		return prefix + fmt.Sprintf("file not found: %q (config root %q)", full, l.root)
	}
	target, resolveErr := filepath.EvalSymlinks(full)
	if resolveErr != nil {
		return prefix + fmt.Sprintf("%q cannot be resolved under config root %q: %v", rel, l.root, err)
	}
	inside, relErr := filepath.Rel(l.resolvedRoot, target)
	if relErr != nil || !filepath.IsLocal(inside) {
		return prefix + fmt.Sprintf("%q resolves to %q, outside the config root %q", rel, target, l.root)
	}
	return prefix + fmt.Sprintf("%q cannot be read: %v", rel, err)
}

func (l *includeLoader) reportAt(at includeDirective, rel, message string) {
	if at.span.File == "" {
		at.span = Span{File: l.displayPath(rel)}
	}
	l.report(at.span, message)
}

func (l *includeLoader) displayPath(rel string) string {
	return filepath.Join(l.root, filepath.FromSlash(rel))
}

func includePattern(node *Node) string {
	return strings.TrimSuffix(strings.TrimPrefix(node.Head[1].Text, `"`), `"`)
}
