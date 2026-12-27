package configfs

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
)

// Manifest entries follow plan order so partial rollback can use just the written prefix.
type Manifest struct {
	Entries []ManifestEntry `json:"entries"`
}

// ManifestEntry is one file as it was before the transaction. Existed separates a
// file that was absent from one that was empty.
type ManifestEntry struct {
	Path    string      `json:"path"`
	Existed bool        `json:"existed"`
	Content []byte      `json:"content,omitempty"`
	Mode    fs.FileMode `json:"mode,omitempty"`
}

// Snapshot fails as a whole on invalid paths, symlinks, or non-regular files.
// An empty path list is valid.
func (t *Tree) Snapshot(paths []string) (*Manifest, error) {
	manifest := &Manifest{Entries: make([]ManifestEntry, 0, len(paths))}
	seen := make(map[string]struct{}, len(paths))
	for _, raw := range paths {
		path, err := localConfigPath(raw)
		if err != nil {
			return nil, err
		}
		if _, twice := seen[path]; twice {
			return nil, fmt.Errorf("configfs: plan lists %q twice", path)
		}
		seen[path] = struct{}{}
		entry, err := t.captureFile(path)
		if err != nil {
			return nil, err
		}
		manifest.Entries = append(manifest.Entries, entry)
	}
	return manifest, nil
}

// RestoreIfUnchanged only touches recorded files; created directories remain.
// A nil guard accepts all files. A rejected file is returned in skipped unless
// it already matches the captured state. Failures are collected across files.
// The guard and write are not atomic; the race window is one file wide.
func (t *Tree) RestoreIfUnchanged(manifest *Manifest, unchanged func(current ManifestEntry) bool) (skipped []string, err error) {
	if manifest == nil {
		return nil, errors.New("configfs: restore without a manifest")
	}
	var failures []error
	for _, entry := range manifest.Entries {
		path, err := localConfigPath(entry.Path)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		current, err := t.captureFile(path)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if holdsCapturedState(entry, current) {
			continue
		}
		if unchanged != nil && !unchanged(current) {
			skipped = append(skipped, path)
			continue
		}
		if err := t.restoreEntry(entry); err != nil {
			failures = append(failures, err)
		}
	}
	if err := errors.Join(failures...); err != nil {
		return skipped, fmt.Errorf("configfs: restore %q: %w", t.dir, err)
	}
	return skipped, nil
}

func holdsCapturedState(captured, current ManifestEntry) bool {
	return captured.Existed == current.Existed && captured.Mode == current.Mode &&
		bytes.Equal(captured.Content, current.Content)
}

// captureFile records one file as it is now, following no symlink.
func (t *Tree) captureFile(path string) (ManifestEntry, error) {
	info, err := t.root.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return ManifestEntry{Path: path}, nil
	}
	if err != nil {
		return ManifestEntry{}, fmt.Errorf("configfs: stat %q in %q: %w", path, t.dir, err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return ManifestEntry{}, fmt.Errorf("configfs: %w: %q", ErrSymlinkFile, path)
	}
	if !info.Mode().IsRegular() {
		return ManifestEntry{}, fmt.Errorf("configfs: planned file %q in %q is not a regular file", path, t.dir)
	}
	content, err := t.root.ReadFile(path)
	if err != nil {
		return ManifestEntry{}, fmt.Errorf("configfs: read %q in %q: %w", path, t.dir, err)
	}
	return ManifestEntry{Path: path, Existed: true, Content: content, Mode: info.Mode().Perm()}, nil
}

func (t *Tree) restoreEntry(entry ManifestEntry) error {
	path, err := localConfigPath(entry.Path)
	if err != nil {
		return err
	}
	if !entry.Existed {
		return t.removeFile(path)
	}
	mode, err := plannedPerm(entry.Mode)
	if err != nil {
		return fmt.Errorf("configfs: restore %q: %w", path, err)
	}
	if _, err := t.writeFileAtomic(path, entry.Content, mode); err != nil {
		return fmt.Errorf("configfs: restore %q: %w", path, err)
	}
	return nil
}
