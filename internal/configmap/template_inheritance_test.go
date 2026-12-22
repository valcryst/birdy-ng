package configmap_test

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestProjectInheritance_FlagsWhatItCannotResolveSafely(t *testing.T) {
	const chainReason = "a template this session inherits from cannot be resolved"
	const headReason = "birdy reads template inheritance only from a head of the form protocol bgp NAME from TEMPLATE or template bgp NAME from TEMPLATE"
	tests := []struct {
		name, config string
		peer         int
		problem      string
	}{
		{"no template", "protocol bgp A { neighbor 10.0.0.2 as 65001; }", 0, ""},
		{"one flat template", "template bgp t { multihop 2; }\nprotocol bgp A from t { neighbor 10.0.0.2 as 65001; }", 0, ""},
		{"template without a definition", "protocol bgp A from t { neighbor 10.0.0.2 as 65001; }", 0, "the template this protocol declares from is not defined in the config"},
		{"template defined twice", "template bgp t { }\ntemplate bgp t { }\nprotocol bgp A from t { neighbor 10.0.0.2 as 65001; }", 0, "the template this protocol declares from is defined more than once"},
		{"template from another template", "template bgp base { multihop 2; }\ntemplate bgp t from base { }\nprotocol bgp A from t { neighbor 10.0.0.2 as 65001; }", 0, ""},
		{"template from itself", "template bgp t from t { }\nprotocol bgp A from t { neighbor 10.0.0.2 as 65001; }", 0, chainReason},
		{"template chain with a missing parent", "template bgp t from missing { }\nprotocol bgp A from t { neighbor 10.0.0.2 as 65001; }", 0, chainReason},
		{"template chain with a duplicated parent", "template bgp base { }\ntemplate bgp base { }\ntemplate bgp t from base { }\nprotocol bgp A from t { neighbor 10.0.0.2 as 65001; }", 0, chainReason},
		{"two from clauses", "template bgp t { }\ntemplate bgp u { }\nprotocol bgp A from t from u { neighbor 10.0.0.2 as 65001; }", 0, headReason},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			projection := projectSingleFile(t, test.config)

			if got := projection.Peers[test.peer].InheritanceProblem; got != test.problem {
				t.Errorf("InheritanceProblem = %q, want %q", got, test.problem)
			}
		})
	}
}

func TestProjectInheritance_ResolvesChainValuesAndKeepsCyclesFlagged(t *testing.T) {
	const config = `define OWNAS = 64500;
template bgp base {
  local as OWNAS;
  multihop 2;
}
template bgp mid from base {
  local role peer;
}
template bgp leaf from mid {
  ipv4 { import all; export none; };
}
template bgp loop from loop {
}
protocol bgp A from leaf {
  neighbor 10.0.0.2 as 65001;
}
`
	projection := projectSingleFile(t, config)

	if len(projection.PeerTemplates) != 4 {
		t.Fatalf("templates = %+v, want 4", projection.PeerTemplates)
	}
	base, mid, leaf, loop := projection.PeerTemplates[0], projection.PeerTemplates[1], projection.PeerTemplates[2], projection.PeerTemplates[3]
	for name, problem := range map[string]string{
		"base": base.InheritanceProblem, "mid": mid.InheritanceProblem, "leaf": leaf.InheritanceProblem,
	} {
		if problem != "" {
			t.Errorf("%s InheritanceProblem = %q, want resolved", name, problem)
		}
	}
	if got, want := loop.InheritanceProblem, "the template inheritance forms a cycle"; got != want {
		t.Errorf("loop InheritanceProblem = %q, want %q", got, want)
	}
	if got := leaf.LocalAS; got.Value != "OWNAS" || got.Origin != configmap.OriginInherited || got.InheritedFrom != "base" {
		t.Errorf("leaf local AS = %+v, want inherited OWNAS from base", got)
	}
	if got := leaf.Role; got.Value != "peer" || got.Origin != configmap.OriginInherited || got.InheritedFrom != "mid" {
		t.Errorf("leaf role = %+v, want inherited peer from mid", got)
	}
	if len(leaf.Channels) != 1 || leaf.Channels[0].Import.Origin != configmap.OriginLocal || leaf.Channels[0].Import.Mode != configmap.FilterAll {
		t.Errorf("leaf channels = %+v, want its own ipv4 import all", leaf.Channels)
	}
	peer := projection.Peers[0]
	if peer.InheritanceProblem != "" || peer.LocalAS.InheritedFrom != "base" || peer.Role.InheritedFrom != "mid" || peer.Multihop.Value != "2" {
		t.Errorf("peer = %+v, want resolved chain values", peer)
	}
	if len(peer.Channels) != 1 || peer.Channels[0].Import.InheritedFrom != "leaf" || peer.Channels[0].Import.Origin != configmap.OriginInherited {
		t.Errorf("peer channels = %+v, want ipv4 import inherited from leaf", peer.Channels)
	}
}
