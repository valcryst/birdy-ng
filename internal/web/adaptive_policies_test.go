package web

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
	"github.com/valcryst/birdy-ng/internal/store"
)

const adaptivePolicyConf = `router id 10.99.0.1;
filter orphan_export { reject; }
function lab_helper() -> bool { return true; }
include "bgp.d/*.conf";
cli "/run/birdy/bird.ctl";
`

// policyEnv re-adopts the entry file with a filter the config never uses beside the
// filter bgp.d/verizon.conf already declares and its template references.
func policyEnv(t *testing.T) *testEnv {
	t.Helper()
	env := localPeerEnv(t)
	writeAdaptiveFile(t, env.confPath, adaptivePolicyConf)
	adoptValidAdaptiveConfig(t, env)
	return env
}

func TestAdaptivePoliciesListShowsCustomFiltersAndTheirActions(t *testing.T) {
	env := policyEnv(t)
	if _, err := env.store.CreatePolicy(store.Policy{Name: "MODEL_IMPORT", Direction: store.DirImport}); err != nil {
		t.Fatalf("create a model policy: %v", err)
	}

	page := env.do(t, "GET", "/policies", nil).Body.String()
	for _, want := range []string{
		"Filters in your config files",
		`href="/policies/new"`,
		"Add Filter</a>",
		`href="/policies?tab=functions"`,
		`href="/policies/orphan_export/edit"`,
		`action="/policies/orphan_export/delete"`,
		`<span class="badge">CUSTOM</span>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the policies page should contain %q", want)
		}
	}
	for _, unwanted := range []string{
		`class="subnav"`,
		"Add policy</a>",
		"Declared at",
		"birdy stages no new filter",
		"A filter body is code",
		"Filter code",
		"MODEL_IMPORT",
		"Assign policies",
		"<textarea",
	} {
		if strings.Contains(page, unwanted) {
			t.Errorf("the policies page must not contain %q", unwanted)
		}
	}
}

const adaptiveSectionConf = `filter in_used { accept; }
filter out_used { accept; }
filter both_used { accept; }
filter marked_in {
  # birdy-channel: ipv4 import
  accept;
}
filter marked_out {
  # birdy-channel: ipv4 export
  accept;
}
filter broken_marker {
  # birdy-channel: ipv9 import
  accept;
}
filter imp_lookalike { accept; }

template bgp verizon {
  local as 65547;
  multihop 2;
  ipv4 {
    import filter in_used;
    export filter out_used;
  };
}

protocol bgp AS702_SR3_V4 from verizon {
  source address 10.77.3.1;
  neighbor 10.77.3.3 as 702;
}

protocol bgp AS702_BOTH from verizon {
  source address 10.77.3.1;
  neighbor 10.77.3.4 as 702;
  ipv4 {
    import filter both_used;
    export filter both_used;
  };
}

protocol bgp AS702_MARKED from verizon {
  source address 10.77.3.1;
  neighbor 10.77.3.5 as 702;
  ipv4 {
    import filter marked_out;
    export none;
  };
}

protocol bgp AS702_BROKEN from verizon {
  source address 10.77.3.1;
  neighbor 10.77.3.6 as 702;
  ipv4 {
    import filter broken_marker;
    export none;
  };
}
`

// sectionTitleOf names the table heading above the row that holds a filter's delete form.
func sectionTitleOf(t *testing.T, page, name string) string {
	t.Helper()
	at := strings.Index(page, `action="/policies/`+name+`/delete"`)
	if at < 0 {
		t.Fatalf("no row deletes filter %s", name)
	}
	const open = `<h2 class="card-title">`
	start := strings.LastIndex(page[:at], open)
	if start < 0 {
		t.Fatalf("no section heading above filter %s", name)
	}
	start += len(open)
	return page[start : start+strings.Index(page[start:], "</h2>")]
}

func TestAdaptivePoliciesListGroupsFiltersByActualUsageOnly(t *testing.T) {
	env := policyEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptiveSectionConf)
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", "/policies", nil).Body.String()
	for name, want := range map[string]string{
		"in_used":       "Used on import only",
		"out_used":      "Used on export only",
		"marked_out":    "Used on import only",
		"broken_marker": "Used on import only",
		"both_used":     "Used in both directions",
		"marked_in":     "Unused",
		"imp_lookalike": "Unused",
		"orphan_export": "Unused",
	} {
		if got := sectionTitleOf(t, page, name); got != want {
			t.Errorf("filter %s sits under %q, want %q", name, got, want)
		}
	}
}

func TestAdaptivePolicyFunctionsPageListsDeclarationsWithRealCallers(t *testing.T) {
	env := policyEnv(t)
	writeAdaptiveFile(t, env.confPath, `router id 10.99.0.1;
function helper_used() -> bool { return true; }
function helper_caller() -> bool { return helper_used(); }
function helper_idle() -> bool { return false; }
function helper_commented() -> bool { return true; }
filter user_filter {
  # helper_commented()
  if helper_caller() then accept;
  reject;
}
include "bgp.d/*.conf";
cli "/run/birdy/bird.ctl";
`)
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", "/policies?tab=functions", nil).Body.String()
	for _, want := range []string{
		`href="/policies/functions/new/builder"`,
		"Add function</a>",
		`href="/policies/functions/helper_idle/edit"`,
		`action="/policies/functions/helper_idle/delete"`,
		`name="draftView"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the functions tab should contain %q", want)
		}
	}
	for _, tc := range []struct{ function, want string }{
		{"helper_used", "function helper_caller"},
		{"helper_caller", "filter user_filter"},
		{"helper_idle", "Not called"},
		{"helper_commented", "Not called"},
	} {
		row := tableRowNaming(t, page, `action="/policies/functions/`+tc.function+`/delete"`)
		if !strings.Contains(row, tc.want) {
			t.Errorf("function %s should show %q under Used by: %s", tc.function, tc.want, row)
		}
	}
	if strings.Contains(page, `action="/policies/user_filter/delete"`) {
		t.Error("the functions tab must not list filters")
	}
	if filters := env.do(t, "GET", "/policies?tab=nonsense", nil).Body.String(); !strings.Contains(filters, `action="/policies/user_filter/delete"`) {
		t.Error("an unknown tab must fall back to the filters")
	}
}

func TestAdaptivePoliciesListShowsEffectiveImportAndExportUsers(t *testing.T) {
	env := policyEnv(t)
	writeAdaptiveFile(t, peerFile(env), strings.Replace(adaptivePeerConfTwoFilters, "export none;", "export filter verizon_out;", 1))
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", "/policies", nil).Body.String()
	for _, tc := range []struct{ filter, want string }{
		{"verizon_in", "AS702_SR3_V4"},
		{"verizon_out", "AS702_SR3_V4"},
		{"orphan_export", "No BGP peers"},
	} {
		if row := tableRowNaming(t, page, "/policies/"+tc.filter+"/edit"); !strings.Contains(row, tc.want) {
			t.Errorf("filter %s should show %q under Used by: %s", tc.filter, tc.want, row)
		}
	}
}

func TestAdaptivePoliciesListClassifiesNestedTemplateInheritedFilters(t *testing.T) {
	env := policyEnv(t)
	writeAdaptiveFile(t, peerFile(env), `filter chain_in { accept; }
filter chain_out { accept; }

template bgp chain_base {
  local as 65547;
  ipv4 {
    import filter chain_in;
    export filter chain_out;
  };
}

template bgp chain_leaf from chain_base {
  multihop 2;
}

protocol bgp AS702_CHAINED from chain_leaf {
  source address 10.77.3.1;
  neighbor 10.77.3.3 as 702;
}
`)
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", "/policies", nil).Body.String()
	for _, tc := range []struct{ filter, heading string }{
		{"chain_in", "Used on import only"},
		{"chain_out", "Used on export only"},
	} {
		if got := sectionTitleOf(t, page, tc.filter); got != tc.heading {
			t.Errorf("filter %s sits under %q, want %q", tc.filter, got, tc.heading)
		}
		row := tableRowNaming(t, page, "/policies/"+tc.filter+"/edit")
		if !strings.Contains(row, "AS702_CHAINED") {
			t.Errorf("filter %s should list peer AS702_CHAINED under Used by: %s", tc.filter, row)
		}
	}
}

func TestAdaptiveNewPolicyOmitsConfigFunctions(t *testing.T) {
	env := policyEnv(t)

	page := env.do(t, "GET", "/policies/new", nil).Body.String()
	if !strings.Contains(page, "Stage filter") || strings.Contains(page, "Called functions") {
		t.Fatal("new policy must show the create form without listing unrelated functions")
	}
}

func TestAdaptivePolicyEditOmitsCalledFunctionsPanel(t *testing.T) {
	env := policyEnv(t)
	writeAdaptiveFile(t, env.confPath, `router id 10.99.0.1;
function match_route() -> bool { return true; }
function lab_helper() -> bool { return false; }
filter orphan_export {
  # lab_helper()
  if match_route() then accept;
  reject;
}
include "bgp.d/*.conf";
`)
	adoptValidAdaptiveConfig(t, env)

	for _, suffix := range []string{"", "?mode=code"} {
		page := env.do(t, "GET", "/policies/orphan_export/edit"+suffix, nil).Body.String()
		if !strings.Contains(page, "match_route()") {
			t.Errorf("edit mode %q lost the filter's function call", suffix)
		}
		if strings.Contains(page, "Called functions") || strings.Contains(page, "function match_route()") {
			t.Errorf("edit mode %q still shows the called function's definition", suffix)
		}
	}
}

// policyNames lists the model rows, so a test can prove an Adaptive route wrote none
// beside the built-ins the store seeds.
func policyNames(t *testing.T, env *testEnv) []string {
	t.Helper()
	policies, err := env.store.ListPolicies()
	if err != nil {
		t.Fatalf("list policies: %v", err)
	}
	names := make([]string, 0, len(policies))
	for _, policy := range policies {
		names = append(names, policy.Name)
	}
	return names
}

func TestAdaptivePolicyCreateAndEditStageTheBodyWithoutWritingFiles(t *testing.T) {
	env := policyEnv(t)
	model := policyNames(t, env)
	before := readAdaptiveFile(t, env.confPath)
	body := "if net = 192.0.2.0/24 then accept;\n  reject;"

	create := url.Values{"name": {"orphan_import"}, "file": {peerFile(env)}, "body": {body}}
	rec := postAdaptiveForm(t, env, "/policies/new", create)
	assertSeeOther(t, rec, "create a filter")
	if flash := flashOf(rec); !strings.Contains(flash, "Staged a new filter orphan_import (draft revision 1).") {
		t.Errorf("flash = %q, want the staged create", flash)
	}
	draft := storedDraft(t, env)
	if len(draft.Changes.Policies) != 1 {
		t.Fatalf("staged policies = %+v, want one", draft.Changes.Policies)
	}
	change := draft.Changes.Policies[0]
	if change.Name != "orphan_import" || change.Kind != configmap.ChangeCreate || change.File != peerFile(env) ||
		change.Body == nil || *change.Body != body {
		t.Fatalf("staged filter = %+v, want the body and the chosen file", change)
	}
	if got := readAdaptiveFile(t, env.confPath); got != before {
		t.Errorf("the create wrote the entry file:\n%s", got)
	}
	assertAdaptiveCandidateExact(t, env, draft.Changes, "bgp.d/verizon.conf",
		"filter orphan_import {\n"+body+"\n}\n\n"+adaptivePeerConf)

	edit := env.do(t, "GET", "/policies/orphan_export/edit?mode=code", nil).Body.String()
	for _, want := range []string{`<textarea id="block" name="block"`, ">filter orphan_export {\n reject;\n}</textarea>"} {
		if !strings.Contains(edit, want) {
			t.Errorf("the edit form should contain %q", want)
		}
	}
	unchanged := env.do(t, "POST", "/policies/orphan_export/edit", url.Values{
		"draftView": {shownDraftView(t, env, "/policies/orphan_export/edit")}, "block": {"filter orphan_export {\r\n reject;\r\n}"},
	})
	if flash := flashOf(unchanged); !strings.Contains(flash, "The form changed nothing on orphan_export; nothing was saved.") {
		t.Errorf("flash = %q, want the unchanged refusal", flash)
	}

	newBody := "reject;\n  accept;"
	rec = postAdaptiveForm(t, env, "/policies/orphan_export/edit", url.Values{"block": {configmap.FilterBlockText("orphan_export", newBody)}})
	assertSeeOther(t, rec, "edit a filter")
	if flash := flashOf(rec); !strings.Contains(flash, "Staged a change to orphan_export (draft revision 2).") {
		t.Errorf("flash = %q, want the staged edit", flash)
	}
	draft = storedDraft(t, env)
	if len(draft.Changes.Policies) != 2 {
		t.Fatalf("staged policies = %+v, want the create and the update", draft.Changes.Policies)
	}
	if updated := draft.Changes.Policies[1]; updated.Name != "orphan_export" ||
		updated.Kind != configmap.ChangeUpdate || updated.Body == nil || *updated.Body != newBody {
		t.Fatalf("staged edit = %+v, want the new body", updated)
	}
	assertAdaptiveCandidateExact(t, env, draft.Changes, "bird.conf",
		"router id 10.99.0.1;\nfilter orphan_export {\n"+newBody+"\n}\nfunction lab_helper() -> bool { return true; }\ninclude \"bgp.d/*.conf\";\ncli \"/run/birdy/bird.ctl\";\n")
	if got := readAdaptiveFile(t, env.confPath); got != before {
		t.Errorf("the edit wrote the entry file:\n%s", got)
	}

	escape := env.do(t, "POST", "/policies/orphan_export/edit", url.Values{
		"draftView": {shownDraftView(t, env, "/policies/orphan_export/edit")},
		"block":     {"filter orphan_export {\naccept;\n}\nprotocol bgp evil { neighbor 192.0.2.1 as 65000; }\nfilter tail {\n}"},
	})
	if escape.Code != http.StatusOK {
		t.Fatalf("a body that closes the block: code=%d body=%s", escape.Code, escape.Body.String())
	}
	if page := escape.Body.String(); !strings.Contains(page, "the body closes the filter block and writes outside it") {
		t.Errorf("the form does not report the refused body:\n%s", page)
	}
	if after := storedDraft(t, env); len(after.Changes.Policies) != 2 {
		t.Errorf("the refused body staged another change: %+v", after.Changes.Policies)
	}

	// birdy's parser accepts this body; only BIRD's own checker sees the symbol.
	env.srv.birdBinary = failingBirdBinary(t, "bird: bird.conf:7:6 syntax error, unexpected CF_SYM_UNDEFINED")
	gate := postAdaptiveForm(t, env, "/policies/orphan_export/edit", url.Values{"block": {"filter orphan_export {\nif missing_helper() then accept;\n  reject;\n}"}})
	if gate.Code != http.StatusOK || !strings.Contains(gate.Body.String(), "CF_SYM_UNDEFINED") {
		t.Errorf("a body bird -p rejects: code=%d body=%s", gate.Code, gate.Body.String())
	}
	if after := storedDraft(t, env); len(after.Changes.Policies) != 2 {
		t.Errorf("the bird -p rejection staged a change: %+v", after.Changes.Policies)
	}
	if after := policyNames(t, env); !slices.Equal(after, model) {
		t.Errorf("an Adaptive route wrote the model: %v, want %v", after, model)
	}
}

func TestAdaptivePolicyEditRefusesInvalidDeclarationOrBraceChanges(t *testing.T) {
	env := policyEnv(t)
	for _, block := range []string{"function orphan_export {\n  reject;\n}", "filter orphan_export {\n  reject;"} {
		rec := postAdaptiveForm(t, env, "/policies/orphan_export/edit", url.Values{"block": {block}})
		page := rec.Body.String()
		if rec.Code != http.StatusOK || !strings.Contains(page, "Keep the declaration and outer braces") ||
			!strings.Contains(page, ">"+block+"</textarea>") {
			t.Errorf("refused edit did not explain the error and retain %q: code=%d", block, rec.Code)
		}
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Errorf("a refused edit stored a draft (found=%v, err=%v)", ok, err)
	}
}
