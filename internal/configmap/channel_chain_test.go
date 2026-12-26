package configmap_test

import (
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const chainChannelConfig = `function ok_v4() -> bool { return true; }

protocol bgp P {
  neighbor 10.0.0.2 as 65001;
  ipv4 {
    export filter {
      if (ok_v4()) then {
        bgp_path.prepend(65000);
        accept;
      }
      reject;
    };
  };
}
`

const commentedInlineFilterConfig = `protocol bgp P {
  neighbor 10.0.0.2 as 65001;
  ipv4 {
    import filter {
      # keep this note
      accept;
    };
  };
}
`

// The updater resolves a callable the way it resolves a named filter: BIRD reads a
// function only below the statement that calls it, and only without arguments.
const lateFunctionConfig = `protocol bgp P {
  neighbor 10.0.0.2 as 65001;
  ipv4 { import filter {
      accept;
    }; };
}

function late_v4() -> bool { return true; }
`

const parameterFunctionConfig = `function takes_asn(int asn) -> bool { return bgp_path.last = asn; }

protocol bgp P {
  neighbor 10.0.0.2 as 65001;
  ipv4 { import filter {
      accept;
    }; };
}
`

func chainDraftFor(peer string, direction string, body string, functions ...string) configmap.Draft {
	chain := &configmap.ChannelChainDraft{Body: body, Functions: functions}
	channel := configmap.ChannelDraft{Family: "ipv4"}
	if direction == "import" {
		channel.ImportChain = chain
	} else {
		channel.ExportChain = chain
	}
	return channelDraftFor(peer, channel)
}

const markedROAFunctionConfig = `roa4 table origins;
function marked_v4() -> bool {
  # birdy-channel: ipv6 import
  if roa_check(origins, net, bgp_path.last) = ROA_INVALID then return false;
  return true;
}

protocol bgp P {
  neighbor 10.0.0.2 as 65001;
  ipv4 {
    import none;
    export none;
  };
  ipv6 {
    import none;
    export none;
  };
}
`

func TestApplyDraftPeerChannelChecksFunctionROAFamilyWithoutMarker(t *testing.T) {
	runWriteCases(t, []writeCase{
		{
			name: "the matching family writes the chain call", files: birdConf(markedROAFunctionConfig),
			draft: chainDraftFor("P", "import", "if (marked_v4()) then reject;\naccept;", "marked_v4"),
			want: birdConf(with(markedROAFunctionConfig,
				"    import none;\n    export none;\n  };\n  ipv6",
				"    import filter {\n      if (marked_v4()) then reject;\n      accept;\n    };\n    export none;\n  };\n  ipv6")),
		},
	})
	parsed, _ := parseConfigFiles(t, birdConf(markedROAFunctionConfig))
	draft := configmap.Draft{Peers: []configmap.PeerDraft{{
		Name: "P", Kind: configmap.ChangeUpdate,
		Channels: []configmap.ChannelDraft{{Family: "ipv6", ImportChain: &configmap.ChannelChainDraft{
			Body: "if (marked_v4()) then reject;\naccept;", Functions: []string{"marked_v4"},
		}}},
	}}}
	assertRefused(t, parsed, draft, "the function checks the current route only for the other address family")
}

func TestApplyDraftPeerChannel_WritesAndRemovesInlineFilters(t *testing.T) {
	rewritten := "if (ok_v4()) || (bgp_path.len > 5) then {\n" +
		"  bgp_path.prepend(65000);\n" +
		"  bgp_path.prepend(65000);\n" +
		"  accept;\n" +
		"}\n" +
		"reject;"
	runWriteCases(t, []writeCase{
		{
			name: "the chain the channel states", files: birdConf(chainChannelConfig),
			draft: chainDraftFor("P", "export", rewritten, "ok_v4"),
			want: birdConf(with(chainChannelConfig,
				"      if (ok_v4()) then {\n        bgp_path.prepend(65000);\n        accept;\n      }\n      reject;",
				"      if (ok_v4()) || (bgp_path.len > 5) then {\n        bgp_path.prepend(65000);\n        bgp_path.prepend(65000);\n        accept;\n      }\n      reject;")),
		},
		{
			name: "the chain taken out again", files: birdConf(chainChannelConfig),
			draft: channelDraftFor("P", configmap.ChannelDraft{Family: "ipv4", RemoveExport: true}),
			want: birdConf(with(chainChannelConfig,
				"  ipv4 {\n    export filter {\n      if (ok_v4()) then {\n        bgp_path.prepend(65000);\n        accept;\n      }\n      reject;\n    };\n  };\n}",
				"  ipv4 {\n  };\n}")),
		},
		{
			name: "a plain option over the chain", files: birdConf(chainChannelConfig),
			draft: channelDraftFor("P", configmap.ChannelDraft{Family: "ipv4", Export: &configmap.ChannelFilterRef{Mode: configmap.FilterAll}}),
			want: birdConf(with(chainChannelConfig,
				"    export filter {\n      if (ok_v4()) then {\n        bgp_path.prepend(65000);\n        accept;\n      }\n      reject;\n    };",
				"    export all;")),
		},
	})
	runRefusalCases(t, []refusalCase{
		{
			name: "replacing a commented inline filter", files: birdConf(commentedInlineFilterConfig),
			draft:  chainDraftFor("P", "import", "accept;"),
			reason: commentReason,
		},
		{
			name: "removing a commented inline filter", files: birdConf(commentedInlineFilterConfig),
			draft:  channelDraftFor("P", configmap.ChannelDraft{Family: "ipv4", RemoveImport: true}),
			reason: commentReason,
		},
		{
			name: "a body that closes the filter", files: birdConf(chainChannelConfig),
			draft:  chainDraftFor("P", "export", "accept;\n  };\n  export all;"),
			reason: "the chain body closes the filter block and writes outside it",
		},
		{
			name: "a body with an unclosed block", files: birdConf(chainChannelConfig),
			draft:  chainDraftFor("P", "export", "if (ok_v4()) then {\n  accept;"),
			reason: "the chain body does not parse as the statements of one filter",
		},
		{
			name: "a blank body", files: birdConf(chainChannelConfig),
			draft:  chainDraftFor("P", "export", ""),
			reason: "a filter create or update needs the body to write",
		},
		{
			name: "a whitespace body", files: birdConf(chainChannelConfig),
			draft:  chainDraftFor("P", "export", "  \n\t"),
			reason: "a filter create or update needs the body to write",
		},
		{
			name: "a function the config does not declare", files: birdConf(chainChannelConfig),
			draft:  chainDraftFor("P", "export", "accept;", "missing_v4"),
			reason: "the config has no function with this name",
		},
		{
			name: "a function declared below the peer", files: birdConf(lateFunctionConfig),
			draft:  chainDraftFor("P", "import", "accept;", "late_v4"),
			reason: "the function is declared after this protocol, and BIRD resolves a function name only above the statement that calls it",
		},
		{
			name: "a function that takes arguments", files: birdConf(parameterFunctionConfig),
			draft:  chainDraftFor("P", "import", "accept;", "takes_asn"),
			reason: "a chain calls a function without arguments, so it needs a bool result and no parameters",
		},
	})
}

func TestApplyDraftPeerChannelKeepsAWhereClause(t *testing.T) {
	const config = `function from_peer(int asn) -> bool { return bgp_path.first = asn; }

protocol bgp P {
  local as 64496;
  neighbor 192.0.2.1 as 64497;
  ipv4 {
    import where from_peer(64497);
    export none;
  };
}
`
	const written = "    import where from_peer(64497);"
	block := func(body string) string {
		return "    import filter {\n      " + strings.ReplaceAll(body, "\n", "\n      ") + "\n    };"
	}
	var cases []writeCase
	for _, tc := range []struct{ name, body, want string }{
		{"one accepting rule", "if (from_peer(64498)) then accept;\nreject;", "    import where from_peer(64498);"},
		{"combined conditions", "if (from_peer(64498)) || (net.len < 25) then accept;\nreject;", "    import where (from_peer(64498)) || (net.len < 25);"},
		{"negated condition", "if !(from_peer(64498)) then accept;\nreject;", "    import where !(from_peer(64498));"},
		{"an action", "if (from_peer(64498)) then {\n  preference = 90;\n  accept;\n}\nreject;", ""},
		{"a rejecting rule", "if (from_peer(64498)) then reject;\naccept;", ""},
		{"a second rule", "if (from_peer(64498)) then accept;\nif (net.len < 9) then accept;\nreject;", ""},
		{"an action in the default", "if (from_peer(64498)) then accept;\npreference = 90;\nreject;", ""},
	} {
		want := tc.want
		if want == "" {
			want = block(tc.body)
		}
		cases = append(cases, writeCase{
			name: tc.name, files: birdConf(config), draft: chainDraftFor("P", "import", tc.body),
			want: birdConf(with(config, written, want)),
		})
	}
	filterBlock := with(config, written, block("if (from_peer(64497)) then accept;\nreject;"))
	cases = append(cases, writeCase{
		name: "a filter block stays a block", files: birdConf(filterBlock),
		draft: chainDraftFor("P", "import", "if (from_peer(64498)) then accept;\nreject;"),
		want:  birdConf(with(filterBlock, "64497)) then", "64498)) then")),
	})
	runWriteCases(t, cases)
}
