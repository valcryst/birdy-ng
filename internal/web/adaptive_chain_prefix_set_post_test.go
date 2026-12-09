package web

import (
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

const prefixSetPeerEdit = "/peers/AS702_SR3_V4/edit"

const latePrefixSet = "define LATE_V4 = [ 203.0.113.0/24 ];\n"

func TestAdaptivePeerPrefixSetConditions(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), chainRulesSetFixture+adaptivePeerConfPlainFilters+latePrefixSet)
	adoptValidAdaptiveConfig(t, env)
	page := env.do(t, "GET", prefixSetPeerEdit, nil).Body.String()
	if !strings.Contains(page, `value="BOGONS_V4"`) || strings.Contains(page, `value="LATE_V4"`) {
		t.Fatal("the picker should offer the set above the peer, not the one below")
	}
	for _, name := range []string{"LATE_V4", "MISSING_V4", "BOGONS_V6", "EDGE_ASN"} {
		t.Run(name, func(t *testing.T) {
			want := "Rule 1, condition 1: choose a prefix set of the ipv4 family."
			if name == "LATE_V4" {
				want = "Rule 1, condition 1: LATE_V4 is not declared before this block."
			}
			assertPrefixSetPostRefused(t, env, prefixSetPeerEdit, prefixSetPeerForm(name), want)
		})
	}
	assertNoPeerDraft(t, env, "refused typed conditions")
	assertPendingPrefixSetAccepted(t, env)
}

func assertPendingPrefixSetAccepted(t *testing.T, env *testEnv) {
	t.Helper()
	assertSeeOther(t, postAdaptiveForm(t, env, "/library/prefix-sets/new", builderForm(
		"name", "PENDING_V4", "entries", "192.0.2.0/24")), "stage set creation")
	if page := env.do(t, "GET", prefixSetPeerEdit, nil).Body.String(); !strings.Contains(page, `value="PENDING_V4"`) {
		t.Fatal("the picker should offer the set from the pending draft")
	}
	form := prefixSetPeerForm("PENDING_V4")
	form.Set("name", "PENDING_V4")
	form.Set("localAS", "64497")
	form.Set("remoteAS", "64496")
	form.Set("ipv4_export", "none")
	assertPrefixSetPostRefused(t, env, "/peers/new", form, "A prefix set already uses this name.")
	assertDraftRevision(t, storedDraft(t, env), 1)
	form = prefixSetPeerForm("PENDING_V4")
	form.Set("ipv4_import_rule_0_cond_0_op", "ignored")
	assertSeeOther(t, postAdaptiveForm(t, env, prefixSetPeerEdit, form), "stage a reference to the pending set")
	draft := storedDraft(t, env)
	assertAdaptiveCandidateFile(t, env, draft.Changes, "bgp.d/verizon.conf", "if (net ~ PENDING_V4) then reject;")
	assertAdaptiveCandidateFile(t, env, draft.Changes, "bird.conf", "define PENDING_V4 = [ 192.0.2.0/24 ];")
}

func TestAdaptivePeerCreatePrefixSetFollowsTemplateFile(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfPlainFilters)
	writeAdaptiveFile(t, env.confPath, readAdaptiveFile(t, env.confPath)+"\n"+latePrefixSet)
	adoptValidAdaptiveConfig(t, env)
	const path = "/peers/new"
	page := env.do(t, "GET", path+"?template=verizon", nil).Body.String()
	if !strings.Contains(page, `value="LATE_V4" data-visible-in=",0," hidden disabled`) {
		t.Fatal("the set should be available at the entry end but not at the template file end")
	}
	form := prefixSetPeerForm("LATE_V4")
	form.Set("name", "NEW_PEER")
	form.Set("template", "verizon")
	form.Set("remoteAS", "64496")
	form.Set("localAS", "64497")
	assertPrefixSetPostRefused(t, env, path, form, "LATE_V4 is not declared before this block.")
	assertNoPeerDraft(t, env, "new peer with a reference beyond its template file")
	form.Del("template")
	form.Set("ipv4_export", "none")
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "stage a new peer in the entry file")
	assertAdaptiveCandidateFile(t, env, storedDraft(t, env).Changes, "bird.conf", "if (net ~ LATE_V4) then reject;")
}

func TestBGPTemplateBuilderPrefixSetFollowsDestination(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), chainRulesSetFixture+adaptivePeerConfPlainFilters+latePrefixSet)
	adoptValidAdaptiveConfig(t, env)
	const path = "/peers/templates/new"
	page := env.do(t, "GET", path, nil).Body.String()
	if !strings.Contains(page, `value="LATE_V4" data-visible-in=",0," hidden disabled`) ||
		!strings.Contains(page, `value="BOGONS_V4" data-visible-in=",0,1,"`) {
		t.Fatal("only the set above the template position should be offered in the peer file")
	}
	form := prefixSetPeerForm("LATE_V4")
	form.Set("name", "new_template")
	form.Set("file", peerFile(env))
	form.Set("ipv4_import_mode", "chain")
	assertPrefixSetPostRefused(t, env, path, form, "LATE_V4 is not declared before this block.")
	assertNoPeerDraft(t, env, "template with a reference below its insertion point")
	form.Set("ipv4_import_rule_0_cond_0_text", "BOGONS_V4")
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "stage the template with the visible prefix set")
	assertAdaptiveCandidateFile(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf", "if (net ~ BOGONS_V4) then reject;")
}

func TestAdaptivePeerPrefixSetUsesTheCandidateIncludeOrder(t *testing.T) {
	env := localPeerEnv(t)
	dir := filepath.Dir(env.confPath)
	writeAdaptiveFile(t, filepath.Join(dir, "neighbor.conf"), "neighbor 192.0.2.2 as 64496;\n")
	writeAdaptiveFile(t, filepath.Join(dir, "sets.conf"), chainRulesSetFixture)
	writeAdaptiveFile(t, env.confPath, `router id 192.0.2.1;
protocol bgp gone {
  local as 64497;
  include "neighbor.conf";
}
include "sets.conf";
include "bgp.d/*.conf";
cli "/run/birdy/bird.ctl";
`)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfPlainFilters)
	adoptValidAdaptiveConfig(t, env)
	view := removalConfirmView(t, env, "gone")
	assertSeeOther(t, env.do(t, "POST", "/peers/gone/delete", url.Values{"draftView": {view}}), "remove the peer with the nested include")
	page := env.do(t, "GET", prefixSetPeerEdit, nil).Body.String()
	if !strings.Contains(page, `value="BOGONS_V4"`) {
		t.Fatal("the candidate still reads sets.conf before the peer")
	}
	assertSeeOther(t, postAdaptiveForm(t, env, prefixSetPeerEdit, prefixSetPeerForm("BOGONS_V4")), "stage a reference from the remaining include")
	assertAdaptiveCandidateFile(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf", "if (net ~ BOGONS_V4) then reject;")
}

func TestAdaptivePeerPrefixSetNotOfferedForAmbiguousOrMixedDefines(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), chainRulesMixedFamilyFixture+"define BOGONS_V4 = 64496;\n"+adaptivePeerConfPlainFilters)
	adoptAdaptiveConfig(t, env)
	page := env.do(t, "GET", prefixSetPeerEdit, nil).Body.String()
	for _, name := range []string{"MIXED_V46", "BOGONS_V4"} {
		if strings.Contains(page, `value="`+name+`"`) {
			t.Errorf("the picker offers %s", name)
		}
		assertPrefixSetPostRefused(t, env, prefixSetPeerEdit, prefixSetPeerForm(name), "choose a prefix set of the ipv4 family.")
	}
	assertNoPeerDraft(t, env, "mixed and duplicate sets")
}

func prefixSetPeerForm(set string) url.Values {
	return builderForm(
		"neighbor", "10.77.3.3", "ipv4_import", "chain",
		"ipv4_import_rule_0_action", "reject", "ipv4_import_default_action", "accept",
		"ipv4_import_rule_0_cond_0_kind", "prefix-set", "ipv4_import_rule_0_cond_0_text", set,
	)
}

func assertPrefixSetPostRefused(t *testing.T, env *testEnv, path string, form url.Values, want string) {
	t.Helper()
	rec := postAdaptiveForm(t, env, path, form)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
		t.Fatalf("POST %s = status %d, want the form with %q", path, rec.Code, want)
	}
}
