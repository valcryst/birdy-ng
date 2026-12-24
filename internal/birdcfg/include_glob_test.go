package birdcfg_test

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// Every expectation was observed with "bird -p" of BIRD 3.3.4.
var includeGlobCases = []struct {
	name    string
	pattern string
	files   []string
	want    []string
}{
	{name: "star skips dotfiles", pattern: "d/*.conf", files: []string{"d/a.conf", "d/.h.conf"}, want: []string{"d/a.conf"}},
	{name: "explicit dot matches dotfiles", pattern: "d/.*.conf", files: []string{"d/a.conf", "d/.h.conf"}, want: []string{"d/.h.conf"}},
	{name: "star skips hidden directories", pattern: "*/x.conf", files: []string{".h/x.conf", "v/x.conf"}, want: []string{"v/x.conf"}},
	{name: "dot directory pattern", pattern: "d/.*/x", files: []string{"d/x", "d/.h/x"}, want: []string{"d/x", "d/.h/x"}},
	{name: "whole paths are ordered", pattern: "o*/x.conf", files: []string{"o/x.conf", "o-b/x.conf"}, want: []string{"o-b/x.conf", "o/x.conf"}},
	{name: "exclamation mark negates", pattern: "d/[!a].conf", files: []string{"d/a.conf", "d/b.conf"}, want: []string{"d/b.conf"}},
	{name: "collating symbol", pattern: "d/[[.a.]-c].conf", files: []string{"d/b.conf", "d/d.conf"}, want: []string{"d/b.conf"}},
	{name: "equivalence class", pattern: "d/[[=a=]].conf", files: []string{"d/a.conf", "d/=.conf"}, want: []string{"d/a.conf"}},
	{name: "backslash is literal", pattern: `d/a\*`, files: []string{`d/a\z`, "d/az"}, want: []string{`d/a\z`}},
	{name: "directories are no matches", pattern: "d/*", files: []string{"d/a", "d/sub/k"}, want: []string{"d/a"}},
}

func TestParseConfigTreeExpandsWildcardsLikeBIRD(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses file names Windows refuses")
	}
	for _, tt := range includeGlobCases {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			files := map[string]string{"bird.conf": "include \"" + tt.pattern + "\";\n"}
			for _, name := range tt.files {
				files[name] = ""
			}
			writeConfigFiles(t, root, files)

			parsed := birdcfg.ParseConfigTree(root, "/bird.conf")

			if len(parsed.Diagnostics) != 0 {
				t.Fatalf("ParseConfigTree reported %v", parsed.Diagnostics)
			}
			var got []string
			for _, file := range parsed.Root.Nodes[0].Include {
				got = append(got, filepath.ToSlash(file.Source.Path))
			}
			if want := prefixEach(root, tt.want); !slices.Equal(got, want) {
				t.Errorf("included = %v, want %v", got, want)
			}
		})
	}
}

func TestParseConfigTreeReportsAWildcardThroughALinkOutOfRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs os.Symlink")
	}
	outside := t.TempDir()
	writeConfigFiles(t, outside, map[string]string{"a.conf": ""})
	root := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "d")); err != nil {
		t.Fatal(err)
	}
	writeConfigFiles(t, root, map[string]string{"bird.conf": "include \"d/*.conf\";\n"})

	parsed := birdcfg.ParseConfigTree(root, "/bird.conf")

	if len(parsed.Diagnostics) != 1 || !strings.Contains(parsed.Diagnostics[0].Message, "outside the config root") {
		t.Fatalf("diagnostics = %v, want one root escape", parsed.Diagnostics)
	}
}

// BIRD 3.3.4 reads d/a/x.conf for all of these, not the d/x.conf that lexical
// cleaning of "d/link/.." names.
func TestParseConfigTreeStepsUpFromASymlinkTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs os.Symlink")
	}
	for _, include := range []string{"d/link/../x.conf", "d/link/../x.con?", "d/l*/../x.conf"} {
		t.Run(include, func(t *testing.T) {
			root := t.TempDir()
			writeConfigFiles(t, root, map[string]string{
				"bird.conf":  "include \"" + include + "\";\n",
				"d/a/b/keep": "",
				"d/a/x.conf": "router id 192.0.2.1;\n",
				"d/x.conf":   "router id 192.0.2.2;\n",
			})
			if err := os.Symlink("a/b", filepath.Join(root, "d", "link")); err != nil {
				t.Fatal(err)
			}

			parsed := birdcfg.ParseConfigTree(root, "/bird.conf")

			if len(parsed.Diagnostics) != 0 {
				t.Fatalf("ParseConfigTree reported %v", parsed.Diagnostics)
			}
			source := parsed.Files[len(parsed.Files)-1].Source
			if got, want := filepath.ToSlash(source.Path), prefixEach(root, []string{"d/a/x.conf"})[0]; got != want {
				t.Errorf("included path = %q, want %q", got, want)
			}
			if got, want := source.Text, "router id 192.0.2.1;\n"; got != want {
				t.Errorf("included text = %q, want %q", got, want)
			}
		})
	}
}

func TestParseConfigTreeLocatesAMissingInclude(t *testing.T) {
	root := t.TempDir()
	writeConfigFiles(t, root, map[string]string{"etc/bird.conf": "\ninclude \"nope.conf\";\n"})

	parsed := birdcfg.ParseConfigTree(root, "/etc/bird.conf")

	if len(parsed.Diagnostics) != 1 {
		t.Fatalf("diagnostics = %v, want 1", parsed.Diagnostics)
	}
	diagnostic := parsed.Diagnostics[0]
	if got, want := diagnostic.Span.Start.Line, 2; got != want {
		t.Errorf("line = %d, want %d", got, want)
	}
	want := fmt.Sprintf("include error: include %q: file not found: %q (config root %q)",
		"nope.conf", filepath.Join(root, "etc", "nope.conf"), root)
	if diagnostic.Message != want {
		t.Errorf("diagnostic = %q, want %q", diagnostic.Message, want)
	}
}
