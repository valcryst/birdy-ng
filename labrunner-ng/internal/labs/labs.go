// Package labs ships the built-in labs and unpacks their files.
package labs

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

//go:embed all:builtin all:image
var files embed.FS

const (
	templateName = "lab.yml"
	manifestName = ".labrunner-manifest.json"
)

// Templates returns the lab definition of every built-in lab by ID.
func Templates() map[string][]byte {
	out := map[string][]byte{}
	entries, err := files.ReadDir("builtin")
	if err != nil {
		panic(err)
	}
	for _, entry := range entries {
		data, err := files.ReadFile(path.Join("builtin", entry.Name(), templateName))
		if err != nil {
			panic(err)
		}
		out[entry.Name()] = data
	}
	return out
}

// Files returns the files of a built-in lab by slash-separated path.
func Files(id string) (map[string][]byte, error) {
	out := map[string][]byte{}
	if err := collect(out, path.Join("builtin", id), ""); err != nil {
		return nil, err
	}
	delete(out, templateName)
	return out, AddImage(out)
}

// AddImage adds the build files that all BIRD labs share.
func AddImage(out map[string][]byte) error { return collect(out, "image", "image") }

func collect(out map[string][]byte, dir, prefix string) error {
	return fs.WalkDir(files, dir, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := files.ReadFile(name)
		out[path.Join(prefix, strings.TrimPrefix(name, dir+"/"))] = data
		return err
	})
}

func manifest(dir string) (map[string]string, error) {
	sums := map[string]string{}
	name := filepath.Join(dir, manifestName)
	data, err := os.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		return sums, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &sums); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return sums, nil
}

// Current returns what the file will hold after Sync without overwrite.
func Current(dir, name string, shipped []byte) ([]byte, error) {
	have, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if errors.Is(err, fs.ErrNotExist) {
		return shipped, nil
	}
	if err != nil {
		return nil, err
	}
	sums, err := manifest(dir)
	if err != nil || hash(have) != sums[name] {
		return have, err
	}
	return shipped, nil
}

// Sync brings dir to the given files. Files the user changed are kept and
// returned; with overwrite they are replaced after a .bak copy.
func Sync(source map[string][]byte, dir string, overwrite bool) (kept []string, err error) {
	old, err := manifest(dir)
	if err != nil {
		return nil, err
	}

	shipped := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(source)) {
		want := source[name]
		shipped[name] = hash(want)
		target := filepath.Join(dir, filepath.FromSlash(name))
		have, err := os.ReadFile(target)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return kept, err
		case bytes.Equal(have, want):
			continue
		case hash(have) == old[name]:
		case !overwrite:
			kept = append(kept, name)
			continue
		default:
			if err := os.WriteFile(target+".bak", have, 0o644); err != nil {
				return kept, err
			}
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return kept, err
		}
		if err := os.WriteFile(target, want, 0o644); err != nil {
			return kept, err
		}
	}

	for name, sum := range old {
		if _, ok := shipped[name]; ok {
			continue
		}
		target := filepath.Join(dir, filepath.FromSlash(name))
		if have, err := os.ReadFile(target); err == nil && hash(have) == sum {
			if err := os.Remove(target); err != nil {
				return kept, err
			}
			// Leaves the folder in place if it still holds files of the user.
			_ = os.Remove(filepath.Dir(target))
		}
	}
	if maps.Equal(old, shipped) {
		return kept, nil
	}
	data, err := json.MarshalIndent(shipped, "", "  ")
	if err != nil {
		return kept, err
	}
	return kept, os.WriteFile(filepath.Join(dir, manifestName), data, 0o644)
}

func hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
