package configmap_test

import (
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestApplyDraftKeepsAReusedIncludeUntouchedByAPeerEdit(t *testing.T) {
	entry := "protocol bgp a {\n  neighbor 192.0.2.2 as 64497;\n  include \"options.conf\";\n}\n" +
		"protocol bgp b {\n  neighbor 192.0.2.3 as 64498;\n  include \"options.conf\";\n}\n"
	parsed, root := parseConfigFiles(t, map[string]string{"bird.conf": entry, "options.conf": "hold time 90;\n"})

	files := applyDraft(t, parsed, root, configmap.Draft{Peers: []configmap.PeerDraft{
		{Name: "a", Kind: configmap.ChangeUpdate, Multihop: pointer(int64(4))},
	}})

	want := "protocol bgp a {\n  neighbor 192.0.2.2 as 64497;\n  include \"options.conf\";\n  multihop 4;\n}\n" +
		"protocol bgp b {\n  neighbor 192.0.2.3 as 64498;\n  include \"options.conf\";\n}\n"
	if files["bird.conf"] != want {
		t.Errorf("bird.conf = %q, want %q", files["bird.conf"], want)
	}
	if got := files["options.conf"]; got != "hold time 90;\n" {
		t.Errorf("options.conf = %q, want it unchanged", got)
	}
}

func TestApplyDraftRefusesWritesIntoARepeatedDeclarationFile(t *testing.T) {
	static := "protocol static {\n  ipv4;\n}\n"
	parsed, _ := parseConfigFiles(t, map[string]string{
		"bird.conf":   "include \"static.conf\";\ninclude \"static.conf\";\n",
		"static.conf": static,
	})
	blocks := configmap.StaticBlocks(parsed)
	if len(blocks) != 1 {
		t.Fatalf("static blocks = %v, want 1", blocks)
	}

	tests := []struct {
		name  string
		draft configmap.Draft
		want  string
	}{
		{
			name: "delete of a block read twice",
			draft: configmap.Draft{StaticBlocks: []configmap.StaticBlockDraft{{
				Kind: configmap.ChangeDelete, File: blocks[0].File, FileHash: blocks[0].FileHash, Offset: blocks[0].Offset,
			}}},
			want: "the config reads a protocol static block at this file and offset more than once",
		},
		{
			name: "create in a file read twice",
			draft: configmap.Draft{Policies: []configmap.PolicyDraft{{
				Name: "added", Kind: configmap.ChangeCreate, File: blocks[0].File, Body: pointer("accept;"),
			}}},
			want: "the draft adds a block to a file the config includes more than once",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			edits, err := configmap.ApplyDraft(parsed, tt.draft)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("ApplyDraft = %v, %v, want refusal %q", edits, err, tt.want)
			}
		})
	}
}
