package configmap_test

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const chainChannelConfig = `function ok_v4() -> bool { return true; }

protocol bgp P {
  neighbor 10.0.0.2 as 65001;
  ipv4 {
    export filter {
      # birdy-chain: ipv4 export
      if (ok_v4()) then {
        bgp_path.prepend(65000);
        accept;
      }
      reject;
    };
  };
}
`

// The channel an operator wrote by hand: no marker, so birdy never reads it as its own.
const handwrittenFilterConfig = `protocol bgp P {
  neighbor 10.0.0.2 as 65001;
  ipv4 {
    import filter {
      if bgp_path.len > 50 then reject;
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
      # birdy-chain: ipv4 import
      accept;
    }; };
}

function late_v4() -> bool { return true; }
`

const parameterFunctionConfig = `function takes_asn(int asn) -> bool { return bgp_path.last = asn; }

protocol bgp P {
  neighbor 10.0.0.2 as 65001;
  ipv4 { import filter {
      # birdy-chain: ipv4 import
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

// A chain birdy wrote is the only inline filter a draft may replace, and the replacement
// keeps the indentation of the statement it stands in.
func TestApplyDraftPeerChannel_ReplacesOnlyAChainBirdyWrote(t *testing.T) {
	rewritten := "# birdy-chain: ipv4 export\n" +
		"if (ok_v4()) || (bgp_path.len > 5) then {\n" +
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
				"      # birdy-chain: ipv4 export\n      if (ok_v4()) then {\n        bgp_path.prepend(65000);\n        accept;\n      }\n      reject;",
				"      # birdy-chain: ipv4 export\n      if (ok_v4()) || (bgp_path.len > 5) then {\n        bgp_path.prepend(65000);\n        bgp_path.prepend(65000);\n        accept;\n      }\n      reject;")),
		},
		{
			name: "the chain taken out again", files: birdConf(chainChannelConfig),
			draft: channelDraftFor("P", configmap.ChannelDraft{Family: "ipv4", RemoveExport: true}),
			want: birdConf(with(chainChannelConfig,
				"  ipv4 {\n    export filter {\n      # birdy-chain: ipv4 export\n      if (ok_v4()) then {\n        bgp_path.prepend(65000);\n        accept;\n      }\n      reject;\n    };\n  };\n}",
				"  ipv4 {\n  };\n}")),
		},
		{
			name: "a plain option over the chain", files: birdConf(chainChannelConfig),
			draft: channelDraftFor("P", configmap.ChannelDraft{Family: "ipv4", Export: &configmap.ChannelFilterRef{Mode: configmap.FilterAll}}),
			want: birdConf(with(chainChannelConfig,
				"    export filter {\n      # birdy-chain: ipv4 export\n      if (ok_v4()) then {\n        bgp_path.prepend(65000);\n        accept;\n      }\n      reject;\n    };",
				"    export all;")),
		},
	})
	runRefusalCases(t, []refusalCase{
		{
			name: "a filter body birdy did not write", files: birdConf(handwrittenFilterConfig),
			draft:  chainDraftFor("P", "import", "# birdy-chain: ipv4 import\naccept;"),
			reason: "an inline filter has no equivalent in birdy's policy model",
		},
		{
			name: "the marker of another direction", files: birdConf(chainChannelConfig),
			draft:  chainDraftFor("P", "export", "# birdy-chain: ipv4 import\naccept;"),
			reason: "an inline chain needs birdy's marker line for this channel direction, which only the form writes",
		},
		{
			name: "a body that closes the filter", files: birdConf(chainChannelConfig),
			draft:  chainDraftFor("P", "export", "# birdy-chain: ipv4 export\naccept;\n  };\n  export all;"),
			reason: "the chain body closes the filter block and writes outside it",
		},
		{
			name: "a function the config does not declare", files: birdConf(chainChannelConfig),
			draft:  chainDraftFor("P", "export", "# birdy-chain: ipv4 export\naccept;", "missing_v4"),
			reason: "the config has no function with this name",
		},
		{
			name: "a function declared below the peer", files: birdConf(lateFunctionConfig),
			draft:  chainDraftFor("P", "import", "# birdy-chain: ipv4 import\naccept;", "late_v4"),
			reason: "the function is declared after this protocol, and BIRD resolves a function name only above the statement that calls it",
		},
		{
			name: "a function that takes arguments", files: birdConf(parameterFunctionConfig),
			draft:  chainDraftFor("P", "import", "# birdy-chain: ipv4 import\naccept;", "takes_asn"),
			reason: "a chain calls a function without arguments, so it needs a bool result and no parameters",
		},
	})
}
