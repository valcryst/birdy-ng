package configmap_test

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const defineRenameConfig = `define OWN_NETS = [ 192.0.2.0/24, /* lab */ 198.51.100.0/24 ];
define DRAIN = (64500, 1);
# OWN_NETS in a comment stays
function own() -> bool { return net ~ OWN_NETS; }
filter out {
  print "OWN_NETS";
  if net ~ OWN_NETS then { bgp_community.add(DRAIN); accept; }
  reject;
}
`

func TestApplyDraftRenamesADefineAndItsReferences(t *testing.T) {
	body := "\n  if net ~ OWN_NETS then accept;\n  reject;\n"
	runWriteCases(t, []writeCase{
		{
			name:  "set in several files, list layout kept",
			files: map[string]string{"bird.conf": defineRenameConfig + "include \"peer.conf\";\n", "peer.conf": "filter peer { if net ~ OWN_NETS then accept; reject; }\n"},
			draft: configmap.Draft{PrefixSets: []configmap.SetDraft{{
				Name: "OWN_NETS", SetName: "LOCAL_NETS", Kind: configmap.ChangeUpdate, Entries: []string{"192.0.2.0/24", "198.51.100.0/24"},
			}}},
			want: map[string]string{"bird.conf": `define LOCAL_NETS = [ 192.0.2.0/24, /* lab */ 198.51.100.0/24 ];
define DRAIN = (64500, 1);
# OWN_NETS in a comment stays
function own() -> bool { return net ~ LOCAL_NETS; }
filter out {
  print "OWN_NETS";
  if net ~ LOCAL_NETS then { bgp_community.add(DRAIN); accept; }
  reject;
}
include "peer.conf";
`, "peer.conf": "filter peer { if net ~ LOCAL_NETS then accept; reject; }\n"},
		},
		{
			name:  "community with a new value",
			files: birdConf("define DRAIN = (64500, 1);\nfilter out { bgp_community.add(DRAIN); accept; }\n"),
			draft: configmap.Draft{Communities: []configmap.CommunityDraft{{
				Name: "DRAIN", SetName: "SHUTDOWN", Kind: configmap.ChangeUpdate, Value: "(64500, 2)",
			}}},
			want: birdConf("define SHUTDOWN = (64500, 2);\nfilter out { bgp_community.add(SHUTDOWN); accept; }\n"),
		},
		{
			name:  "filter body of the same draft still uses the old name",
			files: birdConf("define OWN_NETS = [ 192.0.2.0/24 ];\nfilter out {\n  accept;\n}\n"),
			draft: configmap.Draft{
				Policies: []configmap.PolicyDraft{{Name: "out", Kind: configmap.ChangeUpdate, Body: &body}},
				PrefixSets: []configmap.SetDraft{{
					Name: "OWN_NETS", SetName: "LOCAL_NETS", Kind: configmap.ChangeUpdate, Entries: []string{"192.0.2.0/24"},
				}},
			},
			want: birdConf("define LOCAL_NETS = [ 192.0.2.0/24 ];\nfilter out {\n  if net ~ LOCAL_NETS then accept;\n  reject;\n}\n"),
		},
	})
}

func TestApplyDraftRefusesADefineRenameItCannotFollow(t *testing.T) {
	rename := func(name string) configmap.SetDraft {
		return configmap.SetDraft{Name: "EDGE_AS", SetName: name, Kind: configmap.ChangeUpdate, Entries: []string{"64500"}}
	}
	const config = "define EDGE_AS = [ 64500 ];\ndefine CORE_AS = [ 64501 ];\n"
	runRefusalCases(t, []refusalCase{
		{
			name:   "taken name",
			files:  birdConf(config),
			draft:  configmap.Draft{ASSets: []configmap.SetDraft{rename("CORE_AS")}},
			reason: "the config already declares this name",
		},
		{
			name:  "name another change of the draft creates",
			files: birdConf(config),
			draft: configmap.Draft{ASSets: []configmap.SetDraft{rename("NEW_AS"),
				{Name: "NEW_AS", Kind: configmap.ChangeCreate, Entries: []string{"64502"}}}},
			reason: "the draft changes the same object twice",
		},
		{
			name:   "local variable of the same name",
			files:  birdConf(config + "function f(int EDGE_AS) -> bool { return EDGE_AS = 64500; }\n"),
			draft:  configmap.Draft{ASSets: []configmap.SetDraft{rename("NEW_AS")}},
			reason: "a filter or function declares a local variable with this name, so the uses cannot be told apart",
		},
	})
}
