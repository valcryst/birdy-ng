package web

import (
	"strings"
	"testing"
)

const chainLateASSet = "define LATE_AS = [ 64512 ];\n"

func TestChainRuleASSymbolValidation(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), chainPathFixture+chainRulesSetFixture+adaptivePeerConfPlainFilters+chainLateASSet)
	adoptValidAdaptiveConfig(t, env)
	for _, test := range []struct{ kind, name, problem string }{
		{"path-set", "BOGONS_V4", "choose a declared AS set."},
		{"as-position", "BOGONS_V4", "choose a declared AS set."},
		{"prefix-set", "AS_SET", "choose a prefix set of the ipv4 family."},
		{"path-set", "LATE_AS", "LATE_AS is not declared before this block."},
	} {
		t.Run(test.kind+"/"+test.name, func(t *testing.T) {
			form := prefixSetPeerForm(test.name)
			form.Set("ipv4_import_rule_0_cond_0_kind", test.kind)
			form.Set("ipv4_import_rule_0_cond_0_position", "first")
			form.Set("ipv4_import_rule_0_cond_0_mode", "set")
			assertPrefixSetPostRefused(t, env, prefixSetPeerEdit, form, "Rule 1, condition 1: "+test.problem)
		})
	}
	assertNoPeerDraft(t, env, "wrong set types and late AS set")
	t.Run("pending create", func(t *testing.T) { assertPendingASSetAccepted(t, env) })
	t.Run("duplicate", func(t *testing.T) {
		env := localPeerEnv(t)
		writeAdaptiveFile(t, peerFile(env), chainPathFixture+"define AS_SET = 64512;\n"+adaptivePeerConfPlainFilters)
		adoptAdaptiveConfig(t, env)
		form := prefixSetPeerForm("AS_SET")
		form.Set("ipv4_import_rule_0_cond_0_kind", "path-set")
		assertPrefixSetPostRefused(t, env, prefixSetPeerEdit, form, "Rule 1, condition 1: choose a declared AS set.")
		assertNoPeerDraft(t, env, "ambiguous AS set")
	})
	t.Run("editor choices", testChainPathEditorChoices)
}

func assertPendingASSetAccepted(t *testing.T, env *testEnv) {
	t.Helper()
	assertSeeOther(t, postAdaptiveForm(t, env, "/library/as-sets/new", builderForm(
		"name", "PENDING_AS", "entries", "64512..64520")), "stage AS set creation")
	page := env.do(t, "GET", prefixSetPeerEdit, nil).Body.String()
	if !strings.Contains(page, `<option value="PENDING_AS">PENDING_AS</option>`) {
		t.Fatal("the pending AS set is missing from the picker")
	}
	form := prefixSetPeerForm("PENDING_AS")
	form.Set("ipv4_import_rule_0_cond_0_kind", "as-position")
	form.Set("ipv4_import_rule_0_cond_0_position", "first")
	form.Set("ipv4_import_rule_0_cond_0_mode", "set")
	assertSeeOther(t, postAdaptiveForm(t, env, prefixSetPeerEdit, form), "stage a reference to the pending AS set")
	draft := storedDraft(t, env)
	assertAdaptiveCandidateFile(t, env, draft.Changes, "bgp.d/verizon.conf", "if (bgp_path.first ~ PENDING_AS) then reject;")
	assertAdaptiveCandidateFile(t, env, draft.Changes, "bird.conf", "define PENDING_AS = [ 64512..64520 ];")
	page = env.do(t, "GET", prefixSetPeerEdit, nil).Body.String()
	for _, want := range []string{`<option value="first" selected>First AS</option>`,
		`<option value="set" selected>AS set</option>`, `<option value="PENDING_AS" selected>PENDING_AS</option>`} {
		if !strings.Contains(page, want) {
			t.Errorf("the saved AS position is missing %q", want)
		}
	}
}

func testChainPathEditorChoices(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), chainPathFixture+adaptivePeerConfPlainFilters+chainLateASSet)
	adoptValidAdaptiveConfig(t, env)
	for _, test := range []struct{ path, peerAS, asSet, asnDefine, lateSet string }{
		{prefixSetPeerEdit, "702", `<option value="AS_SET">AS_SET</option>`, `<option value="OWNAS"></option>`, ""},
		{"/peers/new", "", `<option value="AS_SET" data-visible-in=",0,1,">AS_SET</option>`, `<option value="OWNAS" data-visible-in=",0,1,"></option>`, `<option value="LATE_AS" data-visible-in=",0,1,">`},
		{"/peers/templates/new", "", `<option value="AS_SET" data-visible-in=",0,1,">AS_SET</option>`, `<option value="OWNAS" data-visible-in=",0,1,"></option>`, `<option value="LATE_AS" data-visible-in=",0," hidden disabled>`},
	} {
		t.Run(test.path, func(t *testing.T) {
			page := env.do(t, "GET", test.path, nil).Body.String()
			for _, want := range []string{`<option value="first">First AS</option>`,
				`<option value="last">Origin AS</option>`, `<option value="last_nonaggregated">Last non-aggregated AS</option>`,
				`data-rules-prefix="ipv4_import" data-direction="import" data-peer-as="` + test.peerAS + `"`, test.asSet, test.asnDefine, test.lateSet} {
				if !strings.Contains(page, want) {
					t.Errorf("editor is missing %q", want)
				}
			}
			if test.path == prefixSetPeerEdit && strings.Contains(page, `<option value="LATE_AS"`) {
				t.Error("peer edit offers a set declared below the peer")
			}
		})
	}
}
