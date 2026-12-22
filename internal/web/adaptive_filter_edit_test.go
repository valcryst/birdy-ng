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

func TestAdaptiveFilterEditProjectsCaseAndCalls(t *testing.T) {
	env := policyEnv(t)
	if bin := os.Getenv("BIRDY_TEST_BIRD_BINARY"); bin != "" {
		env.srv.birdBinary = bin
	}
	const conf = `router id 10.99.0.1;
function tag() { bgp_community.add((64500, 1)); }
filter edge_in {
  case /* preserve selector note */ source {
    RTS_STATIC: {
      tag(); # keep this call
      if defined(bgp_med) then bgp_med = bgp_med;
      accept;
    }
    else: reject;
  }
}
protocol device {}
cli "/run/birdy/bird.ctl";
`
	writeAdaptiveFile(t, env.confPath, conf)
	adoptValidAdaptiveConfig(t, env)
	page := env.do(t, "GET", filterEditPath, nil).Body.String()
	for _, want := range []string{`data-filter-rules`, `name="editMode" value="rules"`, "Filter rules", "case /* preserve selector note */ source", "tag();"} {
		if !strings.Contains(page, want) {
			t.Errorf("filter builder lacks %q", want)
		}
	}
	if !strings.Contains(page, `&#34;CasePrefix&#34;:&#34;case /* preserve selector note */ &#34;`) {
		t.Fatal("the builder did not keep trivia before the selector separately")
	}
	if code := env.do(t, "GET", filterEditPath+"?mode=code", nil).Body.String(); !strings.Contains(code, `name="block"`) || strings.Contains(code, `data-filter-rules`) {
		t.Fatal("BIRD code did not open the separate raw editor")
	}
	block := conf[strings.Index(conf, "filter edge_in {"):strings.Index(conf, "\nprotocol device")]
	body := strings.Trim(block[strings.IndexByte(block, '{')+1:len(block)-1], "\n")
	form := functionEditFormFromPage(t, env, filterEditPath, body)
	assertSeeOther(t, postAdaptiveForm(t, env, filterEditPath, cloneAdaptivePolicyEditForm(form)), "unchanged diagram")
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("unchanged filter left a draft (found=%v, err=%v)", ok, err)
	}
	form.Set("functionBody", strings.Replace(body, "bgp_med = bgp_med", "bgp_med = 200", 1))
	want := strings.Replace(block, "bgp_med = bgp_med", "bgp_med = 200", 1)
	if res := policyEditPreview(t, env, filterEditPath, form); res.Err != "" || res.Preview != want {
		t.Fatalf("preview = %+v, want only a MED change", res)
	}
	stale := cloneAdaptivePolicyEditForm(form)
	stale.Set("functionDigest", "stale")
	if res := policyEditPreview(t, env, filterEditPath, stale); !strings.Contains(res.Err, "The filter body changed") {
		t.Fatalf("stale preview = %+v", res)
	}
	assertSeeOther(t, postAdaptiveForm(t, env, filterEditPath, form), "stage diagram edit")
	changes := storedDraft(t, env).Changes
	if len(changes.Policies) != 1 || len(changes.Functions) != 0 || changes.Policies[0].Kind != configmap.ChangeUpdate {
		t.Fatalf("unexpected draft: %+v", changes)
	}
	assertAdaptiveCandidateExact(t, env, changes, "bird.conf", strings.Replace(conf, block, want, 1))
	if got := readAdaptiveFile(t, env.confPath); got != conf {
		t.Fatal("staging changed the config file")
	}
	if reopened := env.do(t, "GET", filterEditPath, nil).Body.String(); !strings.Contains(reopened, "bgp_med = 200") || !strings.Contains(reopened, "data-filter-rules") {
		t.Fatal("pending diagram edit did not reopen")
	}
}
