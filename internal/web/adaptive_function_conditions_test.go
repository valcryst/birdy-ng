package web

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func functionFieldsText(f functionRuleFields) string {
	var text strings.Builder
	text.WriteString(f.Open)
	for i, part := range f.Parts {
		text.WriteString(part)
		if i < len(f.Values) {
			text.WriteString(f.Values[i])
		}
	}
	return text.String() + f.Close
}

func TestFunctionRulesTypeConditionsWithoutLosingSource(t *testing.T) {
	for _, tc := range []struct {
		source, kind string
		values       []string
		not          bool
	}{
		{"net  =  192.0.2.0/24", "prefix", []string{"=", "192.0.2.0/24"}, false},
		{"net != LAB_NET", "prefix", []string{"!=", "LAB_NET"}, false},
		{"net ~ [ 192.0.2.0/24{24,28} ]", "prefix-set", []string{"[ 192.0.2.0/24{24,28} ]"}, false},
		{"!(net ~ LAB_NETS)", "prefix-set", []string{"LAB_NETS"}, true},
		{"net.len>24", "prefix-length", []string{">", "24"}, false},
		{"net.type = NET_IP4", "net-type", []string{"=", "NET_IP4"}, false},
		{"bgp_path ~ [= * 64500 * =]", "path-pattern", []string{"* 64500 *"}, false},
		{"bgp_path ~ [\n  0, # reserved\n  64496..64511 ]", "path-set", []string{"[\n  0, # reserved\n  64496..64511 ]"}, false},
		{"bgp_path.last_nonaggregated ~ LAB_ASNS", "as-position", []string{"bgp_path.last_nonaggregated", "~", "LAB_ASNS"}, false},
		{"bgp_path.len > 64", "path-length", []string{">", "64"}, false},
		{"(64500, 1) ~ bgp_community", "community", []string{"(64500, 1)", "bgp_community"}, false},
		{"bgp_large_community ~ [(64500, *, *)]", "community-set", []string{"bgp_large_community", "[(64500, *, *)]"}, false},
		{"roa_check(r4) = ROA_INVALID", "roa", []string{"r4", "=", "ROA_INVALID"}, false},
		{"roa_check(r4, net, bgp_path.last) != ROA_VALID", "roa", []string{"r4", "net", "bgp_path.last", "!=", "ROA_VALID"}, false},
		{"aspa_check_upstream(a1) = ASPA_INVALID", "aspa", []string{"aspa_check_upstream", "a1", "=", "ASPA_INVALID"}, false},
		{"source = RTS_STATIC", "source", []string{"=", "RTS_STATIC"}, false},
		{"source ~ [ RTS_BGP, RTS_STATIC ]", "source", []string{"~", "[ RTS_BGP, RTS_STATIC ]"}, false},
		{"! learned_from(64500)", "function", []string{"learned_from(64500)"}, true},
		{"net !~ LAB_NETS", "expression", []string{"net !~ LAB_NETS"}, false},
		{"defined(bgp_med)", "expression", []string{"defined(bgp_med)"}, false},
		{"source ~ [ RTS_BGP, LAB_SOURCE ]", "expression", []string{"source ~ [ RTS_BGP, LAB_SOURCE ]"}, false},
		{"/* why */ net = 192.0.2.0/24", "prefix", []string{"=", "192.0.2.0/24"}, false},
		{"net /* why */ = 192.0.2.0/24", "expression", []string{"net /* why */ = 192.0.2.0/24"}, false},
	} {
		for _, body := range []string{"\n  if " + tc.source + " then return true;", "\n  return " + tc.source + ";"} {
			list, err := projectFunctionRules(body)
			if err != nil {
				t.Fatalf("%s: %v", body, err)
			}
			row := list.Rows[0]
			if len(row.Terms) != 1 {
				t.Fatalf("%s: terms = %+v", body, row.Terms)
			}
			term := row.Terms[0]
			if term.Kind != tc.kind || !reflect.DeepEqual(term.Values, tc.values) || term.Not != tc.not {
				t.Errorf("%s = %+v", body, term)
			}
			if got := functionFieldsText(term); got != row.Fields.Values[0] {
				t.Errorf("%s is written back as %q", body, got)
			}
		}
	}
}

func TestFunctionRulesTypeActionsAndCaseSelectors(t *testing.T) {
	for source, want := range map[string]struct {
		kind   string
		values []string
	}{
		"bgp_local_pref = 200;":                       {"local-pref", []string{"200"}},
		"preference = 100;":                           {"preference", []string{"100"}},
		"bgp_med = bgp_med + 10;":                     {"med", []string{"bgp_med + 10"}},
		"bgp_next_hop = 192.0.2.1;":                   {"next-hop", []string{"192.0.2.1"}},
		"bgp_origin = ORIGIN_IGP;":                    {"origin", []string{"ORIGIN_IGP"}},
		"dest = RTD_BLACKHOLE;":                       {"blackhole", nil},
		"dest = RTD_UNREACHABLE;":                     {"assign", []string{"dest", "RTD_UNREACHABLE"}},
		"bgp_large_community.empty;":                  {"empty-large", nil},
		"bgp_community.filter([(64500, *)]);":         {"filter-standard", []string{"[(64500, *)]"}},
		"bgp_path.delete(64500);":                     {"path-delete", []string{"64500"}},
		"tag_route(64500, 1);":                        {"call", []string{"tag_route(64500, 1)"}},
		"bgp_path.empty;":                             {"custom", []string{"bgp_path.empty;"}},
		"case source { RTS_BGP: accept; }":            {"case", nil},
		"case net.type { NET_IP4: accept; }":          {"case", nil},
		"case aspa_check_downstream(a1) { else: {} }": {"case", []string{"aspa_check_downstream", "a1"}},
	} {
		list, err := projectFunctionRules("\n  " + source)
		if err != nil {
			t.Fatalf("%s: %v", source, err)
		}
		row := list.Rows[0]
		if row.Kind != want.kind || !reflect.DeepEqual(row.Fields.Values, want.values) {
			t.Errorf("%s = %s %+v", source, row.Kind, row.Fields)
		}
		if row.Body == nil && functionFieldsText(*row.Fields) != source {
			t.Errorf("%s is written back as %q", source, functionFieldsText(*row.Fields))
		}
	}
}

func TestFunctionRuleScopeOffersNamesByType(t *testing.T) {
	env := policyEnv(t)
	writeAdaptiveFile(t, env.confPath, strings.Replace(adaptivePolicyConf, `cli "/run/birdy/bird.ctl";`, `aspa table lab_aspa;
define LAB_ASNS = [ 64496..64511 ];
define LAB_NETS = [ 192.0.2.0/24+ ];
define LAB_TAG = (64500, 7);
define LAB_TAGS = [ (64500, *) ];
define LAB_PREF = 200;
function lab_from(int asn) -> bool { return bgp_path.first = asn; }
function lab_tag(int value) { bgp_med = value; }
include "late.conf";
cli "/run/birdy/bird.ctl";`, 1))
	late := filepath.Join(filepath.Dir(env.confPath), "late.conf")
	writeAdaptiveFile(t, late, "# local helpers\n")
	adoptValidAdaptiveConfig(t, env)
	form, err := env.srv.adaptiveFunctionForm("", "")
	if err != nil || !form.CanSave {
		t.Fatalf("new form not available: %+v (%v)", form, err)
	}
	scope := env.srv.newFunctionRuleScope(form)[late]
	for _, tc := range []struct {
		where string
		names []string
		want  string
	}{
		{"ASPA tables", scope.ASPATables, "lab_aspa"},
		{"prefix sets", scope.PrefixSets, "LAB_NETS"},
		{"AS sets", scope.ASSets, "LAB_ASNS"},
	} {
		if !slices.Contains(tc.names, tc.want) {
			t.Errorf("%s = %v, want %s", tc.where, tc.names, tc.want)
		}
	}
	for _, tc := range []struct {
		where string
		names []functionRuleName
		want  functionRuleName
	}{
		{"conditions", scope.Conditions, functionRuleName{Name: "lab_from", Detail: "int asn"}},
		{"calls", scope.Calls, functionRuleName{Name: "lab_tag", Detail: "int value"}},
		{"numbers", scope.Numbers, functionRuleName{Name: "LAB_PREF", Detail: "200"}},
	} {
		if !slices.Contains(tc.names, tc.want) {
			t.Errorf("%s = %+v, want %+v", tc.where, tc.names, tc.want)
		}
	}
	named := func(names []functionRuleName, name, attribute string) bool {
		return slices.ContainsFunc(names, func(n functionRuleName) bool { return n.Name == name && n.Attribute == attribute })
	}
	if !named(scope.Communities, "LAB_TAG", communityAttribute) || !named(scope.CommunitySets, "LAB_TAGS", communityAttribute) {
		t.Errorf("communities = %+v, sets = %+v", scope.Communities, scope.CommunitySets)
	}
	if slices.ContainsFunc(scope.Conditions, func(n functionRuleName) bool { return n.Name == "lab_tag" }) {
		t.Error("a function without a bool result is offered as a condition")
	}
}
