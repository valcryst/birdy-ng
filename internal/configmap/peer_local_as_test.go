package configmap_test

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestApplyDraftChangesThePeersLocalAS(t *testing.T) {
	const template = "define EDGE_AS = 64496;\ntemplate bgp edge {\n  local as EDGE_AS;\n}\n"
	const inherited = template + "protocol bgp P from edge {\n  neighbor 192.0.2.2 as 64500;\n}\n"
	const own = "protocol bgp P {\n  local 192.0.2.1 as 64496;\n  neighbor 192.0.2.2 as 64500;\n}\n"
	const overridden = template + "protocol bgp P from edge {\n  local as 64501;\n  neighbor 192.0.2.2 as 64500;\n}\n"
	draft := func(change configmap.PeerDraft) configmap.Draft {
		change.Name, change.Kind = "P", configmap.ChangeUpdate
		return configmap.Draft{Peers: []configmap.PeerDraft{change}}
	}
	clear := configmap.PeerDraft{ClearOptions: []string{"local as"}}
	runWriteCases(t, []writeCase{
		{
			name:  "written into the block the template leaves",
			files: birdConf(inherited),
			draft: draft(configmap.PeerDraft{SetTemplate: pointer(""), LocalASText: pointer("EDGE_AS")}),
			want:  birdConf(template + "protocol bgp P {\n  neighbor 192.0.2.2 as 64500;\n  local as EDGE_AS;\n}\n"),
		},
		{
			name:  "an address on the same statement stays",
			files: birdConf(own),
			draft: draft(configmap.PeerDraft{LocalASText: pointer("64502")}),
			want:  birdConf(with(own, "as 64496;", "as 64502;")),
		},
		{
			name:  "removed so the template applies again",
			files: birdConf(overridden),
			draft: draft(clear),
			want:  birdConf(inherited),
		},
		{
			name:  "removed from beside an address",
			files: birdConf(own),
			draft: draft(clear),
			want:  birdConf(with(own, "local 192.0.2.1 as 64496;", "local 192.0.2.1;")),
		},
	})
}

func TestApplyDraftRefusesALocalASItCannotPlace(t *testing.T) {
	change := func(value string) configmap.Draft {
		return configmap.Draft{Peers: []configmap.PeerDraft{{Name: "P", Kind: configmap.ChangeUpdate, LocalASText: pointer(value)}}}
	}
	runRefusalCases(t, []refusalCase{{
		name:   "stated twice",
		files:  birdConf("protocol bgp P {\n  local as 64496;\n  local as 64497;\n  neighbor 192.0.2.2 as 64500;\n}\n"),
		draft:  change("64498"),
		reason: "the option is set more than once in this block",
	}})
}

func TestApplyDraftStillCreatesAPeerStoredWithANumericLocalAS(t *testing.T) {
	number, remote := int64(64496), int64(64500)
	runWriteCases(t, []writeCase{{
		name:  "stored by an earlier version",
		files: birdConf(""),
		draft: configmap.Draft{Peers: []configmap.PeerDraft{{
			Name: "P", Kind: configmap.ChangeCreate, LocalAS: &number, RemoteAS: &remote, Neighbor: pointer("192.0.2.2"),
		}}},
		want: birdConf("protocol bgp P {\n  neighbor 192.0.2.2 as 64500;\n  local as 64496;\n}\n"),
	}})
}
