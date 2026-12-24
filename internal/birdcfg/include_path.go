package birdcfg

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
)

var errIncludeOutsideRoot = errors.New("include path leaves the config root")

// maxIncludeLinks is the Linux symlink limit of one path lookup.
const maxIncludeLinks = 40

// maxRootLinks is the unexported symlink limit of os.Root. A longer chain that
// BIRD accepts is refused, because reading it would bypass the root.
const maxRootLinks = 8

// Absolute paths are anchored at the root because a config names the paths BIRD
// sees; relative ones resolve against the directory of the including file, the way
// BIRD does. The result names the file without "..", so it stays the same file
// under lexical cleaning.
func (l *includeLoader) resolveIncludePath(from, includePath string) (string, error) {
	if includePath == "" {
		return "", errors.New("include error: empty path")
	}
	raw := includePath
	if !strings.HasPrefix(raw, "/") {
		raw = path.Dir(from) + "/" + raw
	}
	kept, err := walkIncludeParts(l.tree, strings.Split(raw, "/"))
	if errors.Is(err, errIncludeOutsideRoot) {
		return "", fmt.Errorf("include error: path %q is outside the config root", includePath)
	} else if err != nil {
		return "", fmt.Errorf("include error: cannot resolve %q: %w", includePath, err)
	}
	rel := path.Join(".", path.Join(kept...))
	if !fs.ValidPath(rel) {
		return "", fmt.Errorf("include error: path %q is outside the config root", includePath)
	}
	return rel, nil
}

// walkIncludeParts drops "", "." and ".." the way the kernel reads them. One
// symlink count spans the whole path, because os.Root never sees the links that a
// ".." has already replaced.
func walkIncludeParts(tree *os.Root, parts []string) ([]string, error) {
	var kept []string
	links := 0
	for _, part := range parts {
		switch part {
		case "", ".":
		case "..":
			physical, err := followDir(tree, kept, &links)
			if err != nil {
				return nil, err
			}
			if len(physical) == 0 {
				return nil, errIncludeOutsideRoot
			}
			kept = physical[:len(physical)-1]
		default:
			kept = append(kept, part)
		}
	}
	if last := parts[len(parts)-1]; last == "" || last == "." {
		_, err := followDir(tree, kept, &links)
		return kept, err
	}
	if links > 0 {
		// Every other failure is left to the read, which words it for the operator.
		if _, _, err := followLinks(tree, kept, &links); errors.Is(err, syscall.ELOOP) {
			return nil, err
		}
	}
	return kept, nil
}

func followDir(tree *os.Root, parts []string, links *int) ([]string, error) {
	physical, isDir, err := followLinks(tree, parts, links)
	if err == nil && !isDir {
		err = &fs.PathError{Op: "resolve", Path: path.Join(physical...), Err: syscall.ENOTDIR}
	}
	return physical, err
}

// Absolute link targets are refused to preserve os.Root containment.
func followLinks(tree *os.Root, parts []string, links *int) ([]string, bool, error) {
	var done []string
	isDir := true
	for len(parts) > 0 {
		part := parts[0]
		parts = parts[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			if len(done) == 0 {
				return nil, false, errIncludeOutsideRoot
			}
			done = done[:len(done)-1]
			continue
		}
		name := path.Join(path.Join(done...), part)
		info, err := tree.Lstat(name)
		if err != nil {
			return nil, false, err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			if !info.IsDir() && len(parts) > 0 {
				return nil, false, &fs.PathError{Op: "resolve", Path: name, Err: syscall.ENOTDIR}
			}
			done = append(done, part)
			isDir = info.IsDir()
			continue
		}
		target, err := linkParts(tree, name, links)
		if err != nil {
			return nil, false, err
		}
		parts = append(target, parts...)
	}
	return done, isDir, nil
}

func linkParts(tree *os.Root, name string, links *int) ([]string, error) {
	if *links++; *links > maxIncludeLinks {
		return nil, &fs.PathError{Op: "resolve", Path: name, Err: syscall.ELOOP}
	}
	target, err := tree.Readlink(name)
	if err != nil {
		return nil, err
	}
	if filepath.IsAbs(target) {
		return nil, errIncludeOutsideRoot
	}
	return strings.Split(filepath.ToSlash(target), "/"), nil
}

func (l *includeLoader) reportResolve(at includeDirective, err error) {
	l.report(at.span, fmt.Sprintf("%v (config root %q)", err, l.root))
}
