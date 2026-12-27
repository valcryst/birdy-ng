package web

import (
	"html"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const filterEditPath = "/policies/edge_in/edit"

func handWrittenFilterForm() url.Values {
	return url.Values{
		"policyBuilder": {"1"}, "editMode": {"chain"}, "filter_default_action": {"accept"},
		"filter_rule_0_action": {"reject"}, "filter_rule_0_match": {"any"},
		"filter_rule_0_cond_0_kind": {"prefix"}, "filter_rule_0_cond_0_op": {"="}, "filter_rule_0_cond_0_text": {"192.0.2.0/24"},
		"filter_rule_0_cond_1_kind": {"prefix"}, "filter_rule_0_cond_1_op": {"="}, "filter_rule_0_cond_1_text": {"198.51.100.0/24"},
		"filter_rule_1_action":      {"reject"},
		"filter_rule_1_cond_0_kind": {"path-length"}, "filter_rule_1_cond_0_op": {">"}, "filter_rule_1_cond_0_text": {"64"},
		"filter_default_act_0_kind": {"local-pref"}, "filter_default_act_0_number": {"200"},
	}
}

func TestAdaptiveFilterEditPatchesOnlyChangedValues(t *testing.T) {
	env := policyEnv(t)
	if bin := os.Getenv("BIRDY_TEST_BIRD_BINARY"); bin != "" {
		env.srv.birdBinary = bin
	}
	const block = "filter edge_in {\n\t# keep documentation space out\n\tif net = 192.0.2.0/24 || net = 198.51.100.0/24 then reject; /* trailing note */\n\t# local pref for the rest\n\tif bgp_path.len > 64 then reject; else bgp_local_pref /* measured */ = 200;\n\taccept;\n  \n  }"
	const conf = "router id 10.99.0.1;\n" + block + "\nprotocol device {}\ncli \"/run/birdy/bird.ctl\";\n"
	writeAdaptiveFile(t, env.confPath, conf)
	adoptValidAdaptiveConfig(t, env)
	page := env.do(t, "GET", filterEditPath, nil).Body.String()
	for _, want := range []string{`name="editMode" value="chain"`, `bird.conf (entry file)`, `name="filter_default_act_0_number"`, `value="200"`} {
		if !strings.Contains(page, want) {
			t.Errorf("builder lacks %q", want)
		}
	}
	pre := regexp.MustCompile(`(?s)data-preview-body[^>]*>.*?<pre class="code-block">(.*?)</pre>`).FindStringSubmatch(page)
	if len(pre) != 2 || html.UnescapeString(pre[1]) != block {
		t.Fatal("initial preview did not preserve the filter exactly")
	}
	form := handWrittenFilterForm()
	form.Set("draftView", shownDraftView(t, env, filterEditPath))
	assertSeeOther(t, postAdaptiveForm(t, env, filterEditPath, cloneAdaptivePolicyEditForm(form)), "unchanged filter")
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("unchanged filter left a draft (found=%v, err=%v)", ok, err)
	}
	form.Set("filter_rule_0_cond_1_text", "203.0.113.0/24")
	form.Set("filter_default_act_0_number", "300")
	want := strings.NewReplacer("198.51.100.0/24", "203.0.113.0/24", "= 200", "= 300").Replace(block)
	if res := policyEditPreview(t, env, filterEditPath, form); res.Err != "" || res.Preview != want {
		t.Fatalf("preview = %+v, want the two substitutions only", res)
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("preview left a draft (found=%v, err=%v)", ok, err)
	}
	assertSeeOther(t, postAdaptiveForm(t, env, filterEditPath, form), "stage changed filter")
	changes := storedDraft(t, env).Changes
	if len(changes.Policies) != 1 || changes.Policies[0].Name != "edge_in" {
		t.Fatalf("unexpected draft: %+v", changes)
	}
	assertAdaptiveCandidateExact(t, env, changes, "bird.conf", strings.Replace(conf, block, want, 1))
	if got := readAdaptiveFile(t, env.confPath); got != conf {
		t.Fatal("staging changed the config file")
	}
}

func TestAdaptiveFilterEditRefusesUnresolvedExpressionsInPreviewAndStage(t *testing.T) {
	env := policyEnv(t)
	writeAdaptiveFile(t, env.confPath, adaptivePolicyEditHandWrittenConf)
	adoptValidAdaptiveConfig(t, env)
	if bin := os.Getenv("BIRDY_TEST_BIRD_BINARY"); bin != "" {
		env.srv.birdBinary = bin
	} else {
		env.srv.birdBinary = failingBirdBinary(t, "bird: bird.conf:4:5 undefined symbol")
	}
	form := handWrittenFilterForm()
	form.Set("draftView", shownDraftView(t, env, filterEditPath))
	form.Set("filter_rule_0_cond_0_kind", "expression")
	form.Set("filter_rule_0_cond_0_text", "missing_predicate()")
	if res := policyEditPreview(t, env, filterEditPath, form); res.Preview != "" || !strings.Contains(res.Err, "bird -p rejected the filter") {
		t.Fatalf("preview = %+v, want candidate refusal", res)
	}
	if rec := postAdaptiveForm(t, env, filterEditPath, form); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `value="missing_predicate()"`) {
		t.Fatalf("stage returned %d and did not retain the input", rec.Code)
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("invalid filter left a draft (found=%v, err=%v)", ok, err)
	}
}

func TestAdaptiveFilterEditValidationAndCommunityOptions(t *testing.T) {
	env := policyEnv(t)
	if bin := os.Getenv("BIRDY_TEST_BIRD_BINARY"); bin != "" {
		env.srv.birdBinary = bin
	}
	const conf = `router id 10.99.0.1;
roa4 table origin4;
aspa table edge_aspa;
function early() -> bool { return true; }
filter edge_in {
  if roa_check(origin4) = ROA_INVALID then reject "invalid origin";
  if aspa_check_downstream(edge_aspa) = ASPA_INVALID then reject;
  bgp_ext_community.add((rt, 65000, 10));
  bgp_large_community.filter([(65000, *, *)]);
  bgp_community.empty;
  accept;
}
function late() -> bool { return true; }
roa4 table late_roa;
protocol device {}
cli "/run/birdy/bird.ctl";
`
	writeAdaptiveFile(t, env.confPath, conf)
	adoptValidAdaptiveConfig(t, env)
	page := env.do(t, "GET", filterEditPath, nil).Body.String()
	for _, want := range []string{`name="filter_rule_0_log" aria-label="Log message" placeholder="Optional log text" value="invalid origin"`, `value="roa" selected`, `value="origin4" selected`, `value="aspa" selected`, `value="edge_aspa" selected`,
		`value="add-extended-community" selected`, `value="filter-large-community" selected`, `value="empty-standard-community" selected`, `value="early"`} {
		if !strings.Contains(page, want) {
			t.Errorf("builder lacks %q", want)
		}
	}
	for _, notWanted := range []string{`value="late"`, `value="late_roa"`} {
		if strings.Contains(page, notWanted) {
			t.Errorf("builder offers %q before its declaration", notWanted)
		}
	}
	form := url.Values{
		"policyBuilder": {"1"}, "editMode": {"chain"}, "draftView": {shownDraftView(t, env, filterEditPath)},
		"filter_rule_0_action": {"reject"}, "filter_rule_0_log": {"invalid origin"},
		"filter_rule_0_cond_0_kind": {"roa"}, "filter_rule_0_cond_0_text": {"origin4"}, "filter_rule_0_cond_0_op": {"= ROA_UNKNOWN"},
		"filter_rule_1_action":      {"reject"},
		"filter_rule_1_cond_0_kind": {"aspa"}, "filter_rule_1_cond_0_text": {"edge_aspa"}, "filter_rule_1_cond_0_op": {"= ASPA_INVALID"}, "filter_rule_1_cond_0_mode": {"upstream"},
		"filter_default_action":     {"accept"},
		"filter_default_act_0_kind": {"add-extended-community"}, "filter_default_act_0_text": {"(rt, 65000, 20)"},
		"filter_default_act_1_kind": {"filter-large-community"}, "filter_default_act_1_text": {"[(65000, *, *)]"},
		"filter_default_act_2_kind": {"empty-standard-community"},
	}
	res := policyEditPreview(t, env, filterEditPath, form)
	if res.Err != "" {
		t.Fatal(res.Err)
	}
	for _, want := range []string{`roa_check(origin4) = ROA_UNKNOWN then reject "invalid origin";`, `aspa_check_upstream(edge_aspa)`, `bgp_ext_community.add((rt, 65000, 20));`, `bgp_large_community.filter([(65000, *, *)]);`} {
		if !strings.Contains(res.Preview, want) {
			t.Errorf("preview lacks %q: %s", want, res.Preview)
		}
	}
	form.Set("filter_rule_0_cond_0_text", "edge_aspa")
	if res := policyEditPreview(t, env, filterEditPath, form); res.Preview != "" || !strings.Contains(res.Err, "Choose a validation table") {
		t.Fatalf("ASPA table used for ROA check: %+v", res)
	}
}

func TestAdaptiveFilterEditLogMessages(t *testing.T) {
	env := policyEnv(t)
	if bin := os.Getenv("BIRDY_TEST_BIRD_BINARY"); bin != "" {
		env.srv.birdBinary = bin
	}
	const conf = `router id 10.99.0.1;
define rejection_note = "blocked prefix";
filter edge_in {
  if net = 192.0.2.0/24 then reject rejection_note;
  accept "old default";
}
protocol device {}
cli "/run/birdy/bird.ctl";
`
	writeAdaptiveFile(t, env.confPath, conf)
	adoptValidAdaptiveConfig(t, env)
	page := env.do(t, "GET", filterEditPath, nil).Body.String()
	_, blankRule, _ := strings.Cut(page, `<template data-rule-template="rule">`)
	blankRule, _, _ = strings.Cut(blankRule, "</template>")
	if !strings.Contains(blankRule, `name="filter_rule_0_log"`) {
		t.Error("new rules must also have a plain text log field")
	}
	for _, want := range []string{
		`name="filter_rule_0_message" aria-label="Log message (BIRD expression)" placeholder="BIRD expression" value="rejection_note"`,
		`name="filter_default_log" aria-label="Log message" placeholder="Optional log text" value="old default"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("builder lacks %q", want)
		}
	}
	form := url.Values{
		"policyBuilder": {"1"}, "editMode": {"chain"}, "draftView": {shownDraftView(t, env, filterEditPath)},
		"filter_rule_0_action": {"reject"}, "filter_rule_0_message": {"rejection_note"},
		"filter_rule_0_cond_0_kind": {"prefix"}, "filter_rule_0_cond_0_op": {"="}, "filter_rule_0_cond_0_text": {"192.0.2.0/24"},
		"filter_default_action": {"accept"},
	}
	form.Set("filter_default_log", `new "default"`)
	if res := policyEditPreview(t, env, filterEditPath, form); !strings.Contains(res.Err, "cannot contain double quotes") || res.Preview != "" {
		t.Fatalf("preview = %+v, want a log message error", res)
	}
	form.Set("filter_default_log", "")
	if res := policyEditPreview(t, env, filterEditPath, form); res.Err != "" || !strings.Contains(res.Preview, "reject rejection_note;\n  accept;") {
		t.Fatalf("preview = %+v, want only the default log removed", res)
	}
	form.Set("filter_default_log", ` accepted via A\B; #1 `)
	assertSeeOther(t, postAdaptiveForm(t, env, filterEditPath, form), "stage filter log message")
	want := strings.Replace(conf, "old default", ` accepted via A\B; #1 `, 1)
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bird.conf", want)
}

func TestAdaptiveFilterRenameKeepsChannelBindings(t *testing.T) {
	env := policyEnv(t)
	if bin := os.Getenv("BIRDY_TEST_BIRD_BINARY"); bin != "" {
		env.srv.birdBinary = bin
	}
	const conf = `router id 10.99.0.1;
# edge_in is documented here
filter edge_in { reject "edge_in"; }
filter already_used { accept; }
protocol bgp edge {
  local as 64500;
  neighbor 192.0.2.1 as 64501;
  ipv4 { import filter edge_in; export filter edge_in; };
}
cli "/run/birdy/bird.ctl";
`
	writeAdaptiveFile(t, env.confPath, conf)
	adoptValidAdaptiveConfig(t, env)
	form := url.Values{
		"policyBuilder": {"1"}, "editMode": {"chain"}, "draftView": {shownDraftView(t, env, filterEditPath)},
		"name": {"already_used"}, "filter_default_action": {"reject"}, "filter_default_log": {"edge_in"},
	}
	if res := policyEditPreview(t, env, filterEditPath, form); res.Err == "" || res.Preview != "" {
		t.Fatalf("preview = %+v, want a name conflict", res)
	}
	form.Set("name", "renamed")
	if res := policyEditPreview(t, env, filterEditPath, form); res.Err != "" || res.Preview != `filter renamed { reject "edge_in"; }` {
		t.Fatalf("rename preview = %+v", res)
	}
	assertSeeOther(t, postAdaptiveForm(t, env, filterEditPath, form), "stage filter rename")
	want := strings.NewReplacer("filter edge_in {", "filter renamed {", "filter edge_in;", "filter renamed;").Replace(conf)
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bird.conf", want)
	if got := env.do(t, "GET", filterEditPath, nil).Body.String(); !strings.Contains(got, `name="name" class="mono" value="renamed"`) {
		t.Fatal("builder did not reopen the pending rename")
	}
	raw := url.Values{"block": {`filter renamed_again { reject "edge_in"; }`}}
	assertSeeOther(t, postAdaptiveForm(t, env, filterEditPath, raw), "stage raw filter rename")
	want = strings.NewReplacer("filter renamed {", "filter renamed_again {", "filter renamed;", "filter renamed_again;").Replace(want)
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bird.conf", want)
	if got := readAdaptiveFile(t, env.confPath); got != conf {
		t.Fatal("staging changed the config file")
	}
}

func TestAdaptiveFilterEditKeepsUnsupportedControlFlowInBIRDCode(t *testing.T) {
	env := policyEnv(t)
	const conf = `router id 10.99.0.1;
filter edge_in {
  case source {
    RTS_STATIC: accept;
    else: reject;
  }
}
protocol device {}
cli "/run/birdy/bird.ctl";
`
	writeAdaptiveFile(t, env.confPath, conf)
	adoptValidAdaptiveConfig(t, env)
	page := env.do(t, "GET", filterEditPath, nil).Body.String()
	if !strings.Contains(page, "cannot be represented as numbered rules") || !strings.Contains(page, "case source") || strings.Contains(page, `name="policyBuilder"`) {
		t.Fatal("the builder offered to rewrite a case or hid the original code")
	}
	form := url.Values{"block": {`filter edge_in { reject; }`}, "draftView": {shownDraftView(t, env, filterEditPath+"?mode=code")}}
	if rec := env.do(t, "POST", filterEditPath, form); rec.Code != http.StatusSeeOther {
		t.Fatalf("BIRD code edit returned %d", rec.Code)
	}
	if policies := storedDraft(t, env).Changes.Policies; len(policies) != 1 || policies[0].Kind != configmap.ChangeUpdate {
		t.Fatalf("BIRD code edit did not stage a filter update: %+v", policies)
	}
}

func TestAdaptiveFilterEditContinuesAfterARule(t *testing.T) {
	env := policyEnv(t)
	if bin := os.Getenv("BIRDY_TEST_BIRD_BINARY"); bin != "" {
		env.srv.birdBinary = bin
	}
	const conf = `router id 192.0.2.1;
function suspicious() -> bool { return net.len > 24; }
filter edge_in {
  if suspicious() then bgp_community.add((64500,  1)); # only marked
  if net.len < 8 then {
    bgp_local_pref = 50;
    bgp_med = 10;
  }
  if net.len = 9 then reject;
  accept;
}
protocol device {}
cli "/run/birdy/bird.ctl";
`
	writeAdaptiveFile(t, env.confPath, conf)
	adoptValidAdaptiveConfig(t, env)
	page := env.do(t, "GET", filterEditPath, nil).Body.String()
	if got := strings.Count(page, `<option value="continue" selected>Continue</option>`); got != 2 {
		t.Fatalf("page shows %d continuing rules, want 2", got)
	}
	_, fallback, _ := strings.Cut(page, `name="filter_default_action"`)
	fallback, _, _ = strings.Cut(fallback, "</select>")
	if strings.Contains(fallback, `value="continue"`) {
		t.Error("the default must decide, but it offers Continue")
	}
	form := url.Values{
		"policyBuilder": {"1"}, "editMode": {"chain"}, "draftView": {shownDraftView(t, env, filterEditPath)},
		"filter_rule_0_action": {"continue"}, "filter_rule_0_cond_0_kind": {"function"}, "filter_rule_0_cond_0_text": {"suspicious"},
		"filter_rule_0_act_0_kind": {"add-standard-community"}, "filter_rule_0_act_0_text": {"(64500, 1)"},
		"filter_rule_1_action": {"continue"}, "filter_rule_1_cond_0_kind": {"prefix-length"}, "filter_rule_1_cond_0_op": {"<"}, "filter_rule_1_cond_0_text": {"8"},
		"filter_rule_1_act_0_kind": {"local-pref"}, "filter_rule_1_act_0_number": {"50"},
		"filter_rule_1_act_1_kind": {"med"}, "filter_rule_1_act_1_number": {"10"},
		"filter_rule_2_action": {"reject"}, "filter_rule_2_cond_0_kind": {"prefix-length"}, "filter_rule_2_cond_0_op": {"="}, "filter_rule_2_cond_0_text": {"9"},
		"filter_default_action": {"accept"},
	}
	assertSeeOther(t, postAdaptiveForm(t, env, filterEditPath, cloneAdaptivePolicyEditForm(form)), "unchanged filter")
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("unchanged filter left a draft (found=%v, err=%v)", ok, err)
	}
	for field, value := range map[string]string{"filter_rule_2_action": "continue", "filter_rule_0_log": "note", "filter_default_action": "continue"} {
		refused := cloneAdaptivePolicyEditForm(form)
		refused.Set(field, value)
		if res := policyEditPreview(t, env, filterEditPath, refused); res.Err == "" || res.Preview != "" {
			t.Errorf("%s=%s was accepted: %+v", field, value, res)
		}
	}
	form.Set("filter_rule_0_act_0_text", "(64500, 2)")
	form.Set("filter_rule_1_action", "reject")
	form.Set("filter_rule_2_action", "continue")
	form.Set("filter_rule_2_act_0_kind", "med")
	form.Set("filter_rule_2_act_0_number", "20")
	assertSeeOther(t, postAdaptiveForm(t, env, filterEditPath, form), "stage continuing rules")
	want := strings.NewReplacer("(64500,  1)", "(64500,  2)",
		"if net.len < 8 then {\n    bgp_local_pref = 50;\n    bgp_med = 10;\n", "if (net.len < 8) then {\n    bgp_local_pref = 50;\n    bgp_med = 10;\n    reject;\n",
		"net.len = 9 then reject;", "net.len = 9 then bgp_med = 20;").Replace(conf)
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bird.conf", want)
}

func TestFilterElseBranchNeedsADecidingThen(t *testing.T) {
	codec := chainRulesCodec{namedFilter: true}
	const body = "  if net.len > 24 then reject;\n  else accept;"
	layout, ok := readFilterChain(body, codec)
	if !ok {
		t.Fatal("could not read the filter")
	}
	rule := layout.spec.Rules[0]
	rule.Decision, rule.Actions = chainContinue, []chainAction{{Kind: chainActionMED, Number: 10}}
	if _, err := layout.patch(body, []chainRulePlan{codec.renderRule(1, rule)}, layout.fallback.plan); err == nil {
		t.Fatal("a continuing then branch would skip the default in the else branch")
	}
	for _, body := range []string{
		"  if net.len > 24 then bgp_med = 10;\n  else reject;\n  accept;",
		"  if net.len > 24 then { include \"rest.conf\"; }\n  accept;",
		"  if net.len > 24 then bgp_med = 10;",
	} {
		if _, ok := readFilterChain(body, codec); ok {
			t.Errorf("numbered rules cannot represent %q", body)
		}
	}
}

func TestFilterEditsAroundAnElseWriteAFlatChain(t *testing.T) {
	codec := chainRulesCodec{namedFilter: true}
	const flat = "  if net.len > 24 then reject;\n  if net.len < 8 then reject;\n  bgp_med = 10;\n  bgp_local_pref = 200;\n  accept;"
	for name, body := range map[string]string{
		"open":      "  if net.len > 24 then reject;\n  if net.len < 8 then reject;\n  else\n    bgp_med = 10;\n    bgp_local_pref = 200;\n    accept;",
		"same line": "  if net.len > 24 then reject;\n  if net.len < 8 then reject; else\n    bgp_med = 10;\n    bgp_local_pref = 200;\n    accept;",
		"braced":    "  if net.len > 24 then reject;\n  if net.len < 8 then reject;\n  else {\n    bgp_med = 10;\n    bgp_local_pref = 200;\n    accept;\n  }",
	} {
		t.Run(name, func(t *testing.T) {
			layout, ok := readFilterChain(body, codec)
			if !ok {
				t.Fatal("could not read the filter")
			}
			got, _, ok := layout.withoutElse(body, codec)
			if got = strings.TrimRight(got, " \n"); !ok || got != flat {
				t.Fatalf("flat chain = %q", got)
			}
		})
	}
	const noted = "  if net.len > 24 then reject;\n  else # keep the rest\n    accept;"
	layout, ok := readFilterChain(noted, codec)
	if !ok {
		t.Fatal("could not read the commented filter")
	}
	if got, _, ok := layout.withoutElse(noted, codec); !ok || !strings.Contains(got, "# keep the rest\n") {
		t.Fatalf("the comment behind else was lost: %q", got)
	}
}

func TestAdaptiveFilterEditChangesRulesAroundAnElse(t *testing.T) {
	env := policyEnv(t)
	if bin := os.Getenv("BIRDY_TEST_BIRD_BINARY"); bin != "" {
		env.srv.birdBinary = bin
	}
	const conf = `router id 192.0.2.1;
function from_edge(int asn) -> bool { return bgp_path.first = asn; }
filter edge_in {
  if net.len > 24 then reject;
  if net.len < 8 then reject;
  else
    bgp_med = 10;
    accept;
}
protocol device {}
cli "/run/birdy/bird.ctl";
`
	writeAdaptiveFile(t, env.confPath, conf)
	adoptValidAdaptiveConfig(t, env)
	rule := func(at, kind, op, text string) url.Values {
		p := "filter_rule_" + at
		return url.Values{p + "_action": {"reject"}, p + "_cond_0_kind": {kind}, p + "_cond_0_op": {op}, p + "_cond_0_text": {text}}
	}
	long, short := rule("0", "prefix-length", ">", "24"), rule("1", "prefix-length", "<", "8")
	accept := url.Values{"filter_default_action": {"accept"}, "filter_default_act_0_kind": {"med"}, "filter_default_act_0_number": {"10"}}
	reject := url.Values{"filter_default_action": {"reject"}}
	for name, tc := range map[string]struct {
		parts []url.Values
		want  string
	}{
		"add a call":     {[]url.Values{long, short, rule("2", "expression", "", "from_edge(64501)"), accept}, "from_edge(64501)"},
		"remove a rule":  {[]url.Values{long, accept}, "bgp_med = 10;"},
		"swap rules":     {[]url.Values{rule("0", "prefix-length", "<", "8"), rule("1", "prefix-length", ">", "24"), accept}, "bgp_med = 10;"},
		"change default": {[]url.Values{long, short, reject}, "reject;\n}"},
	} {
		t.Run(name, func(t *testing.T) {
			form := url.Values{"policyBuilder": {"1"}, "editMode": {"chain"}, "draftView": {shownDraftView(t, env, filterEditPath)}}
			for _, part := range tc.parts {
				for key, value := range part {
					form[key] = value
				}
			}
			res := policyEditPreview(t, env, filterEditPath, form)
			if res.Err != "" || !strings.Contains(res.Preview, tc.want) || strings.Contains(res.Preview, "else") {
				t.Fatalf("preview = %+v", res)
			}
		})
	}
}

func TestAdaptiveFilterEditKeepsFunctionCallsInNumberedRules(t *testing.T) {
	env := policyEnv(t)
	if bin := os.Getenv("BIRDY_TEST_BIRD_BINARY"); bin != "" {
		env.srv.birdBinary = bin
	}
	const conf = `router id 192.0.2.1;
define MARK = (64500, 1, 1);
function unwanted() -> bool { return net.len > 24; }
function tag(lc mark; int pref) { bgp_large_community.add(mark); bgp_local_pref = pref; }
function keep() { bgp_med = 10; }
filter edge_in {
  if unwanted() then reject;
  bgp_large_community.delete([(64500, *, *)]);
  tag(MARK,  100); # origin
  keep();
  accept;
}
protocol device {}
cli "/run/birdy/bird.ctl";
`
	writeAdaptiveFile(t, env.confPath, conf)
	adoptValidAdaptiveConfig(t, env)
	page := env.do(t, "GET", filterEditPath, nil).Body.String()
	for _, want := range []string{`name="editMode" value="chain"`, `<option value="call" selected>Call function</option>`, `value="tag(MARK, 100)"`, `value="keep()"`} {
		if !strings.Contains(page, want) {
			t.Errorf("builder lacks %q", want)
		}
	}
	form := url.Values{
		"policyBuilder": {"1"}, "editMode": {"chain"}, "draftView": {shownDraftView(t, env, filterEditPath)},
		"filter_rule_0_action": {"reject"}, "filter_rule_0_cond_0_kind": {"function"}, "filter_rule_0_cond_0_text": {"unwanted"},
		"filter_default_action":     {"accept"},
		"filter_default_act_0_kind": {"delete-large-community"}, "filter_default_act_0_text": {"[(64500, *, *)]"},
		"filter_default_act_1_kind": {"call"}, "filter_default_act_1_text": {"tag(MARK, 100)"},
		"filter_default_act_2_kind": {"call"}, "filter_default_act_2_text": {"keep()"},
	}
	assertSeeOther(t, postAdaptiveForm(t, env, filterEditPath, cloneAdaptivePolicyEditForm(form)), "unchanged filter")
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("unchanged filter left a draft (found=%v, err=%v)", ok, err)
	}
	for _, text := range []string{"", "tag", "keep();", "keep(); reject", "bgp_path.prepend(64500)", "keep() || keep()", "keep() # note"} {
		form.Set("filter_default_act_1_text", text)
		if res := policyEditPreview(t, env, filterEditPath, form); res.Preview != "" || res.Fields["filter_default_act_1_text"] == "" {
			t.Errorf("call %q was not refused at its field: %+v", text, res)
		}
	}
	form.Set("filter_default_act_1_text", "tag(MARK, 200)")
	assertSeeOther(t, postAdaptiveForm(t, env, filterEditPath, form), "stage changed call")
	want := strings.Replace(conf, "tag(MARK,  100)", "tag(MARK,  200)", 1)
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bird.conf", want)
}

func TestAdaptiveFilterEditStatementsBeforeARule(t *testing.T) {
	env := policyEnv(t)
	if bin := os.Getenv("BIRDY_TEST_BIRD_BINARY"); bin != "" {
		env.srv.birdBinary = bin
	}
	const conf = `router id 192.0.2.1;
define FAR = [ 64500, 64501 ];
function classify(int asn) { bgp_large_community.add((64496, 1, asn)); }
filter edge_in {
  classify(64511);
  # the shorter path decides about the rest
  if bgp_path ~ FAR then bgp_local_pref = bgp_local_pref  + 10;
  accept;
}
protocol device {}
cli "/run/birdy/bird.ctl";
`
	writeAdaptiveFile(t, env.confPath, conf)
	adoptValidAdaptiveConfig(t, env)
	page := env.do(t, "GET", filterEditPath, nil).Body.String()
	for _, want := range []string{`name="editMode" value="chain"`, `data-rule-always>Always`, `value="classify(64511)"`, `value="bgp_local_pref &#43; 10"`} {
		if !strings.Contains(page, want) {
			t.Errorf("builder lacks %q", want)
		}
	}
	form := url.Values{
		"policyBuilder": {"1"}, "editMode": {"chain"}, "draftView": {shownDraftView(t, env, filterEditPath)},
		"filter_rule_0_action": {"continue"}, "filter_rule_0_act_0_kind": {"call"}, "filter_rule_0_act_0_text": {"classify(64511)"},
		"filter_rule_1_action": {"continue"}, "filter_rule_1_cond_0_kind": {"path-set"}, "filter_rule_1_cond_0_text": {"FAR"},
		"filter_rule_1_act_0_kind": {"local-pref"}, "filter_rule_1_act_0_number": {"bgp_local_pref + 10"},
		"filter_default_action": {"accept"},
	}
	assertSeeOther(t, postAdaptiveForm(t, env, filterEditPath, cloneAdaptivePolicyEditForm(form)), "unchanged filter")
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("unchanged filter left a draft (found=%v, err=%v)", ok, err)
	}
	for field, value := range map[string]string{"filter_rule_0_action": "accept", "filter_rule_1_act_0_number": "bgp_med + 10"} {
		refused := cloneAdaptivePolicyEditForm(form)
		refused.Set(field, value)
		if res := policyEditPreview(t, env, filterEditPath, refused); res.Err == "" || res.Preview != "" {
			t.Errorf("%s=%s was accepted: %+v", field, value, res)
		}
	}

	conditional := cloneAdaptivePolicyEditForm(form)
	conditional.Set("filter_rule_0_cond_0_kind", "prefix-length")
	conditional.Set("filter_rule_0_cond_0_op", "<")
	conditional.Set("filter_rule_0_cond_0_text", "20")
	if res := policyEditPreview(t, env, filterEditPath, conditional); res.Err != "" || !strings.Contains(res.Preview, "  if (net.len < 20) then {\n    classify(64511);\n  }\n  # the shorter") {
		t.Errorf("a new condition should wrap the statement: %+v", res)
	}
	always := cloneAdaptivePolicyEditForm(form)
	for _, name := range []string{"kind", "text"} {
		always.Del("filter_rule_1_cond_0_" + name)
	}
	if res := policyEditPreview(t, env, filterEditPath, always); res.Err != "" || !strings.Contains(res.Preview, "rest\n  bgp_local_pref = bgp_local_pref + 10;\n  accept;") {
		t.Errorf("a removed condition should leave the bare statement: %+v", res)
	}

	form.Set("filter_rule_0_act_0_text", "classify(64510)")
	form.Set("filter_rule_1_act_0_number", "bgp_local_pref-20")
	assertSeeOther(t, postAdaptiveForm(t, env, filterEditPath, form), "stage both rules")
	want := strings.NewReplacer("classify(64511)", "classify(64510)", "bgp_local_pref  + 10", "bgp_local_pref  - 20").Replace(conf)
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bird.conf", want)
}

func TestFilterStatementsBehindAnElseStayCode(t *testing.T) {
	codec := chainRulesCodec{namedFilter: true}
	body := "if net.len > 24 then reject; else bgp_med = 1; if net.len < 8 then reject; accept;"
	if _, ok := readFilterChain(body, codec); ok {
		t.Error("a statement bound to an else became an independent rule")
	}
}
