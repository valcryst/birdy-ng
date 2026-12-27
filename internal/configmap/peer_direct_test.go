package configmap_test

import (
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestDirectAndMultihopReplaceEachOther(t *testing.T) {
	const entry = "protocol bgp a {\n  local as 64496;\n  neighbor 192.0.2.2 as 64496;\n  STATED}\n"
	direct := configmap.PeerDraft{Multihop: pointer(int64(0))}
	hops := configmap.PeerDraft{Multihop: pointer(int64(3))}
	clear := configmap.PeerDraft{ClearOptions: []string{"multihop"}}
	for _, tt := range []struct {
		name, stated, want string
		draft              configmap.PeerDraft
	}{
		{"multihop to direct", "multihop 2;\n", "direct;\n", direct},
		{"direct to multihop", "direct;\n", "multihop 3;\n", hops},
		{"direct removed", "direct;\n", "", clear},
		{"direct added", "", "direct;\n", direct},
	} {
		t.Run(tt.name, func(t *testing.T) {
			config := func(stated string) string {
				if stated == "" {
					return strings.Replace(entry, "  STATED", "", 1)
				}
				return strings.Replace(entry, "STATED", stated, 1)
			}
			parsed, root := parseConfigFiles(t, map[string]string{"bird.conf": config(tt.stated)})
			tt.draft.Name, tt.draft.Kind = "a", configmap.ChangeUpdate
			files := applyDraft(t, parsed, root, configmap.Draft{Peers: []configmap.PeerDraft{tt.draft}})
			if want := config(tt.want); files["bird.conf"] != want {
				t.Errorf("got %q, want %q", files["bird.conf"], want)
			}
		})
	}
}

func TestDirectBesideMultihopIsNotRewritten(t *testing.T) {
	parsed, _ := parseConfigFiles(t, map[string]string{
		"bird.conf": "protocol bgp a {\n  local as 64496;\n  neighbor 192.0.2.2 as 64496;\n  multihop 2;\n  direct;\n}\n",
	})
	edits, err := configmap.ApplyDraft(parsed, configmap.Draft{Peers: []configmap.PeerDraft{{
		Name: "a", Kind: configmap.ChangeUpdate, Multihop: pointer(int64(4)),
	}}})
	if err == nil {
		t.Fatalf("ApplyDraft = %v, want a refusal: BIRD uses the last of the two", edits)
	}
}
