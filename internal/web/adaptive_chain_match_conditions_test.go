package web

import (
	"path/filepath"
	"testing"
)

const chainCommunityFixture = `define EDGE_STD = (65000, 300);
define EDGE_TAG = (65000, 20, 1);
`

func TestChainRuleCommunityCondition(t *testing.T) {
	reader := chainRulesReaderForFixture(t, chainCommunityFixture)
	for _, test := range []struct{ posted, wantText, wantTerm string }{
		{"EDGE_STD", "EDGE_STD", "EDGE_STD ~ bgp_community"},
		{"EDGE_TAG", "EDGE_TAG", "EDGE_TAG ~ bgp_large_community"},
		{"65000:300", "(65000, 300)", "(65000, 300) ~ bgp_community"},
		{"(65000, 20, 1)", "(65000, 20, 1)", "(65000, 20, 1) ~ bgp_large_community"},
	} {
		t.Run(test.posted, func(t *testing.T) {
			assertChainMatchRoundTrip(t, reader,
				chainCondition{Kind: chainConditionCommunity, Text: test.posted}, test.wantTerm, "community:"+test.wantText)
		})
	}
	const raw = "(65000,300) ~ bgp_community"
	assertChainMatchRoundTrip(t, reader, chainCondition{Kind: chainConditionExpression, Text: raw}, raw, "expression:"+raw)
	assertChainMatchReadOnly(t, reader,
		"(65000, 300) ~ bgp_large_community",
		"EDGE_TAG ~ bgp_community",
	)
}

func assertChainMatchRoundTrip(t *testing.T, reader peerChainReader, condition chainCondition, term, wantRule string) {
	t.Helper()
	body, refusal := chainRulesOneCondition(reader, "ipv4", "import", condition)
	want := "# birdy-chain: ipv4 import\nif (" + term + ") then reject;\naccept;"
	if body != want || refusal != "" {
		t.Fatalf("body = %q, refusal = %q, want %q", body, refusal, want)
	}
	read, ok := reader.chainSpec(body, "ipv4", "import")
	want = "all/reject [" + wantRule + "]\ndefault/accept"
	if got := chainSpecText(read.Rules); !ok || got != want {
		t.Errorf("rules = %q, editable = %t, want %q", got, ok, want)
	}
}

func assertChainMatchReadOnly(t *testing.T, reader peerChainReader, terms ...string) {
	t.Helper()
	for _, term := range terms {
		body := "# birdy-chain: ipv4 import\nif (" + term + ") then reject;\naccept;"
		if read, ok := reader.chainSpec(body, "ipv4", "import"); ok {
			t.Errorf("%q is editable as %q, want read-only", term, chainSpecText(read.Rules))
		}
	}
}

func assertChainCommunitySourceBIRD(t *testing.T, importBody, exportBody string) {
	t.Helper()
	config := "router id 192.0.2.1;\n" + chainCommunityFixture + `
protocol bgp example {
  local as 65000;
  neighbor 192.0.2.2 as 65001;
  ipv4 {
    import filter {
` + importBody + `
    };
    export filter {
` + exportBody + `
    };
  };
}
`
	path := filepath.Join(t.TempDir(), "chain.conf")
	writeAdaptiveFile(t, path, config)
	assertBirdParses(t, path)
}
