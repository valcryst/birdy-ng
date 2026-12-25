package web

import (
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestFunctionRulesProjectsConditionsAndActions(t *testing.T) {
	const body = `
  # The match and its return are one rule.
  if ( net = 192.0.2.0/24 || net = 203.0.113.128/27 ) then return true;
  return false;`
	list, err := projectFunctionRules(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Rows) != 2 || list.Rows[0].Kind != "if" || list.Rows[1].Kind != "return" {
		t.Fatalf("rows = %+v", list.Rows)
	}
	row := list.Rows[0]
	if row.Join != "||" || len(row.Terms) != 2 || row.Terms[0].Kind != "prefix" || row.Terms[1].Values[0] != "203.0.113.128/27" {
		t.Fatalf("condition projection = %+v", row)
	}
	if row.Fields.Values[0] != "( net = 192.0.2.0/24 || net = 203.0.113.128/27 )" ||
		row.Body.Braced || row.Body.Rows[0].Fields.Values[0] != "true" || !strings.Contains(row.Before, "# The match") {
		t.Fatalf("source projection = %+v %+v", row, row.Body)
	}
}

func TestFunctionRulesProjectsCasesAndPreservesTrivia(t *testing.T) {
	const body = `
  case roa_check(r6, net, bgp_path.last_nonaggregated) {
    ROA_VALID: {
      /* marker */
      bgp_ext_community.add((unknown 0x4300, 0, 0));
      return false;
    }
    ROA_INVALID, ROA_UNKNOWN: return true;
    else: { return false; }
    # after arms
  }`
	list, err := projectFunctionRules(body)
	if err != nil {
		t.Fatal(err)
	}
	row := list.Rows[0]
	if row.Kind != "case" || row.Fields.Kind != "roa" || !reflect.DeepEqual(row.Fields.Values, []string{"r6", "net", "bgp_path.last_nonaggregated"}) {
		t.Fatalf("selector = %+v", row.Fields)
	}
	arms := row.Body.Rows
	if len(arms) != 3 || arms[1].Fields.Values[0] != "ROA_INVALID, ROA_UNKNOWN" || arms[2].Kind != "else" ||
		!strings.Contains(row.Body.Tail, "# after arms") {
		t.Fatalf("arms = %+v", row.Body)
	}
	add := arms[0].Body.Rows[0]
	if add.Kind != "add-extended" || add.Fields.Values[0] != "(unknown 0x4300, 0, 0)" || !strings.Contains(add.Before, "/* marker */") {
		t.Fatalf("action = %+v, fields = %+v", add, add.Fields)
	}
}

func TestFunctionRulesProjectsScopesAndNonBooleanExpressions(t *testing.T) {
	const body = `
  int count = 0;
  clist seen = -empty-;
  for int asn in bgp_path do {
    if (asn = 1 || (asn = 2 && count = 3)) then { int count = 1; } else count = count + 1;
  }
  case count {
    0, 2..4: return 7;
    else: return count;
  }`
	list, err := projectFunctionRules(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Rows) != 4 || list.Rows[0].Kind != "declare" || list.Rows[2].Kind != "for" || list.Rows[3].Fields.Kind != "expression" {
		t.Fatalf("rows = %+v", list.Rows)
	}
	loop := list.Rows[2]
	if !reflect.DeepEqual(loop.Fields.Values, []string{"int", "asn", "bgp_path"}) {
		t.Fatalf("loop controls = %+v", loop.Fields)
	}
	rule := loop.Body.Rows[0]
	if len(rule.Terms) != 2 || rule.Terms[1].Values[0] != "(asn = 2 && count = 3)" ||
		rule.Body.Rows[0].Kind != "declare" || rule.Else.Rows[0].Kind != "assign" {
		t.Fatalf("nested rule = %+v", rule)
	}
	arms := list.Rows[3].Body.Rows
	if arms[0].Fields.Values[0] != "0, 2..4" || arms[1].Body.Rows[0].Fields.Values[0] != "count" {
		t.Fatalf("non-ROA arms = %+v", arms)
	}
}

func TestFunctionBuilderRefusesMissingAndStalePost(t *testing.T) {
	const original = "  return true;\r\n  # keep line endings"
	edit := functionRules{Digest: functionBodyDigest(original)}
	form := url.Values{"functionBody": {strings.ReplaceAll(original, "\r\n", "\n")}}
	if _, err := edit.postedBody(form, original); err == nil {
		t.Fatal("accepted missing digest")
	}
	form.Set("functionDigest", edit.Digest)
	if got, err := edit.postedBody(form, original); err != nil || got != original {
		t.Fatalf("unchanged body = %q, err = %v", got, err)
	}
	form.Del("functionBody")
	if _, err := edit.postedBody(form, original); err == nil {
		t.Fatal("accepted missing body")
	}
}

func TestFunctionRulesKeepCommentsBeforeACaseSelector(t *testing.T) {
	list, err := projectFunctionRules("  case /* note */ source { else: return true; }")
	if err != nil {
		t.Fatal(err)
	}
	if got := list.Rows[0].CasePrefix; got != "case /* note */ " {
		t.Errorf("case prefix = %q", got)
	}
}
