package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

const chainRulesSetFixture = `define BOGONS_V4 = [ 192.0.2.0/24, 198.51.100.0/24 ];
define BOGONS_V6 = [ 2001:db8::/32 ];
define EDGE_ASN = [ 65000, 65001 ];
function ok_v4() -> bool { return true; }
`

const chainRulesMixedFamilyFixture = chainRulesSetFixture + `define MIXED_V46 = [ 192.0.2.0/24, 2001:db8::/32 ];
`

func chainRulesSetReader(t *testing.T) peerChainReader {
	t.Helper()
	return chainRulesReaderForFixture(t, chainRulesMixedFamilyFixture)
}

func chainRulesReaderForFixture(t *testing.T, fixture string) peerChainReader {
	t.Helper()
	root := t.TempDir()
	entry := filepath.Join(root, "bird.conf")
	if err := os.WriteFile(entry, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	parsed := birdcfg.ParseConfigTree(root, "/bird.conf")
	if len(parsed.Diagnostics) != 0 {
		t.Fatalf("fixture does not parse: %v", parsed.Diagnostics)
	}
	return peerChainReader{catalog: newBGPTemplateCatalog(parsed.Files), localAS: "OWNAS", file: entry}
}

func chainRulesOneCondition(reader peerChainReader, family, direction string, condition chainCondition) (string, string) {
	errs := map[string]string{}
	spec := chainSpec{
		Rules:   []chainRule{{Match: chainMatchAll, Decision: chainReject, Conditions: []chainCondition{condition}}},
		Default: chainDefault{Decision: chainAccept},
	}
	body, ok := reader.chainBody(family, direction, bgpTemplateDirection{Mode: directionModeChain, Rules: spec}, errs)
	if !ok {
		return "", errs[builderChannelInput(family, direction)+"_chain_box"]
	}
	return body, ""
}

func TestChainRulePrefixSetCondition(t *testing.T) {
	reader := chainRulesSetReader(t)
	t.Run("render and read back", func(t *testing.T) { assertChainRulePrefixSetRoundTrip(t, reader) })
	t.Run("refuse what the channel cannot name", func(t *testing.T) { assertChainRulePrefixSetRefusals(t, reader) })
	t.Run("keep an unusable set as an expression", func(t *testing.T) { assertChainRulePrefixSetReader(t, reader) })
}

type chainRuleConditionCase struct {
	name      string
	family    string
	direction string
	condition chainCondition
	want      string
}

func assertChainRulePrefixSetRoundTrip(t *testing.T, reader peerChainReader) {
	t.Helper()
	cases := []chainRuleConditionCase{
		{"ipv4", "ipv4", "import", chainCondition{Kind: chainConditionPrefixSet, Text: "BOGONS_V4"}, "if (net ~ BOGONS_V4) then reject;"},
		{"ipv6", "ipv6", "import", chainCondition{Kind: chainConditionPrefixSet, Text: "BOGONS_V6"}, "if (net ~ BOGONS_V6) then reject;"},
		{"negated", "ipv4", "import", chainCondition{Kind: chainConditionPrefixSet, Text: "BOGONS_V4", Not: true}, "if !(net ~ BOGONS_V4) then reject;"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			body, refusal := chainRulesOneCondition(reader, test.family, test.direction, test.condition)
			if refusal != "" {
				t.Fatalf("refusal = %q", refusal)
			}
			if !strings.Contains(body, test.want) {
				t.Fatalf("body =\n%s\nwant it to state %q", body, test.want)
			}
			read, ok := reader.chainSpec(body, test.family, test.direction)
			if !ok {
				t.Fatalf("the body reads as no chain")
			}
			wantRule := "prefix-set:" + test.condition.Text
			if test.condition.Not {
				wantRule = "!" + wantRule
			}
			if got := chainSpecText(read.Rules); got != "all/reject ["+wantRule+"]\ndefault/accept" {
				t.Errorf("rules =\n%s\nwant the prefix set condition back", got)
			}
		})
	}
}

func assertChainRulePrefixSetRefusals(t *testing.T, reader peerChainReader) {
	t.Helper()
	refusals := []struct {
		name      string
		condition chainCondition
	}{
		{"unknown set", chainCondition{Kind: chainConditionPrefixSet, Text: "NO_SUCH_SET"}},
		{"set of the other family", chainCondition{Kind: chainConditionPrefixSet, Text: "BOGONS_V6"}},
		{"set of mixed families", chainCondition{Kind: chainConditionPrefixSet, Text: "MIXED_V46"}},
		{"AS set as a prefix set", chainCondition{Kind: chainConditionPrefixSet, Text: "EDGE_ASN"}},
		{"no name", chainCondition{Kind: chainConditionPrefixSet}},
	}
	for _, test := range refusals {
		t.Run("refuses "+test.name, func(t *testing.T) {
			body, refusal := chainRulesOneCondition(reader, "ipv4", "import", test.condition)
			if body != "" || !strings.Contains(refusal, "Rule 1, condition 1: choose a prefix set of the ipv4 family.") {
				t.Errorf("body=%q refusal=%q, want the ipv4 prefix set refusal", body, refusal)
			}
		})
	}
}

func assertChainRulePrefixSetReader(t *testing.T, reader peerChainReader) {
	t.Helper()
	for _, condition := range []string{"net ~ NO_SUCH_SET", "net ~ MIXED_V46", "net ~ BOGONS_V6"} {
		t.Run("reads "+condition, func(t *testing.T) {
			body := "# birdy-chain: ipv4 import\nif (" + condition + ") then reject;\naccept;"
			read, ok := reader.chainSpec(body, "ipv4", "import")
			if !ok {
				t.Fatalf("the body reads as no chain")
			}
			want := "all/reject [expression:" + condition + "]\ndefault/accept"
			if got := chainSpecText(read.Rules); got != want {
				t.Errorf("rules =\n%s\nwant the text kept as an expression", got)
			}
		})
	}
}

func TestChainRuleLengthConditions(t *testing.T) {
	reader := chainRulesSetReader(t)
	t.Run("every operator", func(t *testing.T) { assertChainRuleLengthOperators(t, reader) })
	t.Run("length boundaries", func(t *testing.T) { assertChainRuleLengthBoundaries(t, reader) })
	t.Run("read lengths inside the family range", func(t *testing.T) { assertChainRuleLengthReader(t, reader) })
}

func assertChainRuleLengthOperators(t *testing.T, reader peerChainReader) {
	t.Helper()
	for _, op := range []string{">", ">=", "<", "<=", "=", "!="} {
		t.Run(op, func(t *testing.T) {
			condition := chainCondition{Kind: chainConditionPrefixLength, Op: op, Text: "24"}
			body, refusal := chainRulesOneCondition(reader, "ipv4", "import", condition)
			if refusal != "" {
				t.Fatalf("refusal = %q", refusal)
			}
			if want := "if (net.len " + op + " 24) then reject;"; !strings.Contains(body, want) {
				t.Fatalf("body =\n%s\nwant it to state %q", body, want)
			}
			read, ok := reader.chainSpec(body, "ipv4", "import")
			if !ok {
				t.Fatalf("the body reads as no chain")
			}
			want := "all/reject [prefix-length:" + op + " 24]\ndefault/accept"
			if got := chainSpecText(read.Rules); got != want {
				t.Errorf("rules =\n%s\nwant %q", got, want)
			}
		})
	}
}

func assertChainRuleLengthBoundaries(t *testing.T, reader peerChainReader) {
	t.Helper()
	boundaries := []struct {
		name      string
		family    string
		condition chainCondition
		wantTerm  string
		wantError string
	}{
		{"ipv4 lower bound", "ipv4", chainCondition{Kind: chainConditionPrefixLength, Op: ">=", Text: "0"}, "net.len >= 0", ""},
		{"ipv4 upper bound", "ipv4", chainCondition{Kind: chainConditionPrefixLength, Op: "<=", Text: "32"}, "net.len <= 32", ""},
		{"ipv4 one past the bound", "ipv4", chainCondition{Kind: chainConditionPrefixLength, Op: ">", Text: "33"}, "", "Enter a number between 0 and 32."},
		{"ipv6 lower bound", "ipv6", chainCondition{Kind: chainConditionPrefixLength, Op: ">=", Text: "0"}, "net.len >= 0", ""},
		{"ipv6 upper bound", "ipv6", chainCondition{Kind: chainConditionPrefixLength, Op: "<=", Text: "128"}, "net.len <= 128", ""},
		{"ipv6 one past the bound", "ipv6", chainCondition{Kind: chainConditionPrefixLength, Op: ">", Text: "129"}, "", "Enter a number between 0 and 128."},
		{"path lower bound", "ipv4", chainCondition{Kind: chainConditionPathLength, Op: "=", Text: "0"}, "bgp_path.len = 0", ""},
		{"path upper bound", "ipv4", chainCondition{Kind: chainConditionPathLength, Op: ">", Text: "65535"}, "bgp_path.len > 65535", ""},
		{"path one past the bound", "ipv4", chainCondition{Kind: chainConditionPathLength, Op: ">", Text: "65536"}, "", "Enter a number between 0 and 65535."},
		{"negative length", "ipv4", chainCondition{Kind: chainConditionPrefixLength, Op: ">", Text: "-1"}, "", "Enter a whole number."},
		{"length that is not a number", "ipv4", chainCondition{Kind: chainConditionPathLength, Op: ">", Text: "many"}, "", "Enter a whole number."},
		{"operator outside the list", "ipv4", chainCondition{Kind: chainConditionPathLength, Op: "~", Text: "24"}, "", "choose one of the offered operators."},
	}
	for _, test := range boundaries {
		t.Run(test.name, func(t *testing.T) {
			body, refusal := chainRulesOneCondition(reader, test.family, "import", test.condition)
			if test.wantError != "" {
				if !strings.HasPrefix(refusal, "Rule 1, condition 1: ") || !strings.Contains(refusal, test.wantError) {
					t.Errorf("refusal = %q, want %q", refusal, test.wantError)
				}
				return
			}
			if refusal != "" {
				t.Fatalf("refusal = %q", refusal)
			}
			if !strings.Contains(body, "if ("+test.wantTerm+") then reject;") {
				t.Fatalf("body =\n%s\nwant it to state %q", body, test.wantTerm)
			}
		})
	}
}

func assertChainRuleLengthReader(t *testing.T, reader peerChainReader) {
	t.Helper()
	for _, test := range []struct {
		name      string
		family    string
		condition string
		want      string
	}{
		{"ipv4 at the family bound", "ipv4", "net.len <= 32", "prefix-length:<= 32"},
		{"ipv4 past the family bound", "ipv4", "net.len <= 33", "expression:net.len <= 33"},
		{"ipv6 at the family bound", "ipv6", "net.len <= 128", "prefix-length:<= 128"},
		{"ipv6 past the family bound", "ipv6", "net.len <= 129", "expression:net.len <= 129"},
		{"path at the top", "ipv4", "bgp_path.len > 65535", "path-length:> 65535"},
		{"path past the top", "ipv4", "bgp_path.len > 65536", "expression:bgp_path.len > 65536"},
	} {
		t.Run("reads "+test.name, func(t *testing.T) {
			body := "# birdy-chain: " + test.family + " import\nif (" + test.condition + ") then reject;\naccept;"
			read, ok := reader.chainSpec(body, test.family, "import")
			if !ok {
				t.Fatalf("the body reads as no chain")
			}
			want := "all/reject [" + test.want + "]\ndefault/accept"
			if got := chainSpecText(read.Rules); got != want {
				t.Errorf("rules =\n%s\nwant %q", got, want)
			}
		})
	}
}

const chainRulesPrefixSetGolden = `# birdy-chain: ipv4 import
if (net ~ BOGONS_V4) && (net.len >= 8) && (net.len <= 24) then reject;
if (bgp_path.len > 64) then reject;
accept;`

func TestChainRuleGoldenBodyParsesWithBIRD(t *testing.T) {
	reader := chainRulesReaderForFixture(t, chainRulesSetFixture)
	spec := chainSpec{
		Rules: []chainRule{
			{Match: chainMatchAll, Decision: chainReject, Conditions: []chainCondition{
				{Kind: chainConditionPrefixSet, Text: "BOGONS_V4"},
				{Kind: chainConditionPrefixLength, Op: ">=", Text: "8"},
				{Kind: chainConditionPrefixLength, Op: "<=", Text: "24"},
			}},
			{Match: chainMatchAll, Decision: chainReject, Conditions: []chainCondition{{Kind: chainConditionPathLength, Op: ">", Text: "64"}}},
		},
		Default: chainDefault{Decision: chainAccept},
	}
	assertChainRuleGoldenBody(t, reader, spec)
}

func assertChainRuleGoldenBody(t *testing.T, reader peerChainReader, spec chainSpec) {
	t.Helper()
	body, ok := reader.chainBody("ipv4", "import", bgpTemplateDirection{Mode: directionModeChain, Rules: spec}, map[string]string{})
	if !ok || body != chainRulesPrefixSetGolden {
		t.Fatalf("body =\n%s\nwant\n%s", body, chainRulesPrefixSetGolden)
	}
	read, ok := reader.chainSpec(body, "ipv4", "import")
	const want = "all/reject [prefix-set:BOGONS_V4] [prefix-length:>= 8] [prefix-length:<= 24]\nall/reject [path-length:> 64]\ndefault/accept"
	if got := chainSpecText(read.Rules); !ok || got != want {
		t.Errorf("rules = %q, want %q", got, want)
	}
	config := "router id 192.0.2.1;\n" + chainRulesSetFixture + "\nfilter generated {\n" + body + "\n}\nprotocol device {}\n"
	path := filepath.Join(t.TempDir(), "golden.conf")
	writeAdaptiveFile(t, path, config)
	assertBirdParses(t, path)
}
