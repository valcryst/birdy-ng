package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const adaptivePeerConfRules = `define EDGE_TAG = (64496, 7, 42);

function ok_v4() -> bool { return true; }

template bgp verizon {
  local as 65547;
  ipv4 {
    import all;
    export none;
  };
}

protocol bgp AS702_SR3_V4 from verizon {
  source address 10.77.3.1;
  neighbor 10.77.3.3 as 702;
  ipv4 {
    import filter {
      if (ok_v4()) then reject;
      if !(bgp_path.len > 32) then reject;
      bgp_large_community.add(EDGE_TAG);
      accept;
    };
    export none;
  };
}
`

// The rows a channel direction offers and the statements they write are one reading:
// what the rules render is what a save stages, and an untouched page stages nothing.
func TestAdaptivePeerChannelRulesStageExactBody(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfRules)
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
	for _, want := range []string{
		`<option value="chain" selected>Numbered chain</option>`,
		`data-rules-prefix="ipv4_import"`,
		`<option value="reject" selected>Reject</option>`,
		`<option value="function" selected>Function</option>`,
		`<option value="ok_v4" selected>ok_v4()</option>`,
		`name="ipv4_import_rule_1_cond_0_not" value="1" checked`,
		`name="ipv4_import_rule_1_cond_0_text"`,
		`<option value="path-length" selected>AS path length</option>`,
		`<option value="&gt;" selected>&gt;</option>`,
		`value="32"`,
		`name="ipv4_import_default_act_0_text"`,
		`value="EDGE_TAG"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the form should contain %q", want)
		}
	}

	form := url.Values{
		"neighbor":                         {"10.77.3.3"},
		"ipv4_import":                      {"chain"},
		"ipv4_import_rule_0_action":        {"reject"},
		"ipv4_import_rule_0_match":         {"all"},
		"ipv4_import_rule_0_cond_0_kind":   {"function"},
		"ipv4_import_rule_0_cond_0_text":   {"ok_v4"},
		"ipv4_import_rule_1_action":        {"reject"},
		"ipv4_import_rule_1_match":         {"all"},
		"ipv4_import_rule_1_cond_0_kind":   {"path-length"},
		"ipv4_import_rule_1_cond_0_not":    {"1"},
		"ipv4_import_rule_1_cond_0_op":     {">"},
		"ipv4_import_rule_1_cond_0_text":   {"32"},
		"ipv4_import_default_action":       {"accept"},
		"ipv4_import_default_act_0_kind":   {"add-community"},
		"ipv4_import_default_act_0_text":   {"EDGE_TAG"},
		"ipv4_import_default_act_0_number": {""},
	}
	unchanged := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", form)
	if !strings.Contains(flashOf(unchanged), "changed nothing") {
		t.Errorf("flash = %q, want the untouched rules to stage nothing", flashOf(unchanged))
	}

	form.Set("ipv4_import_rule_1_cond_0_text", "64")
	rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", form)
	assertSeeOther(t, rec, "rule edit")

	channels := onlyPeerChange(t, storedDraft(t, env)).Channels
	if len(channels) != 1 || channels[0].ImportChain == nil {
		t.Fatalf("channels = %+v, want one channel stating an import chain", channels)
	}
	want := "if (ok_v4()) then reject;\nif !(bgp_path.len > 64) then reject;\n" +
		"bgp_large_community.add(EDGE_TAG);\naccept;"
	if channels[0].ImportChain.Body != want {
		t.Errorf("chain body =\n%s\nwant\n%s", channels[0].ImportChain.Body, want)
	}
	if got := strings.Join(channels[0].ImportChain.Functions, ","); got != "ok_v4" {
		t.Errorf("chain functions = %q, want ok_v4", got)
	}
	assertAdaptiveCandidateFile(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf",
		"      if (ok_v4()) then reject;\n      if !(bgp_path.len > 64) then reject;")
}

func TestAdaptivePeerDefaultRemovesTheInlineChain(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfRules)
	adoptValidAdaptiveConfig(t, env)
	form := builderForm("neighbor", "10.77.3.3", "ipv4_import", "")
	assertSeeOther(t, postAdaptiveForm(t, env, prefixSetPeerEdit, form), "remove the local inline chain")
	change := onlyPeerChange(t, storedDraft(t, env))
	if len(change.Channels) != 1 || !change.Channels[0].RemoveImport || change.Channels[0].ImportChain != nil {
		t.Fatalf("channels = %+v, want the local import chain removed", change.Channels)
	}
}

func TestAdaptivePeerPreviewPreservesActionOrder(t *testing.T) {
	env := localPeerEnv(t)
	const path = "/peers/AS702_SR3_V4/edit"
	form := builderForm(
		"draftView", shownDraftView(t, env, path), "neighbor", "10.77.3.3",
		"ipv4_import", "chain", "ipv4_import_default_action", "accept",
		"ipv4_import_default_act_0_kind", "add-community", "ipv4_import_default_act_0_text", "64500:100",
		"ipv4_import_default_act_1_kind", "clear-community",
	)
	pr := decodePreview[previewResp](t, env.do(t, "POST", path+"/preview", form).Body.String())
	if pr.Err != "" || !strings.Contains(pr.Preview, "bgp_community.add((64500, 100));\n      bgp_community.empty;") {
		t.Fatalf("preview = %+v, want the add before the clear", pr)
	}
}

func TestChainRuleActionRefusals(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), chainRulesPeerConfig)
	adoptValidAdaptiveConfig(t, env)
	for _, tc := range []struct {
		direction, kind, number, decision, at, want string
		duplicate                                   bool
	}{
		{"export", "local-pref", "1000", "accept", "rule_0", "Rule 1, action 1: local preference applies to what we accept.", false},
		{"export", "preference", "100", "accept", "rule_0", "Rule 1, action 1: route preference applies to what we accept.", false},
		{"import", "med", "1", "accept", "rule_0", "Rule 1, action 1: MED applies to what we announce.", false},
		{"import", "prepend", "1", "accept", "rule_0", "Rule 1, action 1: prepending applies to what we announce.", false},
		{"import", "local-pref", "4294967296", "accept", "rule_0", "Rule 1, action 1: enter a number from 0 to 4294967295.", false},
		{"import", "preference", "-1", "accept", "rule_0", "Rule 1, action 1: enter a number from 0 to 4294967295.", false},
		{"export", "med", "", "accept", "rule_0", "Rule 1, action 1: enter a number from 0 to 4294967295.", false},
		{"import", "local-pref", "0", "accept", "rule_0", "Rule 1, action 2: this action stands at most once in a rule.", true},
		{"import", "local-pref", "1000", "reject", "rule_0", "Rule 1: a reject rule takes no actions.", false},
		{"export", "med", "1", "reject", "default", "Default: a reject default takes no actions.", false},
	} {
		prefix := "ipv4_" + tc.direction
		owner := prefix + "_" + tc.at
		form := chainForm("neighbor", "10.77.3.3", prefix, "chain",
			prefix+"_rule_0_cond_0_kind", "function", prefix+"_rule_0_cond_0_text", "ok_v4",
			prefix+"_rule_0_action", "accept", prefix+"_default_action", "accept",
			owner+"_act_0_kind", tc.kind, owner+"_act_0_number", tc.number)
		form.Set(owner+"_action", tc.decision)
		if tc.duplicate {
			form.Set(owner+"_act_1_kind", tc.kind)
			form.Set(owner+"_act_1_number", "5")
		}
		rec := postAdaptiveForm(t, env, prefixSetPeerEdit, form)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("POST %s %s (%q, %s) = status %d, want the form with %q", tc.direction, tc.kind, tc.number, tc.decision, rec.Code, tc.want)
		}
		assertNoPeerDraft(t, env, tc.want)
	}
}

const chainCommunitySourceGolden = `if ((65000, 300) ~ bgp_community) then reject;
if (EDGE_TAG ~ bgp_large_community) && (source ~ [ RTS_OSPF, RTS_BGP ]) then reject;
accept;`

func TestAdaptivePeerCommunityAndSourceConditions(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), chainCommunityFixture+adaptivePeerConfPlainFilters)
	adoptValidAdaptiveConfig(t, env)
	assertChainMatchFields(t, env)

	form := builderForm(
		"neighbor", "10.77.3.3", "ipv4_import", "chain",
		"ipv4_import_rule_0_action", "reject", "ipv4_import_default_action", "accept",
		"ipv4_import_rule_0_cond_0_kind", "community", "ipv4_import_rule_0_cond_0_text", "MISSING_TAG",
		"ipv4_import_rule_1_action", "reject", "ipv4_import_rule_1_match", "all",
		"ipv4_import_rule_1_cond_0_kind", "community", "ipv4_import_rule_1_cond_0_text", "EDGE_TAG",
		"ipv4_import_rule_1_cond_1_kind", "source",
	)
	const sources = "ipv4_import_rule_1_cond_1_text"
	const community = "ipv4_import_rule_0_cond_0_text"
	form[sources] = []string{"RTS_BGP", "RTS_OSPF"}
	assertPrefixSetPostRefused(t, env, prefixSetPeerEdit, form, "The config has no community named MISSING_TAG.")
	form.Set(community, "(65000, 300, 1, 2)")
	assertPrefixSetPostRefused(t, env, prefixSetPeerEdit, form, "A community is a tuple like")
	form.Set(community, "65000:300")
	form.Add(sources, "RTS_PERF")
	assertPrefixSetPostRefused(t, env, prefixSetPeerEdit, form, "Unknown route source RTS_PERF.")
	assertNoPeerDraft(t, env, "refused community and route source conditions")

	form[sources] = []string{"RTS_BGP", "RTS_OSPF"}
	assertSeeOther(t, postAdaptiveForm(t, env, prefixSetPeerEdit, form), "stage the typed matches")
	channels := onlyPeerChange(t, storedDraft(t, env)).Channels
	if len(channels) != 1 || channels[0].ImportChain == nil {
		t.Fatalf("channels = %+v, want one import chain", channels)
	}
	body := channels[0].ImportChain.Body
	if body != chainCommunitySourceGolden {
		t.Fatalf("chain body =\n%s\nwant\n%s", body, chainCommunitySourceGolden)
	}
	assertChainCommunitySourceBIRD(t, body, strings.Replace(body, "ipv4 import", "ipv4 export", 1))
	assertStagedChainMatchFields(t, env)
}

func assertStagedChainMatchFields(t *testing.T, env *testEnv) {
	t.Helper()
	page := env.do(t, "GET", prefixSetPeerEdit, nil).Body.String()
	for _, want := range []string{
		`list="ipv4_import-community-names" value="EDGE_TAG">`,
		`name="ipv4_import_rule_1_cond_1_text" value="RTS_OSPF" checked>`,
		`name="ipv4_import_rule_1_cond_1_text" value="RTS_BGP" checked>`,
		`name="ipv4_import_rule_1_cond_1_text" value="RTS_STATIC">`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the staged rules page should contain %q", want)
		}
	}
}

func assertChainMatchFields(t *testing.T, env *testEnv) {
	t.Helper()
	for _, path := range []string{prefixSetPeerEdit, "/peers/new", "/peers/templates/new"} {
		page := env.do(t, "GET", path, nil).Body.String()
		for _, want := range []string{
			`<datalist id="ipv4_import-community-names" data-rule-communities>`,
			`<option value="EDGE_TAG"`,
			`placeholder="Name or 65000:666" autocomplete="off" list="ipv4_import-community-names"`,
			`<option value="community">Community match</option>`,
			`<option value="source">Route source</option>`,
			`type="checkbox" data-rule-field="text" name="ipv4_import_rule_0_cond_0_text" value="RTS_OSPF_EXT2" disabled`,
		} {
			if !strings.Contains(page, want) {
				t.Errorf("GET %s should contain %q", path, want)
			}
		}
	}
}

const adaptivePeerConfPlainFilters = `template bgp verizon {
  local as 65547;
  ipv4 {
    import all;
    export none;
  };
}

protocol bgp AS702_SR3_V4 from verizon {
  source address 10.77.3.1;
  neighbor 10.77.3.3 as 702;
  ipv4 {
    import all;
    export none;
  };
}
`

func TestAdaptivePeerChannelHandWrittenFilterOpensAsRows(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), strings.Replace(adaptivePeerConfRules,
		"      if (ok_v4()) then reject;\n      if !(bgp_path.len > 32) then reject;\n      bgp_large_community.add(EDGE_TAG);\n      accept;",
		"      if bgp_path.len > 10 then reject;\n      else { bgp_large_community.add(EDGE_TAG); accept; }", 1))
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
	for _, want := range []string{
		`<option value="chain" selected>Numbered chain</option>`,
		`data-rules-prefix="ipv4_import"`,
		`<option value="path-length" selected>AS path length</option>`,
		`<option value="&gt;" selected>&gt;</option>`,
		`value="10"`,
		`<option value="reject" selected>Reject</option>`,
		`<option value="accept" selected>Accept</option>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the handwritten filter rows should contain %q", want)
		}
	}
	form := builderForm(
		"neighbor", "10.77.3.3", "ipv4_import", "chain",
		"ipv4_import_rule_0_action", "reject", "ipv4_import_rule_0_match", "all",
		"ipv4_import_rule_0_cond_0_kind", "path-length", "ipv4_import_rule_0_cond_0_op", ">",
		"ipv4_import_rule_0_cond_0_text", "10", "ipv4_import_default_action", "accept",
		"ipv4_import_default_act_0_kind", "add-community", "ipv4_import_default_act_0_text", "EDGE_TAG",
	)
	unchanged := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", form)
	if !strings.Contains(flashOf(unchanged), "changed nothing") {
		t.Errorf("flash = %q, want the untouched handwritten rows to stage nothing", flashOf(unchanged))
	}
	if _, present, err := localDrafts(t, env).CurrentDraft(); err != nil || present {
		t.Fatalf("an unchanged handwritten filter left a draft: present=%v err=%v", present, err)
	}

	form.Set("ipv4_import_rule_0_cond_0_text", "64")
	assertSeeOther(t, postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", form), "change the handwritten filter")
	channels := onlyPeerChange(t, storedDraft(t, env)).Channels
	if len(channels) != 1 || channels[0].ImportChain == nil {
		t.Fatalf("channels = %+v, want one channel stating an import chain", channels)
	}
	want := "if (bgp_path.len > 64) then reject;\nbgp_large_community.add(EDGE_TAG);\naccept;"
	if channels[0].ImportChain.Body != want {
		t.Errorf("chain body =\n%s\nwant\n%s", channels[0].ImportChain.Body, want)
	}
	assertAdaptiveCandidateFile(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf",
		"    import filter {\n      if (bgp_path.len > 64) then reject;\n      bgp_large_community.add(EDGE_TAG);\n      accept;\n    };")
}

func TestAdaptivePeerWherePolicyOpensAsRules(t *testing.T) {
	env := localPeerEnv(t)
	const path = "/peers/AS702_SR3_V4/edit"
	const original = "import where net.len < 25;"
	template, peer, _ := strings.Cut(adaptivePeerConfPlainFilters, "protocol bgp ")
	writeAdaptiveFile(t, peerFile(env), template+"protocol bgp "+strings.Replace(peer, "import all;", original, 1))
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", path, nil).Body.String()
	if !strings.Contains(page, `<option value="chain" selected>Numbered chain</option>`) ||
		!strings.Contains(page, `name="ipv4_import_rule_0_cond_0_text"`) || !strings.Contains(page, `value="25"`) {
		t.Fatal("where condition did not open as numbered rules")
	}
	form := builderForm(
		"neighbor", "10.77.3.3", "ipv4_import", "chain",
		"ipv4_import_rule_0_action", "accept", "ipv4_import_default_action", "reject",
		"ipv4_import_rule_0_cond_0_kind", "prefix-length", "ipv4_import_rule_0_cond_0_op", "<",
		"ipv4_import_rule_0_cond_0_text", "25",
	)
	unchanged := postAdaptiveForm(t, env, path, form)
	if !strings.Contains(flashOf(unchanged), "changed nothing") {
		t.Fatalf("unchanged where policy: %s", flashOf(unchanged))
	}
	assertNoPeerDraft(t, env, "an unchanged where policy")

	form.Set("ipv4_import_rule_0_cond_0_text", "24")
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "change the where condition")
	assertAdaptiveCandidateFile(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf",
		"    import where net.len < 24;")
}

func TestAdaptivePeerSearchOffersFunctionsWithTheirParameters(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, env.confPath, `router id 192.0.2.1;
define LOCAL6 = [ 2001:db8::/32+ ];
function from_peer(int  asn) { return bgp_path.first = asn; }
function ranked(int asn; bool strict) -> bool { return strict || asn ~ bgp_path; }
function local6(int asn) -> bool { return net ~ LOCAL6 && asn ~ bgp_path; }
function twice(int n) -> int { return n * 2; }
function tag(int asn) { bgp_community.add((64496, asn)); }
protocol device {}
protocol bgp P1 {
  local as 64496;
  neighbor 192.0.2.2 as 64501;
  ipv4 {
    import where from_peer(64501);
    export none;
  };
}
cli "/run/birdy/bird.ctl";
`)
	adoptValidAdaptiveConfig(t, env)
	page := env.do(t, "GET", "/peers/P1/edit", nil).Body.String()
	_, calls, _ := strings.Cut(page, "<datalist data-rule-calls>")
	calls, _, _ = strings.Cut(calls, "</datalist>")
	for _, want := range []string{`value="from_peer" label="from_peer(int asn)"`, `value="ranked" label="ranked(int asn; bool strict)"`} {
		if !strings.Contains(calls, want) {
			t.Errorf("the search lacks %s in %s", want, calls)
		}
	}
	for _, unwanted := range []string{"local6", "twice", "tag"} {
		if strings.Contains(calls, unwanted) {
			t.Errorf("an ipv4 condition offers %s", unwanted)
		}
	}
	if !strings.Contains(page, `data-peer-as="64501"`) {
		t.Error("the rules do not carry the peer AS")
	}
}

func TestAdaptivePeerChannelRulesSurviveARefusedSave(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfPlainFilters)
	adoptValidAdaptiveConfig(t, env)

	rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
		"neighbor":                       {"10.77.3.3"},
		"ipv4_import":                    {"chain"},
		"ipv4_import_rule_0_action":      {"reject"},
		"ipv4_import_rule_0_match":       {"all"},
		"ipv4_import_rule_0_cond_0_kind": {"expression"},
		"ipv4_import_rule_0_cond_0_not":  {"1"},
		"ipv4_import_rule_0_cond_0_text": {"bgp_path.len > 64"},
		"ipv4_import_rule_0_cond_1_kind": {"expression"},
		"ipv4_import_rule_0_cond_1_text": {""},
		"ipv4_import_rule_0_act_0_kind":  {"add-community"},
		"ipv4_import_rule_0_act_0_text":  {"65000:300"},
		"ipv4_import_default_action":     {"reject"},
		"ipv4_import_default_act_0_kind": {"clear-community"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("refused save: code=%d body=%s", rec.Code, rec.Body.String())
	}
	page := rec.Body.String()
	for _, want := range []string{
		`<option value="chain" selected>Numbered chain</option>`,
		`<fieldset class="peer-chain" data-chain-panel="ipv4_import" data-peer-channel="ipv4" style=`,
		`name="ipv4_import_rule_0_cond_0_not" value="1" checked`,
		`value="bgp_path.len &gt; 64"`,
		`placeholder="community name, a:b or (65000, 666)" autocomplete="off" value="(65000, 300)"`,
		`name="ipv4_import_default_act_0_kind"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the refused form should show back %q", want)
		}
	}
	if got := strings.Count(page, `<div class="rule-row">`); got != 5 {
		t.Errorf("rule rows = %d, want the posted rule beside the panels' blanks", got)
	}
	refusals := "Rule 1: a reject rule takes no actions.\nRule 1, condition 2: enter a BIRD expression.\nDefault: a reject default takes no actions."
	if !strings.Contains(page, refusals) {
		t.Error("the panel should list every refusal of the posted rules, one per line and in rule order")
	}
	assertNoPeerDraft(t, env, "a refused chain")
}

func TestAdaptivePeerChannelRulesKeepReadOnlyDirectionOnPost(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), strings.Replace(adaptivePeerConfRules,
		"      if (ok_v4()) then reject;\n      if !(bgp_path.len > 32) then reject;\n      bgp_large_community.add(EDGE_TAG);\n      accept;",
		"      print \"kept\";\n      accept;", 1))
	adoptValidAdaptiveConfig(t, env)

	rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
		"neighbor":                       {"10.77.3"},
		"ipv4_import":                    {"chain"},
		"ipv4_import_rule_0_action":      {"accept"},
		"ipv4_import_rule_0_cond_0_kind": {"expression"},
		"ipv4_import_rule_0_cond_0_text": {"true"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("refused save: code=%d body=%s", rec.Code, rec.Body.String())
	}
	page := rec.Body.String()
	for _, want := range []string{
		"A neighbor must be a single IPv4 or IPv6 address.",
		`<select id="ipv4_import" name="ipv4_import" class="mono" disabled><option value="inline filter" selected>inline filter</option></select>`,
		`data-chain-panel="ipv4_import" data-peer-channel="ipv4" hidden disabled`,
		"cannot be represented as numbered rules",
		`data-chain-locked disabled`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the refused form should keep %q", want)
		}
	}
	if got := strings.Count(page, `<div class="rule-row">`); got != 4 {
		t.Errorf("rule rows = %d, want the panels' blanks only: a read-only direction takes no posted rows", got)
	}
	assertNoPeerDraft(t, env, "a chain posted beside a refused neighbor")
}

func TestAdaptivePeerChannelRulesStagePathMask(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfPlainFilters)
	adoptValidAdaptiveConfig(t, env)

	rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
		"neighbor":                       {"10.77.3.3"},
		"ipv4_import":                    {"chain"},
		"ipv4_import_rule_0_action":      {"reject"},
		"ipv4_import_rule_0_match":       {"all"},
		"ipv4_import_rule_0_cond_0_kind": {"path-pattern"},
		"ipv4_import_rule_0_cond_0_text": {"65000"},
		"ipv4_import_default_action":     {"accept"},
	})
	assertSeeOther(t, rec, "path mask rule edit")

	channels := onlyPeerChange(t, storedDraft(t, env)).Channels
	if len(channels) != 1 || channels[0].ImportChain == nil {
		t.Fatalf("channels = %+v, want one channel stating an import chain", channels)
	}
	want := "if (bgp_path ~ [= 65000 =]) then reject;\naccept;"
	if channels[0].ImportChain.Body != want {
		t.Errorf("chain body =\n%s\nwant\n%s", channels[0].ImportChain.Body, want)
	}
	assertAdaptiveCandidateFile(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf",
		"      if (bgp_path ~ [= 65000 =]) then reject;\n      accept;\n    };")

	page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
	if !strings.Contains(page, `<option value="path-pattern" selected>AS path mask</option>`) || !strings.Contains(page, `value="65000"`) {
		t.Error("the staged path mask should read back without its delimiters")
	}
}

func TestAdaptivePeerInlineFilterKeepsFunctionCalls(t *testing.T) {
	env := localPeerEnv(t)
	const path = "/peers/AS702_SR3_V4/edit"
	config := strings.NewReplacer(
		"function ok_v4() -> bool { return true; }", "function classify(int asn; int kind) { bgp_large_community.add((64496, asn, kind)); }\nfunction announce(int asn) { if net.len > 24 then reject; }",
		"      if (ok_v4()) then reject;\n      if !(bgp_path.len > 32) then reject;\n      bgp_large_community.add(EDGE_TAG);\n      accept;", "      classify(64511, 3); classify(64510, 4); accept;",
		"    };\n    export none;", "    };\n    export filter { announce(64511); accept; };",
	).Replace(adaptivePeerConfRules)
	writeAdaptiveFile(t, peerFile(env), config)
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", path, nil).Body.String()
	for _, want := range []string{`value="classify(64511, 3)"`, `value="classify(64510, 4)"`, `value="announce(64511)"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the rules should show %q", want)
		}
	}
	form := builderForm(
		"neighbor", "10.77.3.3", "ipv4_import", "chain", "ipv4_import_default_action", "accept",
		"ipv4_import_default_act_0_kind", "call", "ipv4_import_default_act_0_text", "classify(64511, 3)",
		"ipv4_import_default_act_1_kind", "call", "ipv4_import_default_act_1_text", "classify(64510, 4)",
		"ipv4_export", "chain", "ipv4_export_default_action", "accept",
		"ipv4_export_default_act_0_kind", "call", "ipv4_export_default_act_0_text", "announce(64511)",
	)
	if unchanged := postAdaptiveForm(t, env, path, form); !strings.Contains(flashOf(unchanged), "changed nothing") {
		t.Fatalf("flash = %q, want the untouched calls to stage nothing", flashOf(unchanged))
	}
	form.Set("ipv4_import_default_act_0_text", "classify(64511, 5)")
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "change a call")
	assertAdaptiveCandidateFile(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf",
		"    import filter {\n      classify(64511, 5);\n      classify(64510, 4);\n      accept;\n    };\n    export filter { announce(64511); accept; };")
	if page := env.do(t, "GET", path, nil).Body.String(); !strings.Contains(page, `value="classify(64511, 5)"`) {
		t.Error("the staged call should open as a rule again")
	}
}
