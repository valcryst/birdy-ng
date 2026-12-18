package configmap_test

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestProjectChannelPolicy_JudgesEachDirectionOnTokens(t *testing.T) {
	tests := []struct {
		name, channel string
		importIssue   configmap.PolicyIssue
		exportIssue   configmap.PolicyIssue
	}{
		{"limit, keep filtered and table are no policy", "import limit 100; import keep filtered; import table T_X; export limit 5;", configmap.PolicyIssueNone, configmap.PolicyIssueNone},
		{"limit with an action and comments", "import /* c */ limit /* d */ 5 action block;", configmap.PolicyIssueNone, configmap.PolicyIssueNone},
		{"modeled forms beside a limit", "import all; import limit 5; export filter F;", configmap.PolicyIssueNone, configmap.PolicyIssueNone},
		{"uncommented inline filter", "import filter { accept; };", configmap.PolicyIssueNone, configmap.PolicyIssueNone},
		{"where filter", "import where net.len < 25;", configmap.PolicyIssueNone, configmap.PolicyIssueNone},
		{"named filter with a where", "export filter F where true;", configmap.PolicyIssueNone, configmap.PolicyIssueUnmodeled},
		{"inline filter between comments", "import /* c */ filter /* d */ { accept; };", configmap.PolicyIssueInline, configmap.PolicyIssueNone},
		{"inline filter with a comment in its body", "export filter {\n    # keep\n    accept;\n  };", configmap.PolicyIssueNone, configmap.PolicyIssueInline},
		{"string literals are not comments", `import filter { if ("#/" = "#/") then reject; accept; };`, configmap.PolicyIssueNone, configmap.PolicyIssueNone},
		{"empty inline filter", "export filter { } /* end */;", configmap.PolicyIssueNone, configmap.PolicyIssueInline},
		{"two policy statements", "export all; export /* again */ none;", configmap.PolicyIssueNone, configmap.PolicyIssueDuplicate},
		{"a modeled statement and an inline one", "import all; import filter { accept; };", configmap.PolicyIssueDuplicate, configmap.PolicyIssueNone},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			projection := projectSingleFile(t, "protocol bgp P {\n  neighbor 10.0.0.2 as 65001;\n  ipv4 { "+test.channel+" };\n}\n")

			channel := projection.Peers[0].Channels[0]

			if got := channel.PolicyBlockFor("import").Issue; got != test.importIssue {
				t.Errorf("import issue = %d, want %d", got, test.importIssue)
			}
			if got := channel.PolicyBlockFor("export").Issue; got != test.exportIssue {
				t.Errorf("export issue = %d, want %d", got, test.exportIssue)
			}
		})
	}
}

func TestProjectChannelPolicy_AnUncommentedInlineFilterIsLocalPolicy(t *testing.T) {
	projection := projectSingleFile(t, "protocol bgp P {\n  neighbor 10.0.0.2 as 65001;\n  ipv4 { import filter { accept; }; };\n}\n")

	channel := projection.Peers[0].Channels[0]
	assertEqual(t, "import mode", channel.Import.Mode, configmap.FilterInline)
	assertEqual(t, "import origin", channel.Import.Origin, configmap.OriginLocal)
	assertEqual(t, "import issue", channel.PolicyBlockFor("import").Issue, configmap.PolicyIssueNone)
	requireEqual(t, "unsupported", len(channel.Unsupported), 0)
}

const policyTemplateConfig = `template bgp t {
  ipv4 { import where /* keep */ net.len < 25; export all; };
}

protocol bgp OWN from t {
  neighbor 10.0.0.2 as 65001;
  ipv4 { import all; };
}

protocol bgp LIMITED from t {
  neighbor 10.0.0.3 as 65001;
  ipv4 { import limit 5; };
}

protocol bgp BARE from t {
  neighbor 10.0.0.4 as 65001;
}
`

func TestProjectChannelPolicy_ATemplateStatementCountsUntilTheChannelStatesItsOwn(t *testing.T) {
	projection := projectSingleFile(t, policyTemplateConfig)

	assertEqual(t, "OWN import issue", projection.Peers[0].Channels[0].PolicyBlockFor("import").Issue, configmap.PolicyIssueNone)
	for _, peer := range projection.Peers[1:] {
		block := peer.Channels[0].PolicyBlockFor("import")
		assertEqual(t, peer.Name+" import issue", block.Issue, configmap.PolicyIssueInline)
		assertEqual(t, peer.Name+" construct origin", block.Construct.Origin, configmap.OriginInherited)
		assertEqual(t, peer.Name+" inherited from", block.Construct.InheritedFrom, "t")
		assertEqual(t, peer.Name+" export issue", peer.Channels[0].PolicyBlockFor("export").Issue, configmap.PolicyIssueNone)
	}
}

func TestProjectChannelPolicy_ABlockedNamedFilterIsNotAModeledOne(t *testing.T) {
	projection := projectSingleFile(t, "protocol bgp P {\n  neighbor 10.0.0.2 as 65001;\n  ipv4 { import filter F { accept; }; export filter G; };\n}\n")

	channel := projection.Peers[0].Channels[0]

	assertEqual(t, "import mode", channel.Import.Mode, configmap.FilterUnset)
	assertEqual(t, "import issue", channel.PolicyBlockFor("import").Issue, configmap.PolicyIssueUnmodeled)
	assertEqual(t, "export mode", channel.Export.Mode, configmap.FilterNamed)
	assertEqual(t, "export name", channel.Export.Name, "G")
}
