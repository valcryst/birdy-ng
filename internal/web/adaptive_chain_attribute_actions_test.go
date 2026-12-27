package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const attributeActionDefines = `define OWNAS = 64500;
define SINK = 192.0.2.9;
define PRIVATE_ASNS = [ 64512..65534 ];
define TAG = (64500, 7);
define LARGE_TAG = (OWNAS, 1, 4);
define EXT_TAG = (rt, OWNAS, 1);
`

func TestChannelActionsReadBackAndPassBIRD(t *testing.T) {
	reader := chainRulesReaderForFixture(t, attributeActionDefines)
	both := []string{"import", "export"}
	for _, tc := range []struct {
		line       string
		kind       chainActionKind
		text       string
		directions []string
	}{
		{"bgp_community.add(TAG);", "add-standard-community", "TAG", both},
		{"bgp_community.delete([(64500, *)]);", "delete-standard-community", "[(64500, *)]", both},
		{"bgp_ext_community.add(EXT_TAG);", "add-extended-community", "EXT_TAG", both},
		{"bgp_ext_community.add((rt, 64500, 100));", "add-extended-community", "(rt, 64500, 100)", both},
		{"bgp_ext_community.add((generic, 0x80060000, 0));", "add-extended-community", "(generic, 0x80060000, 0)", both},
		{"bgp_ext_community.delete([(rt, OWNAS, 100..199)]);", "delete-extended-community", "[(rt, OWNAS, 100..199)]", both},
		{"bgp_ext_community.empty;", "empty-extended-community", "", both},
		{"bgp_large_community.add(LARGE_TAG);", "add-large-community", "LARGE_TAG", both},
		{"bgp_large_community.add((OWNAS, 1, 5));", "add-large-community", "(OWNAS, 1, 5)", both},
		{"bgp_large_community.filter([(OWNAS, *, *)]);", "filter-large-community", "[(OWNAS, *, *)]", both},
		{"bgp_next_hop = 192.0.2.1;", chainActionNextHop, "192.0.2.1", both},
		{"bgp_next_hop = SINK;", chainActionNextHop, "SINK", both},
		{"bgp_origin = ORIGIN_INCOMPLETE;", chainActionOrigin, "ORIGIN_INCOMPLETE", both},
		{"unset(bgp_med);", chainActionUnset, "bgp_med", both},
		{"unset(bgp_local_pref);", chainActionUnset, "bgp_local_pref", both},
		{"unset(bgp_atomic_aggr);", chainActionUnset, "bgp_atomic_aggr", both},
		{"unset(igp_metric);", chainActionUnset, "igp_metric", both},
		{"bgp_path.delete(64512);", chainActionPathDelete, "64512", both},
		{"bgp_path.delete([64512..65534, 4200000000..4294967294]);", chainActionPathDelete, "[64512..65534, 4200000000..4294967294]", both},
		{"bgp_path.delete(PRIVATE_ASNS);", chainActionPathDelete, "PRIVATE_ASNS", both},
		{"dest = RTD_BLACKHOLE;", chainActionBlackhole, "", []string{"import"}},
	} {
		for _, direction := range tc.directions {
			codec := reader.codec("ipv4", direction)
			spec, ok := codec.read(tc.line + "\naccept;")
			if !ok || len(spec.Default.Actions) != 1 {
				t.Errorf("%s: %s is not read as one action: %+v", direction, tc.line, spec.Default.Actions)
				continue
			}
			if got := spec.Default.Actions[0]; got.Kind != tc.kind || got.Text != tc.text {
				t.Errorf("%s: %s is read as %+v", direction, tc.line, got)
			}
		}
		assertBIRDAcceptsFilterLine(t, tc.line)
	}
}

func assertBIRDAcceptsFilterLine(t *testing.T, line string) {
	t.Helper()
	bin := os.Getenv("BIRDY_TEST_BIRD_BINARY")
	if bin == "" {
		return
	}
	path := filepath.Join(t.TempDir(), "bird.conf")
	config := "router id 192.0.2.1;\nprotocol device {}\n" + attributeActionDefines + "filter f { " + line + " accept; }\n"
	if err := os.WriteFile(path, []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(bin, "-p", "-c", path).CombinedOutput(); err != nil {
		t.Errorf("BIRD refuses %s: %s", line, output)
	}
}

func TestChannelActionsRefuseWhatDoesNotFit(t *testing.T) {
	reader := chainRulesReaderForFixture(t, attributeActionDefines)
	for _, tc := range []struct {
		kind       chainActionKind
		text, want string
	}{
		{"add-standard-community", "LARGE_TAG", "large communities"},
		{"add-large-community", "EXT_TAG", "extended communities"},
		{"add-extended-community", "rt:64500", "a community like rt:64500:100"},
		{chainActionNextHop, "192.0.2", "an IP address or a define"},
		{chainActionOrigin, "", "one of the offered origins"},
		{chainActionUnset, "bgp_otc", "one of the offered attributes"},
		{chainActionPathDelete, "64512); reject; (1", "an AS, a define or a set"},
		{chainActionPathDelete, "", "an AS, a define or a set"},
	} {
		codec := reader.codec("ipv4", "import")
		_, problem := codec.actionStatement(chainAction{Kind: tc.kind, Text: tc.text})
		if !strings.Contains(problem, tc.want) {
			t.Errorf("%s with %q: problem %q, want %q", tc.kind, tc.text, problem, tc.want)
		}
	}
}

func TestExtendedCommunityConditionReadsBack(t *testing.T) {
	reader := chainRulesReaderForFixture(t, attributeActionDefines)
	for _, operand := range []string{"EXT_TAG", "(rt, 64500, 100)"} {
		codec := reader.codec("ipv4", "import")
		spec, ok := codec.read("if (" + operand + " ~ bgp_ext_community) then reject;\naccept;")
		if !ok || spec.Rules[0].Conditions[0].Kind != chainConditionCommunity || spec.Rules[0].Conditions[0].Text != operand {
			t.Errorf("%s is read as %+v", operand, spec.Rules)
		}
		assertBIRDAcceptsFilterLine(t, "if ("+operand+" ~ bgp_ext_community) then reject;")
	}
}
