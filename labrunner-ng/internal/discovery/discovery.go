// Package discovery finds Compose files and derives lab definitions from them.
package discovery

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

var standardNames = []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"}

type Candidate struct {
	Path     string   `json:"path"`
	Project  string   `json:"project,omitempty"`
	Services []string `json:"services"`
	Standard bool     `json:"standard"`
}

// Find returns every YAML file with Compose services below dir, standard file
// names first. Unreadable directories are skipped.
func Find(dir string, depth int, ignore []string) ([]Candidate, error) {
	if _, err := os.Stat(dir); err != nil {
		return nil, err
	}
	var found []Candidate
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if entry != nil && entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(dir, path)
		if entry.IsDir() {
			if path != dir && (slices.Contains(ignore, entry.Name()) || strings.Count(rel, string(filepath.Separator)) >= depth) {
				return fs.SkipDir
			}
			return nil
		}
		if ext := filepath.Ext(path); ext != ".yml" && ext != ".yaml" {
			return nil
		}
		if c, ok := Inspect(path); ok {
			found = append(found, c)
		}
		return nil
	})
	slices.SortStableFunc(found, func(a, b Candidate) int {
		if a.Standard != b.Standard {
			if a.Standard {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	})
	return found, err
}

// Inspect reports whether path is a Compose file.
func Inspect(path string) (Candidate, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Candidate{}, false
	}
	// Nodes instead of maps: Compose tags like !override have no Go type.
	var file struct {
		Name     string    `yaml:"name"`
		Services yaml.Node `yaml:"services"`
	}
	if yaml.Unmarshal(data, &file) != nil || file.Services.Kind != yaml.MappingNode {
		return Candidate{}, false
	}
	c := Candidate{Path: path, Project: file.Name, Standard: slices.Contains(standardNames, filepath.Base(path))}
	for i := 0; i < len(file.Services.Content); i += 2 {
		c.Services = append(c.Services, file.Services.Content[i].Value)
	}
	return c, true
}

var invalidProjectChars = regexp.MustCompile(`[^a-z0-9_-]+`)

// ProjectName follows Compose: the name field of the last file that has one,
// otherwise the directory of the first file.
func ProjectName(files []string) string {
	for _, f := range slices.Backward(files) {
		if c, ok := Inspect(f); ok && c.Project != "" && !strings.Contains(c.Project, "$") {
			return c.Project
		}
	}
	if len(files) == 0 {
		return ""
	}
	return Slug(filepath.Base(filepath.Dir(files[0])))
}

func Slug(s string) string {
	s = invalidProjectChars.ReplaceAllString(strings.ToLower(s), "")
	return strings.TrimLeft(s, "-_")
}
