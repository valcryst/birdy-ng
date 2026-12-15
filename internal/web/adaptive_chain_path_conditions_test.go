package web

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const chainPathFixture = `define AS_SET = [ 64500, 65000..65010 ];
define OWNAS = 65000;
`

func TestChainRuleASSet(t *testing.T) {
	reader := chainRulesReaderForFixture(t, chainPathFixture)
	for _, test := range []struct {
		condition chainCondition
		term      string
	}{
		{chainCondition{Kind: chainConditionPathSet, Text: "AS_SET"}, "bgp_path ~ AS_SET"},
		{chainCondition{Kind: chainConditionASPosition, Position: "first", Mode: "set", Text: "AS_SET"}, "bgp_path.first ~ AS_SET"},
		{chainCondition{Kind: chainConditionASPosition, Position: "last", Mode: "set", Text: "AS_SET"}, "bgp_path.last ~ AS_SET"},
		{chainCondition{Kind: chainConditionASPosition, Position: "last_nonaggregated", Mode: "asn", Text: "64500"}, "bgp_path.last_nonaggregated = 64500"},
		{chainCondition{Kind: chainConditionASPosition, Position: "first", Mode: "asn", Text: "OWNAS"}, "bgp_path.first = OWNAS"},
		{chainCondition{Kind: chainConditionASPosition, Position: "last", Mode: "asn", Text: "4294967295"}, "bgp_path.last = 4294967295"},
	} {
		t.Run(test.term, func(t *testing.T) {
			assertChainPathRoundTrip(t, reader, "import", test.condition, test.term)
			assertChainPathRoundTrip(t, reader, "export", test.condition, test.term)
		})
	}
	for _, test := range []struct{ position, mode, text, problem string }{
		{"first", "asn", "0", "Enter a number between 1 and 4294967295."},
		{"first", "asn", "4294967296", "Enter a number between 1 and 4294967295."},
		{"len", "asn", "64500", "choose an AS path position."},
		{"first", "peer", "64500", "choose an AS number or an AS set."},
	} {
		assertPathConditionRefused(t, chainCondition{Kind: chainConditionASPosition,
			Position: test.position, Mode: test.mode, Text: test.text}, test.problem)
	}
	t.Run("BIRD", func(t *testing.T) { assertChainPathBIRD(t, reader) })
}

func assertPathConditionRefused(t *testing.T, condition chainCondition, problem string) {
	t.Helper()
	body, refusal := chainRulesOneCondition(peerChainReader{}, "ipv4", "import", condition)
	if want := "Rule 1, condition 1: " + problem; body != "" || refusal != want {
		t.Errorf("condition %+v: body = %q, refusal = %q, want %q", condition, body, refusal, want)
	}
}

func assertChainPathRoundTrip(t *testing.T, reader peerChainReader, direction string, condition chainCondition, term string) {
	t.Helper()
	body, refusal := chainRulesOneCondition(reader, "ipv4", direction, condition)
	want := "# birdy-chain: ipv4 " + direction + "\nif (" + term + ") then reject;\naccept;"
	if body != want || refusal != "" {
		t.Fatalf("body = %q, refusal = %q, want %q", body, refusal, want)
	}
	read, ok := reader.chainSpec(body, "ipv4", direction)
	if !ok || len(read.Rules.Rules) != 1 || !reflect.DeepEqual(read.Rules.Rules[0].Conditions, []chainCondition{condition}) {
		t.Errorf("read = %+v, editable = %t, want condition %+v", read.Rules, ok, condition)
	}
}

func assertChainPathBIRD(t *testing.T, reader peerChainReader) {
	t.Helper()
	const rules = `if (bgp_path ~ [= * 65000 * =]) && (bgp_path ~ AS_SET) then reject;
if (bgp_path ~ [= 1 2+ 3 =]) || (bgp_path ~ [= * 3..5 [7, 9] ? =]) then reject;
if (bgp_path.first ~ AS_SET) && (bgp_path.last = OWNAS) && (bgp_path.last_nonaggregated = 64500) then reject;
accept;`
	var filters strings.Builder
	for _, direction := range []string{"import", "export"} {
		body := "# birdy-chain: ipv4 " + direction + "\n" + rules
		spec, ok := reader.chainSpec(body, "ipv4", direction)
		if !ok {
			t.Fatalf("golden %s body is not editable", direction)
		}
		rendered, ok := reader.chainBody("ipv4", direction, spec, map[string]string{})
		if !ok || rendered != body {
			t.Fatalf("%s rendered %q, want %q", direction, rendered, body)
		}
		filters.WriteString(direction + " filter {\n" + rendered + "\n};\n")
	}
	config := "router id 192.0.2.1;\n" + chainPathFixture + `
protocol bgp example {
  local as 65000;
  neighbor 192.0.2.2 as 65001;
  ipv4 {
` + filters.String() + "  };\n}\n"
	path := filepath.Join(t.TempDir(), "chain.conf")
	writeAdaptiveFile(t, path, config)
	assertBirdParses(t, path)
}
