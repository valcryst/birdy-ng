package configmap_test

import (
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestApplyDraftRefusesOnlyWhatAnIncludeRestates(t *testing.T) {
	const entry = "protocol bgp a {\n  local 192.0.2.5 as 65000;\n  neighbor 192.0.2.2 as 65001;\n  multihop 3;\n  bfd;\n  ipv4;\n  include \"options.conf\";\n}\n"
	multihop := configmap.PeerDraft{Multihop: pointer(int64(4))}
	bfdOff := configmap.PeerDraft{BFD: pointer(false)}
	bfdOn := configmap.PeerDraft{BFD: pointer(true)}
	noIPv4 := configmap.PeerDraft{Channels: []configmap.ChannelDraft{{Family: "ipv4", Present: pointer(false)}}}
	neighbor := configmap.PeerDraft{Neighbor: pointer("192.0.2.9")}
	source := configmap.PeerDraft{SourceAddress: pointer("192.0.2.1")}

	// An empty old and new pair on an allowed case means the draft changes nothing.
	tests := []struct {
		name     string
		options  string
		nested   string
		draft    configmap.PeerDraft
		refused  bool
		old, new string
	}{
		{name: "nested alias of the rewritten option", options: "include \"nested.conf\";\n", nested: "direct;\n", draft: multihop, refused: true},
		{name: "comment and channel option only", options: "# multihop 2;\nipv6 {\n  multihop 2;\n};\n", draft: multihop, old: "multihop 3;", new: "multihop 4;"},
		{name: "wildcard matching nothing", options: "include \"none/*.conf\";\n", draft: multihop, old: "multihop 3;", new: "multihop 4;"},
		{name: "switch block behind a removal", options: "bfd {\n  multiplier 3;\n};\n", draft: bfdOff, refused: true},
		{name: "commented switch behind a removal", options: "# bfd;\n", draft: bfdOff, old: "  bfd;\n", new: ""},
		{name: "switch turned off behind an enabled one", options: "bfd off;\n", draft: bfdOn, refused: true},
		{name: "switch repeated behind an enabled one", options: "bfd;\n", draft: bfdOn},
		{name: "removed channel restated", options: "ipv4 {\n  import all;\n};\n", draft: noIPv4, refused: true},
		{name: "other channel family", options: "ipv6;\n", draft: noIPv4, old: "  ipv4;\n", new: ""},
		{name: "neighbor restated", options: "neighbor 192.0.2.3 as 65001;\n", draft: neighbor, refused: true},
		{name: "source address restated by the other spelling", options: "source address 192.0.2.7;\n", draft: source, refused: true},
		{name: "local statement without an address", options: "local as 65000;\n", draft: source, old: "192.0.2.5", new: "192.0.2.1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, root := parseConfigFiles(t, map[string]string{"bird.conf": entry, "options.conf": tt.options, "nested.conf": tt.nested})
			tt.draft.Name, tt.draft.Kind = "a", configmap.ChangeUpdate
			draft := configmap.Draft{Peers: []configmap.PeerDraft{tt.draft}}

			if tt.refused {
				edits, err := configmap.ApplyDraft(parsed, draft)
				if err == nil || !strings.Contains(err.Error(), "may restate this setting") {
					t.Fatalf("ApplyDraft = %v, %v, want an include refusal", edits, err)
				}
				return
			}
			files := applyDraft(t, parsed, root, draft)

			if want := strings.Replace(entry, tt.old, tt.new, 1); files["bird.conf"] != want {
				t.Errorf("bird.conf = %q, want %q", files["bird.conf"], want)
			}
			if files["options.conf"] != tt.options {
				t.Errorf("options.conf = %q, want it unchanged", files["options.conf"])
			}
		})
	}
}

func TestApplyDraftRefusesAChannelRemovalATemplateIncludeRestates(t *testing.T) {
	parsed, _ := parseConfigFiles(t, map[string]string{
		"bird.conf":    "template bgp t {\n  include \"options.conf\";\n}\nprotocol bgp a from t {\n  neighbor 192.0.2.2 as 65001;\n  ipv4;\n}\n",
		"options.conf": "ipv4 {\n  import all;\n};\n",
	})

	edits, err := configmap.ApplyDraft(parsed, configmap.Draft{Peers: []configmap.PeerDraft{{
		Name: "a", Kind: configmap.ChangeUpdate,
		Channels: []configmap.ChannelDraft{{Family: "ipv4", Present: pointer(false)}},
	}}})

	if err == nil || !strings.Contains(err.Error(), "may restate this setting") {
		t.Fatalf("ApplyDraft = %v, %v, want an include refusal", edits, err)
	}
}
