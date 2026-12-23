package configmap_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const (
	policyFormReason  = "birdy cannot rewrite this form of the policy"
	duplicateReason   = "the option is set more than once in this block"
	commentReason     = "the statement carries a comment birdy would drop"
	includeReason     = "an include in this block may state or change the policy, which birdy does not read"
	templateChainText = "a template this session inherits from cannot be resolved"
)

const multicastFirstConfig = `protocol bgp P {
  neighbor 10.0.0.2 as 65001;
  ipv4 multicast {
    import all;
    export all;
  };
  ipv4 {
    import all;
  };
}
`

const multicastOnlyConfig = `protocol bgp P {
  neighbor 10.0.0.2 as 65001;
  ipv4 multicast {
    import all;
  };
}
`

const commentedChannelConfig = `protocol bgp P {
  neighbor 10.0.0.2 as 65001;
  ipv4 /* unicast */ { import all; export all; } /* end */;
}
`

// The closing brace inside the comment must not be taken for the end of the block.
const commentedBraceConfig = `protocol bgp P {
  neighbor 10.0.0.2 as 65001;
  ipv4 { import all; } /*
  }
*/;
}
`

const effectivePolicyConfig = `template bgp subprefixed {
  ipv4 { export in 10.0.0.0/8 all; };
}

template bgp filtered {
  ipv4 { export where /* keep */ net.len < 25; import all; };
}

template bgp chained from filtered {
}

template bgp plain {
  ipv4 { import all; export all; };
}

protocol bgp OWN_ALL from subprefixed {
  neighbor 10.0.0.2 as 65001;
  ipv4 { export all; };
}

protocol bgp INHERITS_WHERE from filtered {
  neighbor 10.0.0.3 as 65001;
}

protocol bgp OVERRIDES_WHERE from filtered {
  neighbor 10.0.0.4 as 65001;
  ipv4 { export all; };
}

protocol bgp CHAINED from chained {
  neighbor 10.0.0.5 as 65001;
}

protocol bgp PLAIN from plain {
  neighbor 10.0.0.6 as 65001;
}
`

func channelOf(body string) string {
	return "protocol bgp P {\n  neighbor 10.0.0.2 as 65001;\n  ipv4 { " + body + " };\n}\n"
}

func importNone(peer string) configmap.Draft {
	return channelDraftFor(peer, configmap.ChannelDraft{Family: "ipv4", Import: filterNone})
}

func exportNone(peer string) configmap.Draft {
	return channelDraftFor(peer, configmap.ChannelDraft{Family: "ipv4", Export: filterNone})
}

func importLimit(peer string) configmap.Draft {
	limit := int64(5)
	return channelDraftFor(peer, configmap.ChannelDraft{Family: "ipv4", ImportLimit: &limit})
}

func TestApplyDraftPeerChannel_WritesOnlyTheUnicastChannel(t *testing.T) {
	forward := channelOf("import all;") + "\nfilter F { accept; }\n"
	backward := "filter F { accept; }\n\n" + channelOf("import all;")
	namedF := channelDraftFor("P", configmap.ChannelDraft{Family: "ipv4", Import: &configmap.ChannelFilterRef{Mode: configmap.FilterNamed, Name: "F"}})

	runWriteCases(t, []writeCase{
		{
			name: "multicast block precedes the unicast block", files: birdConf(multicastFirstConfig), draft: importNone("P"),
			want: birdConf(with(multicastFirstConfig, "    import all;\n  };\n}\n", "    import none;\n  };\n}\n")),
		},
		{
			name: "multicast is the only block", files: birdConf(multicastOnlyConfig), draft: importNone("P"),
			want: birdConf(with(multicastOnlyConfig, "  };\n}\n", "  };\n  ipv4 {\n    import none;\n  };\n}\n")),
		},
		{
			name: "comments sit between the tokens", files: birdConf(commentedChannelConfig), draft: importNone("P"),
			want: birdConf(with(commentedChannelConfig, "{ import all;", "{ import none;")),
		},
		{
			name: "brace inside a comment after the block", files: birdConf(commentedBraceConfig), draft: exportNone("P"),
			want: birdConf(with(commentedBraceConfig, "ipv4 { import all; }", "ipv4 {\n    import all;\n    export none;\n  }")),
		},
		{
			name: "filter declared above the peer", files: birdConf(backward), draft: namedF,
			want: birdConf(with(backward, "import all;", "import filter F;")),
		},
		{
			name: "template override of a clean template statement", files: birdConf(effectivePolicyConfig), draft: exportNone("PLAIN"),
			want: birdConf(with(effectivePolicyConfig, "neighbor 10.0.0.6 as 65001;\n", "neighbor 10.0.0.6 as 65001;\n  ipv4 {\n    export none;\n  };\n")),
		},
		{
			name: "local statement that masks an inherited where", files: birdConf(effectivePolicyConfig), draft: exportNone("OVERRIDES_WHERE"),
			want: birdConf(with(effectivePolicyConfig, "10.0.0.4 as 65001;\n  ipv4 { export all; };", "10.0.0.4 as 65001;\n  ipv4 { export none; };")),
		},
		{
			name: "limit beside an inherited export in", files: birdConf(effectivePolicyConfig), draft: importLimit("OWN_ALL"),
			want: birdConf(with(effectivePolicyConfig, "10.0.0.2 as 65001;\n  ipv4 { export all; };", "10.0.0.2 as 65001;\n  ipv4 {\n    export all;\n    import limit 5;\n  };")),
		},
		{
			name: "limit beside a resolved template chain", files: birdConf(effectivePolicyConfig), draft: importLimit("CHAINED"),
			want: birdConf(with(effectivePolicyConfig, "neighbor 10.0.0.5 as 65001;\n", "neighbor 10.0.0.5 as 65001;\n  ipv4 {\n    import limit 5;\n  };\n")),
		},
		{
			name: "filter override through a resolved template chain", files: birdConf(effectivePolicyConfig), draft: importNone("CHAINED"),
			want: birdConf(with(effectivePolicyConfig, "neighbor 10.0.0.5 as 65001;\n", "neighbor 10.0.0.5 as 65001;\n  ipv4 {\n    import none;\n  };\n")),
		},
	})
	runRefusalCases(t, []refusalCase{
		{
			name: "filter declared below the peer", files: birdConf(forward), draft: namedF,
			reason: "the filter is declared after this protocol, and BIRD resolves a filter name only above the statement that uses it",
		},
		{
			name: "filter beside a broken template chain",
			files: birdConf(`template bgp orphan from missing {
}
protocol bgp BROKEN from orphan {
  neighbor 10.0.0.5 as 65001;
}
`), draft: importNone("BROKEN"),
			reason: templateChainText,
		},
	})
}

func TestApplyDraftPeerChannel_ReflowsAnInlineBlockWhenItGainsStatements(t *testing.T) {
	const config = `template bgp versatel {
  ipv4 { import all; };
}

protocol bgp P from versatel {
  neighbor 10.0.0.2 as 8881;
  ipv4 { import keep filtered on; };
}
`
	const chained = `protocol bgp P {
  neighbor 10.0.0.2 as 65001;
  ipv4 { import filter {
      if bgp_path.len > 50 then reject;
      accept;
    }; };
}
`
	runWriteCases(t, []writeCase{
		{
			name: "replace one statement and add two limits", files: birdConf(config),
			draft: channelDraftFor("P", configmap.ChannelDraft{
				Family: "ipv4", SetImportKeepFiltered: pointer(false),
				ImportLimit: pointer(int64(100)), ImportLimitAction: pointer("block"),
				ExportLimit: pointer(int64(100)), ExportLimitAction: pointer("block"),
			}),
			want: birdConf(with(config,
				"  ipv4 { import keep filtered on; };",
				"  ipv4 {\n    import keep filtered off;\n    import limit 100 action block;\n    export limit 100 action block;\n  };")),
		},
		{
			name: "add a limit beside a multiline inline filter", files: birdConf(chained),
			draft: importLimit("P"),
			want: birdConf(with(chained,
				"  ipv4 { import filter {\n      if bgp_path.len > 50 then reject;\n      accept;\n    }; };",
				"  ipv4 {\n    import filter {\n      if bgp_path.len > 50 then reject;\n      accept;\n    };\n    import limit 5;\n  };")),
		},
	})
}

func TestApplyDraftPeerChannel_RefusesWhatItCannotReadAsOnePolicy(t *testing.T) {
	emptyBraceInComment := "protocol bgp P {\n  neighbor 10.0.0.2 as 65001;\n  ipv4 {\n  } /*\n  }\n*/;\n}\n"
	runRefusalCases(t, []refusalCase{
		{"commented where filter", birdConf(channelOf("import /* old */ where net.len < 25;")), importNone("P"), commentReason},
		{"two policy statements", birdConf(channelOf("import all; import filter F;")), importNone("P"), duplicateReason},
		{"commented inline filter", birdConf(channelOf("import filter { /* keep */ accept; };")), importNone("P"), commentReason},
		{"unicast block twice", birdConf(channelOf("import all; };\n  ipv4 { import none;")), importNone("P"), duplicateReason},
		{"empty block, brace inside the comment", birdConf(emptyBraceInComment), exportNone("P"), commentReason},
		{"inherited export in survives a local export all", birdConf(effectivePolicyConfig), exportNone("OWN_ALL"), policyFormReason},
		{"inherited commented where would be overridden by a new statement", birdConf(effectivePolicyConfig), exportNone("INHERITS_WHERE"), commentReason},
		{"broken template chain", birdConf("template bgp orphan from missing { }\nprotocol bgp BROKEN from orphan { neighbor 10.0.0.5 as 65001; }\n"), importNone("BROKEN"), templateChainText},
	})
}

func TestApplyDraftPeerChannel_RefusesWhenAnIncludeMayHideThePolicy(t *testing.T) {
	files := map[string]string{
		"bird.conf": "include \"templates.conf\";\ninclude \"peers.conf\";\n",
		"templates.conf": `template bgp T_INC {
  include "template-tail.conf";
}

template bgp T_PREFIX {
  ipv4 {
    export in 10.0.0.0/8 all;
    include "prefix-tail.conf";
  };
}

template bgp T_INC_FIRST {
  ipv4 {
    include "first-tail.conf";
    export all;
  };
}

template bgp T_PLAIN_INC {
  ipv4 {
    include "plain-tail.conf";
  };
}
`,
		"template-tail.conf": "ipv4 { import where net.len < 25; };\n",
		"prefix-tail.conf":   "export where net.len < 25;\n",
		"first-tail.conf":    "export where net.len < 25;\n",
		"plain-tail.conf":    "export where net.len < 25;\n",
		"channel-tail.conf":  "import where net.len < 25;\n",
		"peer-tail.conf":     "ipv4 { export all; };\n",
		"peers.conf": `protocol bgp CHANNEL_INC {
  neighbor 10.0.0.2 as 65001;
  ipv4 {
    include "channel-tail.conf";
  };
}

protocol bgp PEER_INC {
  neighbor 10.0.0.3 as 65001;
  include "peer-tail.conf";
  ipv4 { import all; };
}

protocol bgp TEMPLATE_INC from T_INC {
  neighbor 10.0.0.4 as 65001;
  ipv4 { export all; };
}

protocol bgp WITH_PREFIX from T_PREFIX {
  neighbor 10.0.0.5 as 65001;
  ipv4 { export all; };
}

protocol bgp WITHOUT_PREFIX from T_PLAIN_INC {
  neighbor 10.0.0.6 as 65001;
  ipv4 { export all; };
}

protocol bgp INC_BEFORE_EXPORT from T_INC_FIRST {
  neighbor 10.0.0.7 as 65001;
  ipv4 { export all; };
}
`,
	}
	tests := []struct {
		peer, direction string
	}{
		{"CHANNEL_INC", "import"}, {"PEER_INC", "import"}, {"TEMPLATE_INC", "import"},
		{"WITH_PREFIX", "export"}, {"WITHOUT_PREFIX", "export"}, {"INC_BEFORE_EXPORT", "export"},
	}
	for _, test := range tests {
		t.Run(test.peer, func(t *testing.T) {
			parsed, _ := parseConfigFiles(t, files)
			var session configmap.BGPSession
			for _, peer := range configmap.ProjectConfig(parsed).Peers {
				if peer.Name == test.peer {
					session = peer
				}
			}
			if got := session.Channels[0].PolicyBlockFor(test.direction).Issue; got != configmap.PolicyIssueIncluded {
				t.Errorf("projected %s issue = %d, want PolicyIssueIncluded", test.direction, got)
			}
			changed := importNone(test.peer)
			if test.direction == "export" {
				changed = exportNone(test.peer)
			}

			assertRefused(t, parsed, changed, includeReason)

			// A plain-number limit would drop an action the include may state.
			assertRefused(t, parsed, importLimit(test.peer), includeReason)
		})
	}
	t.Run("a peer on a template without an include stays editable", func(t *testing.T) {
		files["peers.conf"] += "\nprotocol bgp PLAIN from T_CLEAN {\n  neighbor 10.0.0.8 as 65001;\n}\n"
		files["templates.conf"] += "\ntemplate bgp T_CLEAN {\n  ipv4 { import all; };\n}\n"
		parsed, root := parseConfigFiles(t, files)

		if got := applyDraft(t, parsed, root, exportNone("PLAIN"))["peers.conf"]; !strings.Contains(got, "export none;") {
			t.Errorf("export none draft wrote nothing:\n%s", got)
		}
		if got := applyDraft(t, parsed, root, importLimit("PLAIN"))["peers.conf"]; !strings.Contains(got, "import limit 5;") {
			t.Errorf("import limit draft wrote no limit:\n%s", got)
		}
	})
}

// BIRD replaces a limit statement as a whole, so a rewrite has to name the action the
// channel applies today; a limit birdy cannot read, or one set twice, stays as written.
func TestApplyDraftPeerChannel_CarriesTheLimitAction(t *testing.T) {
	const config = `template bgp T {
  ipv4 { import limit 100 action restart; };
}

protocol bgp INHERITED from T {
  neighbor 10.0.0.2 as 65001;
}

protocol bgp OFF {
  neighbor 10.0.0.3 as 65001;
  ipv4 { import limit off; };
}

protocol bgp TWICE {
  neighbor 10.0.0.4 as 65001;
  ipv4 { import limit 5; import limit 6; };
}

protocol bgp SYMBOL {
  neighbor 10.0.0.5 as 65001;
  ipv4 { import limit CAP; };
}
`
	parsed, root := parseConfigFiles(t, birdConf(config))
	draft := configmap.Draft{Peers: []configmap.PeerDraft{
		channelPeerDraft("INHERITED", configmap.ChannelDraft{
			Family: "ipv4", ImportLimit: pointer(int64(5)),
			ReceiveLimit: pointer(int64(7)), ReceiveLimitAction: pointer("warn"), ExportLimitOff: true,
		}),
		channelPeerDraft("OFF", configmap.ChannelDraft{Family: "ipv4", ImportLimit: pointer(int64(5))}),
	}}
	got := applyDraft(t, parsed, root, draft)["bird.conf"]
	want := with(config,
		"neighbor 10.0.0.2 as 65001;\n",
		"neighbor 10.0.0.2 as 65001;\n  ipv4 {\n    import limit 5 action restart;\n    receive limit 7 action warn;\n    export limit off;\n  };\n",
		"ipv4 { import limit off; };", "ipv4 { import limit 5; };")
	assertEqual(t, "bird.conf after overriding two limits", got, want)

	runRefusalCases(t, []refusalCase{
		{name: "the limit set twice", files: birdConf(config), draft: importLimit("TWICE"), reason: duplicateReason},
		{
			name: "a limit birdy cannot read", files: birdConf(config),
			draft:  importLimit("SYMBOL"),
			reason: "birdy rewrites a limit only as a number or off, with one of BIRD's four actions; another form stays as written",
		},
		{
			name: "off beside an action", files: birdConf(config),
			draft: channelDraftFor("OFF", configmap.ChannelDraft{
				Family: "ipv4", ImportLimitOff: true, ImportLimitAction: pointer("warn"),
			}),
			reason: "a limit that is off takes no action",
		},
	})
}

const removableOverrideConfig = `template bgp T {
  local as 1;
  ipv4 { import all; };
}

protocol bgp EXTERNAL from T {
  neighbor 10.0.0.2 as 65001;
  ipv4 {
    import none;
    export all;
    import limit 50;
  };
}

protocol bgp INTERNAL from T {
  neighbor 10.0.0.3 as 1;
  ipv4 {
    export all;
  };
}
`

func TestApplyDraftPeerChannel_RemovesLocalOptions(t *testing.T) {
	parsed, root := parseConfigFiles(t, birdConf(removableOverrideConfig))
	draft := configmap.Draft{Peers: []configmap.PeerDraft{
		channelPeerDraft("EXTERNAL", configmap.ChannelDraft{Family: "ipv4", RemoveImport: true, RemoveImportLimit: true}),
		channelPeerDraft("INTERNAL", configmap.ChannelDraft{Family: "ipv4", RemoveExport: true}),
	}}

	got := applyDraft(t, parsed, root, draft)["bird.conf"]

	want := with(removableOverrideConfig,
		"    import none;\n    export all;\n    import limit 50;\n", "    export all;\n",
		"as 1;\n  ipv4 {\n    export all;\n  };", "as 1;\n  ipv4 {\n  };",
	)
	assertEqual(t, "bird.conf after removing channel options", got, want)
}

func TestApplyDraftPeerChannel_RefusesARemovalBIRDWouldRejectOrCannotMean(t *testing.T) {
	files := birdConf(removableOverrideConfig)
	runRefusalCases(t, []refusalCase{
		{
			name: "an eBGP export no template states", files: files,
			draft:  channelDraftFor("EXTERNAL", configmap.ChannelDraft{Family: "ipv4", RemoveExport: true}),
			reason: "removing this statement leaves an eBGP channel without an explicit policy, which BIRD 3 rejects, and the template states none",
		},
		{
			name: "an option the channel does not state itself", files: files,
			draft:  channelDraftFor("INTERNAL", configmap.ChannelDraft{Family: "ipv4", RemoveImport: true}),
			reason: "the channel states no such option itself, so there is nothing to remove",
		},
		{
			name: "removing and setting one option", files: files,
			draft:  channelDraftFor("EXTERNAL", configmap.ChannelDraft{Family: "ipv4", RemoveImport: true, Import: filterNone}),
			reason: "the draft removes and sets the same channel option",
		},
	})
}

func TestApplyDraftRefusesEBGPPolicyGapsThroughTemplateChain(t *testing.T) {
	const (
		missingReason = "BIRD 3 rejects an eBGP channel without an explicit policy, and the template states none: enter all, none or filter NAME"
		removalReason = "removing this statement leaves an eBGP channel without an explicit policy, which BIRD 3 rejects, and the template states none"
	)
	neighbor, remoteAS := "10.0.0.1", int64(65001)
	tests := []struct {
		name    string
		config  string
		draft   configmap.Draft
		blocked []configmap.DraftBlocker
	}{
		{
			name: "create a bare channel on a chained eBGP template",
			config: `template bgp base {
  local as 65000;
  ipv4 { import all; };
}

template bgp leaf from base {
}

protocol device {}
`,
			draft: configmap.Draft{Peers: []configmap.PeerDraft{{
				Name: "NEW", Kind: configmap.ChangeCreate, Template: "leaf",
				Neighbor: &neighbor, RemoteAS: &remoteAS,
				Channels: []configmap.ChannelDraft{{Family: "ipv4"}},
			}}},
			blocked: []configmap.DraftBlocker{{Object: "peer NEW", Field: "ipv4 export", Reason: missingReason}},
		},
		{
			name: "remove the last explicit policy on a chained eBGP peer",
			config: `template bgp base {
  local as 65000;
}

template bgp leaf from base {
}

protocol bgp P from leaf {
  neighbor 10.0.0.2 as 65001;
  ipv4 {
    import none;
    export all;
  };
}
`,
			draft:   channelDraftFor("P", configmap.ChannelDraft{Family: "ipv4", RemoveExport: true}),
			blocked: []configmap.DraftBlocker{{Object: "peer P", Field: "ipv4 export", Reason: removalReason}},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			parsed, _ := parseConfigFiles(t, birdConf(test.config))

			edits, err := configmap.ApplyDraft(parsed, test.draft)

			refusal := &configmap.UpdateError{}
			if !errors.As(err, &refusal) {
				t.Fatalf("ApplyDraft = %v, %v; want a refusal", edits, err)
			}
			if edits != nil {
				t.Errorf("ApplyDraft returned edits; want none: %v", edits)
			}
			if !reflect.DeepEqual(refusal.Blocked, test.blocked) {
				t.Errorf("blocked = %v, want %v", refusal.Blocked, test.blocked)
			}
		})
	}
}

func TestApplyDraftRemovesLocalEBGPPolicyWhenTemplateChainSuppliesOne(t *testing.T) {
	const config = `template bgp base {
  local as 65000;
  ipv4 { export none; };
}

template bgp leaf from base {
}

protocol bgp P from leaf {
  neighbor 10.0.0.2 as 65001;
  ipv4 {
    import none;
    export all;
  };
}
`
	parsed, root := parseConfigFiles(t, birdConf(config))

	got := applyDraft(t, parsed, root, channelDraftFor("P", configmap.ChannelDraft{Family: "ipv4", RemoveExport: true}))["bird.conf"]

	want := with(config, "    import none;\n    export all;\n", "    import none;\n")
	if got != want {
		t.Errorf("bird.conf after the removal:\n%s\nwant:\n%s", got, want)
	}
}

// The names say nothing about direction, and a legacy marker must neither choose
// nor block the channel a filter is assigned to.
const markedFilterConfig = `filter imp_CUSTOMER_v4 {
  # birdy-channel: ipv4 import
  accept;
}

filter exp_CUSTOMER_v6 {
  # birdy-channel: ipv6 export
  accept;
}

filter unreadable_marker {
  # birdy-channel: ipv4
  accept;
}

filter nonsense_marker {
  # birdy-channel: ipv9 sideways
  accept;
}

filter raw_v6 { accept; }

protocol bgp P {
  neighbor 10.0.0.2 as 65001;
  ipv4 { import none; export all; };
  ipv6 { import all; export none; };
}
`

func TestApplyDraftPeerChannelReadsROAFamilyWithoutMarker(t *testing.T) {
	const config = `roa4 table origins;
roa6 table other_origins;

filter check_v6 {
  if roa_check(origins, net, bgp_path.last) = ROA_INVALID then bgp_community.add((65000, 1));
  accept;
}

filter explicit_prefix {
  if roa_check(origins, 192.0.2.0/24, bgp_path.last) = ROA_INVALID then reject;
  accept;
}

filter checks_both {
  if roa_check(origins) = ROA_INVALID then reject;
  if roa_check(other_origins) = ROA_INVALID then reject;
  accept;
}

protocol bgp P {
  local as 65000;
  neighbor 192.0.2.1 as 65001;
  ipv4 { import none; export none; };
  ipv6 { import none; export none; };
}
`
	parsed, root := parseConfigFiles(t, birdConf(config))
	channels := configmap.FilterChannelMarkers(parsed)
	for _, tc := range []struct{ name, family, direction string }{
		{"check_v6", "ipv4", "export"},
		{"explicit_prefix", "ipv6", "import"},
		{"checks_both", "ipv6", "import"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !channels[tc.name].Fits(tc.family, tc.direction) {
				t.Fatalf("%s is not offered for %s %s", tc.name, tc.family, tc.direction)
			}
			channel := configmap.ChannelDraft{Family: tc.family}
			if tc.direction == "export" {
				channel.Export = namedFilter(tc.name)
			} else {
				channel.Import = namedFilter(tc.name)
			}
			got := applyDraft(t, parsed, root, channelDraftFor("P", channel))["bird.conf"]
			if !strings.Contains(got, tc.direction+" filter "+tc.name+";") {
				t.Fatalf("assignment is missing:\n%s", got)
			}
		})
	}
	if channels["check_v6"].Fits("ipv6", "import") {
		t.Error("the IPv4 ROA check is offered on IPv6")
	}
	assertRefused(t, parsed, channelDraftFor("P", configmap.ChannelDraft{Family: "ipv6", Import: namedFilter("check_v6")}),
		"the policy checks the current route against a ROA table for the other address family")
}

func TestApplyDraftPeerChannelKeepsROAFamilyWhenLegacyMarkerNamesAnotherFamily(t *testing.T) {
	const config = `roa4 table origins;

filter marked_v6 {
  # birdy-channel: ipv6 import
  if roa_check(origins, net, bgp_path.last) = ROA_INVALID then reject;
  accept;
}

protocol bgp P {
  local as 65000;
  neighbor 192.0.2.1 as 65001;
  ipv4 { import none; export none; };
  ipv6 { import none; export none; };
}
`
	parsed, _ := parseConfigFiles(t, birdConf(config))
	channels := configmap.FilterChannelMarkers(parsed)
	if marker := channels["marked_v6"]; marker.Family != "ipv4" || marker.Direction != "" || marker.Stated {
		t.Fatalf("marker = %+v, want only the IPv4 ROA family", marker)
	}
	runWriteCases(t, []writeCase{
		{
			name: "the ROA family allows IPv4 export", files: birdConf(config),
			draft: channelDraftFor("P", configmap.ChannelDraft{Family: "ipv4", Export: namedFilter("marked_v6")}),
			want:  birdConf(with(config, "ipv4 { import none; export none; };", "ipv4 { import none; export filter marked_v6; };")),
		},
	})
	assertRefused(t, parsed, channelDraftFor("P", configmap.ChannelDraft{Family: "ipv6", Import: namedFilter("marked_v6")}),
		"the policy checks the current route against a ROA table for the other address family")
}

func namedFilter(name string) *configmap.ChannelFilterRef {
	return &configmap.ChannelFilterRef{Mode: configmap.FilterNamed, Name: name}
}

func TestApplyDraftPeerChannelAssignsMarkedFiltersByChannelOnly(t *testing.T) {
	runWriteCases(t, []writeCase{
		{
			name: "the same import-marked filter in both directions", files: birdConf(markedFilterConfig),
			draft: channelDraftFor("P", configmap.ChannelDraft{Family: "ipv4", Import: namedFilter("imp_CUSTOMER_v4"), Export: namedFilter("imp_CUSTOMER_v4")}),
			want:  birdConf(with(markedFilterConfig, "ipv4 { import none; export all; };", "ipv4 { import filter imp_CUSTOMER_v4; export filter imp_CUSTOMER_v4; };")),
		},
		{
			name: "an export-marked filter in both directions", files: birdConf(markedFilterConfig),
			draft: channelDraftFor("P", configmap.ChannelDraft{Family: "ipv6", Import: namedFilter("exp_CUSTOMER_v6"), Export: namedFilter("exp_CUSTOMER_v6")}),
			want:  birdConf(with(markedFilterConfig, "ipv6 { import all; export none; };", "ipv6 { import filter exp_CUSTOMER_v6; export filter exp_CUSTOMER_v6; };")),
		},
		{
			name: "a marker of another family does not block the channel", files: birdConf(markedFilterConfig),
			draft: channelDraftFor("P", configmap.ChannelDraft{Family: "ipv6", Export: namedFilter("imp_CUSTOMER_v4")}),
			want:  birdConf(with(markedFilterConfig, "ipv6 { import all; export none; };", "ipv6 { import all; export filter imp_CUSTOMER_v4; };")),
		},
		{
			name: "an incomplete legacy marker does not block", files: birdConf(markedFilterConfig),
			draft: channelDraftFor("P", configmap.ChannelDraft{Family: "ipv4", Export: namedFilter("unreadable_marker")}),
			want:  birdConf(with(markedFilterConfig, "ipv4 { import none; export all; };", "ipv4 { import none; export filter unreadable_marker; };")),
		},
		{
			name: "an invalid legacy marker does not block", files: birdConf(markedFilterConfig),
			draft: channelDraftFor("P", configmap.ChannelDraft{Family: "ipv6", Import: namedFilter("nonsense_marker")}),
			want:  birdConf(with(markedFilterConfig, "ipv6 { import all;", "ipv6 { import filter nonsense_marker;")),
		},
		{
			name: "a filter without a marker", files: birdConf(markedFilterConfig),
			draft: channelDraftFor("P", configmap.ChannelDraft{Family: "ipv6", Export: namedFilter("raw_v6")}),
			want:  birdConf(with(markedFilterConfig, "ipv6 { import all; export none; };", "ipv6 { import all; export filter raw_v6; };")),
		},
	})
}

// A create that overrides a template limit names the action the template states, because
// BIRD would otherwise apply its default, disable, to the plain number.
func TestApplyDraftPeerCreate_CarriesTheTemplateLimitAction(t *testing.T) {
	const config = `template bgp T {
  local as 65000;
  ipv4 {
    import all;
    export none;
    import limit 5000 action warn;
  };
}

protocol device {}
`
	parsed, root := parseConfigFiles(t, birdConf(config))
	neighbor, remoteAS, limit := "10.0.0.1", int64(65001), int64(6000)
	draft := configmap.Draft{Peers: []configmap.PeerDraft{{
		Name: "NEW", Kind: configmap.ChangeCreate, Template: "T",
		Neighbor: &neighbor, RemoteAS: &remoteAS,
		Channels: []configmap.ChannelDraft{{Family: "ipv4", ImportLimit: &limit}},
	}}}

	got := applyDraft(t, parsed, root, draft)["bird.conf"]
	want := config + `
protocol bgp NEW from T {
  neighbor 10.0.0.1 as 65001;
  ipv4 {
    import limit 6000 action warn;
  };
}
`
	assertEqual(t, "bird.conf after the create", got, want)

	unreadable, _ := parseConfigFiles(t, birdConf(with(config, "import limit 5000 action warn;", "import limit CAP;")))
	assertRefused(t, unreadable, draft, "birdy rewrites a limit only as a number or off, with one of BIRD's four actions; another form stays as written")
}
