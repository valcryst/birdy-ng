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

func linkConfigFiles(t *testing.T, root string, links map[string]string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs os.Symlink")
	}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(root, filepath.FromSlash(name))); err != nil {
			t.Fatal(err)
		}
	}
}

// BIRD 3.3.4 refuses each of these with "Not a directory".
func TestParseConfigTreeRefusesADirectorySuffixOnAFile(t *testing.T) {
	for _, tt := range []struct{ entry, include string }{
		{entry: "/bird.conf/"},
		{entry: "/bird.conf/."},
		{entry: "/bird.conf", include: "a.conf/"},
		{entry: "/bird.conf", include: "a.conf/."},
	} {
		t.Run(tt.entry+" "+tt.include, func(t *testing.T) {
			root := t.TempDir()
			main := ""
			if tt.include != "" {
				main = "include \"" + tt.include + "\";\n"
			}
			writeConfigFiles(t, root, map[string]string{"bird.conf": main, "a.conf": ""})

			parsed := birdcfg.ParseConfigTree(root, tt.entry)

			if len(parsed.Diagnostics) != 1 || !strings.Contains(parsed.Diagnostics[0].Message, "not a directory") {
				t.Fatalf("diagnostics = %v, want one \"not a directory\"", parsed.Diagnostics)
			}
		})
	}
}

func TestParseConfigTreeDescendsPastBrokenLinksLikeBIRD(t *testing.T) {
	one := []string{"d/ok/x.conf"}
	for _, tt := range []struct {
		pattern, wantError string
		want               []string
	}{
		{pattern: "d/*/*.conf", want: one},
		{pattern: "d/*/x.conf", want: one},
		{pattern: "d/dan?/x.conf"},
		{pattern: "d/*/lp/x.conf"},
		{pattern: "d/dang/*.conf", wantError: "file not found"},
		{pattern: "d/loop/*.conf", wantError: "too many levels"},
		{pattern: "d/*/broken/*.conf", wantError: "file not found"},
		{pattern: "d/o*/broke?", wantError: "file not found"},
	} {
		t.Run(tt.pattern, func(t *testing.T) {
			root := t.TempDir()
			writeConfigFiles(t, root, map[string]string{"bird.conf": "include \"" + tt.pattern + "\";\n", "d/ok/x.conf": ""})
			linkConfigFiles(t, root, map[string]string{"d/dang": "nowhere", "d/loop": "loop", "d/ok/broken": "nowhere", "d/ok/lp": "lp"})

			parsed := birdcfg.ParseConfigTree(root, "/bird.conf")

			var messages []string
			for _, diagnostic := range parsed.Diagnostics {
				messages = append(messages, diagnostic.Message)
			}
			if tt.wantError == "" {
				var got []string
				for _, file := range parsed.Files[1:] {
					got = append(got, file.Source.Path)
				}
				if want := prefixEach(root, tt.want); len(messages) != 0 || !slices.Equal(got, want) {
					t.Fatalf("included = %v, diagnostics = %v, want %v", got, messages, want)
				}
			} else if len(messages) != 1 || !strings.Contains(messages[0], tt.wantError) {
				t.Fatalf("diagnostics = %v, want one %q", messages, tt.wantError)
			}
		})
	}
}

// Observed with "bird -p" of BIRD 3.3.4: a literal name before a trailing slash
// may be a file, a wildcard before it only selects directories, which BIRD skips.
func TestParseConfigTreeReadsFilesBeforeATrailingSlash(t *testing.T) {
	for _, tt := range []struct {
		pattern string
		want    []string
	}{
		{pattern: "d/*/x.conf/", want: []string{"d/v/x.conf"}},
		{pattern: "d/*/x.conf//", want: []string{"d/v/x.conf"}},
		{pattern: "d/[v]/x.conf/", want: []string{"d/v/x.conf"}},
		{pattern: "*/*/x.conf/", want: []string{"d/v/x.conf"}},
		{pattern: "d/*/x.conf/."},
		{pattern: "d/*/x.con?/"},
		{pattern: "d/*/"},
		{pattern: "d/*/[/"},
	} {
		t.Run(tt.pattern, func(t *testing.T) {
			root := t.TempDir()
			writeConfigFiles(t, root, map[string]string{"bird.conf": "include \"" + tt.pattern + "\";\n", "d/v/x.conf": "", "d/w/x.conf/keep": "", "d/v/[": ""})

			parsed := birdcfg.ParseConfigTree(root, "/bird.conf")

			var got []string
			for _, file := range parsed.Files[1:] {
				got = append(got, filepath.ToSlash(file.Source.Path))
			}
			if want := prefixEach(root, tt.want); len(parsed.Diagnostics) != 0 || !slices.Equal(got, want) {
				t.Fatalf("included = %v, diagnostics = %v, want %v", got, parsed.Diagnostics, want)
			}
		})
	}
}

// BIRD 3.3.4 reads a path with 40 link traversals and refuses the 41st.
func TestParseConfigTreeCountsLinksAcrossEveryStepUp(t *testing.T) {
	forty := "s" + strings.Repeat("/j/../..", 40)
	for _, tt := range []struct {
		name, include string
		wantFiles     int
	}{
		{name: "forty", include: forty + "/x.conf", wantFiles: 2},
		{name: "forty-first before a step up", include: forty + "/j/../../x.conf", wantFiles: 1},
		{name: "forty-first after the last step up", include: forty + "/dot/x.conf", wantFiles: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeConfigFiles(t, root, map[string]string{
				"bird.conf": "include \"" + tt.include + "\";\n",
				"s/x.conf":  "", "s/real/inner/keep": "",
			})
			linkConfigFiles(t, root, map[string]string{"s/j": "real/inner", "s/dot": "."})

			parsed := birdcfg.ParseConfigTree(root, "/bird.conf")

			if got := len(parsed.Files); got != tt.wantFiles {
				t.Fatalf("files = %d, want %d; diagnostics %v", got, tt.wantFiles, parsed.Diagnostics)
			}
		})
	}
}

// BIRD 3.3.4 reads all of these chains; os.Root stops after eight links.
func TestParseConfigTreeRefusesALinkChainBeyondTheRootLimit(t *testing.T) {
	for _, links := range []int{8, 9, 40} {
		for _, include := range []string{"l1", "l1.con[f]"} {
			t.Run(fmt.Sprintf("%d %s", links, include), func(t *testing.T) {
				root := t.TempDir()
				writeConfigFiles(t, root, map[string]string{"bird.conf": "include \"" + include + "\";\n", "x.conf": ""})
				chain := map[string]string{fmt.Sprintf("l%d", links): "x.conf"}
				for i := 1; i < links; i++ {
					chain[fmt.Sprintf("l%d", i)] = fmt.Sprintf("l%d", i+1)
				}
				chain["l1.conf"] = chain["l1"]
				linkConfigFiles(t, root, chain)

				parsed := birdcfg.ParseConfigTree(root, "/bird.conf")

				if links <= 8 {
					if len(parsed.Diagnostics) != 0 || len(parsed.Files) != 2 {
						t.Fatalf("files = %d, diagnostics = %v", len(parsed.Files), parsed.Diagnostics)
					}
					return
				}
				want := fmt.Sprintf("needs %d symbolic links", links)
				if len(parsed.Diagnostics) != 1 || !strings.Contains(parsed.Diagnostics[0].Message, want) {
					t.Fatalf("diagnostics = %v, want one %q", parsed.Diagnostics, want)
				}
			})
		}
	}
}
