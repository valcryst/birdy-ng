package web

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

const adaptiveFunctionConf = `router id 10.99.0.1;
function pick(int a; prefix p) -> bool
int seen;
{
  seen = a;
  return true;
}
function unused() -> bool { return false; }
filter orphan_export {
  if pick(1, net) then accept;
  reject;
}
include "bgp.d/*.conf";
cli "/run/birdy/bird.ctl";
`

func functionEnv(t *testing.T) *testEnv {
	t.Helper()
	env := localPeerEnv(t)
	writeAdaptiveFile(t, env.confPath, adaptiveFunctionConf)
	adoptValidAdaptiveConfig(t, env)
	return env
}

// deleteStagedFunction posts a removal with the draft view the function's edit page renders.
func deleteStagedFunction(t *testing.T, env *testEnv, name string) *httptest.ResponseRecorder {
	t.Helper()
	return env.do(t, "POST", "/policies/functions/"+name+"/delete",
		url.Values{"draftView": {shownDraftView(t, env, "/policies/functions/"+name+"/edit")}})
}

func TestAdaptiveFunctionEditKeepsTheHeadWithoutListingCalledFunctions(t *testing.T) {
	env := functionEnv(t)

	page := env.do(t, "GET", "/policies/functions/pick/edit?mode=code", nil).Body.String()
	for _, want := range []string{
		`<textarea id="block" name="block"`,
		">function pick(int a; prefix p) -&gt; bool\nint seen; {\n  seen = a;\n  return true;\n}</textarea>",
		`action="/policies/functions/pick/edit"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the edit form should contain %q", want)
		}
	}
	if strings.Contains(page, `name="signature"`) {
		t.Error("an edit must not offer to change the signature callers were written against")
	}

	writeAdaptiveFile(t, env.confPath, strings.Replace(adaptiveFunctionConf,
		"function unused() -> bool { return false; }", "function unused() -> bool { return pick(2, net); }", 1))
	adoptValidAdaptiveConfig(t, env)
	for _, mode := range []string{"", "?mode=code"} {
		page = env.do(t, "GET", "/policies/functions/unused/edit"+mode, nil).Body.String()
		if strings.Contains(page, "Called functions") || strings.Contains(page, "function pick(int a; prefix p) -&gt; bool") {
			t.Errorf("the %q edit form repeats a called function definition", mode)
		}
	}
}

func TestAdaptiveFunctionEditChecksAndStagesCaseArms(t *testing.T) {
	env := functionEnv(t)
	bird := os.Getenv("BIRDY_TEST_BIRD_BINARY")
	if bird != "" {
		env.srv.birdBinary = bird
	}
	const path = "/policies/functions/invalid_roa/edit"
	const function = `roa6 table r6;
function invalid_roa() -> bool {
  case roa_check(r6, net, bgp_path.last_nonaggregated) {
    ROA_VALID: {
      # mark a valid route
      bgp_ext_community.add((unknown 0x4300, 0, 0));
      return false;
    }
    ROA_INVALID: return true;
    else: return false;
  }
}
`
	original := strings.Replace(adaptiveFunctionConf, "filter orphan_export", function+"filter orphan_export", 1)
	writeAdaptiveFile(t, env.confPath, original)
	adoptValidAdaptiveConfig(t, env)
	v, err := env.srv.adaptiveFunctionForm("invalid_roa", "")
	if err != nil {
		t.Fatal(err)
	}
	const edited = "ROA_INVALID: return false;"
	body := strings.Replace(v.Body, "ROA_INVALID: return true;", edited+"\n    ROA_UNKNOWN: return true;", 1)
	form := functionEditFormFromPage(t, env, path, body)
	if res := policyEditPreview(t, env, path, form); res.Err != "" || !strings.Contains(res.Preview, edited) || !strings.Contains(res.Preview, "# mark a valid route") {
		t.Fatalf("preview = %+v, want the edited arm and the unchanged comment", res)
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("preview left a draft (found=%v, err=%v)", ok, err)
	}
	if bird != "" {
		bad := cloneAdaptivePolicyEditForm(form)
		bad.Set("functionBody", strings.Replace(body, edited, "ROA_INVALID: return 42;", 1))
		if res := policyEditPreview(t, env, path, bad); res.Err == "" || res.Preview != "" {
			t.Fatalf("BIRD accepted the wrong return type: %+v", res)
		}
	}
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "stage the edited case arm")
	changes := storedDraft(t, env).Changes.Functions
	if len(changes) != 1 || changes[0].Name != "invalid_roa" || changes[0].Signature != nil ||
		!strings.Contains(*changes[0].Body, edited) || !strings.Contains(*changes[0].Body, "ROA_UNKNOWN: return true;") ||
		!strings.Contains(*changes[0].Body, "# mark a valid route") {
		t.Fatalf("unexpected function draft: %+v", changes)
	}
	if got := readAdaptiveFile(t, env.confPath); got != original {
		t.Fatal("EDIT wrote the source config instead of only staging a draft")
	}
}

func TestAdaptiveFunctionCreateEditAndDeleteStageDrafts(t *testing.T) {
	env := functionEnv(t)
	before := readAdaptiveFile(t, env.confPath)

	create := url.Values{"file": {peerFile(env)}, "block": {"function fresh(int a; bool b) -> int {\n  return a;\n}"}}
	rec := postAdaptiveForm(t, env, "/policies/functions/new", create)
	assertSeeOther(t, rec, "create a function")
	if flash := flashOf(rec); !strings.Contains(flash, "Staged a new function fresh (draft revision 1).") {
		t.Errorf("flash = %q, want the staged create", flash)
	}
	draft := storedDraft(t, env)
	if len(draft.Changes.Functions) != 1 {
		t.Fatalf("staged functions = %+v, want one", draft.Changes.Functions)
	}
	created := draft.Changes.Functions[0]
	if created.Name != "fresh" || created.Kind != configmap.ChangeCreate || created.Signature == nil ||
		*created.Signature != "(int a; bool b) -> int" || created.Body == nil || *created.Body != "  return a;" {
		t.Fatalf("staged create = %+v, want the typed signature and the body with its indentation", created)
	}
	assertAdaptiveCandidateExact(t, env, draft.Changes, "bgp.d/verizon.conf",
		strings.Replace(adaptivePeerConf, "template bgp verizon {",
			"function fresh(int a; bool b) -> int {\n  return a;\n}\n\ntemplate bgp verizon {", 1))

	rec = postAdaptiveForm(t, env, "/policies/functions/pick/edit", url.Values{"block": {"function pick(int a; prefix p) -> bool\nint seen; {\n  seen = 2;\n  return false;\n}"}})
	assertSeeOther(t, rec, "edit a function")
	draft = storedDraft(t, env)
	if len(draft.Changes.Functions) != 2 || draft.Changes.Functions[1].Signature != nil {
		t.Fatalf("staged functions = %+v, want the create and a body-only update", draft.Changes.Functions)
	}
	assertAdaptiveCandidateExact(t, env, draft.Changes, "bird.conf",
		strings.Replace(adaptiveFunctionConf, "  seen = a;\n  return true;", "  seen = 2;\n  return false;", 1))

	rec = deleteStagedFunction(t, env, "unused")
	assertSeeOther(t, rec, "delete an unused function")
	if flash := flashOf(rec); !strings.Contains(flash, "Staged the removal of function unused (draft revision 3).") {
		t.Errorf("flash = %q, want the staged removal", flash)
	}
	if got := readAdaptiveFile(t, env.confPath); got != before {
		t.Errorf("staging wrote the entry file:\n%s", got)
	}
}

func TestAdaptiveFunctionRefusalsStageNothing(t *testing.T) {
	env := functionEnv(t)

	inUse := deleteStagedFunction(t, env, "pick")
	assertSeeOther(t, inUse, "delete a called function")
	if flash := flashOf(inUse); !strings.Contains(flash, "another statement of the config still names this function") {
		t.Errorf("flash = %q, want the in-use refusal", flash)
	}

	escape := postAdaptiveForm(t, env, "/policies/functions/unused/edit", url.Values{
		"block": {"function unused() -> bool {\nreturn true;\n}\nfilter evil { accept; }\nfunction tail() -> bool {\n}"},
	})
	if escape.Code != http.StatusOK || !strings.Contains(escape.Body.String(), "write exactly one function block") {
		t.Errorf("a body that closes the block: code=%d body=%s", escape.Code, escape.Body.String())
	}

	unnamed := postAdaptiveForm(t, env, "/policies/functions/new", url.Values{
		"file": {peerFile(env)}, "block": {"function FUNCTION_NAME() {\n}"},
	})
	if unnamed.Code != http.StatusOK || !strings.Contains(unnamed.Body.String(), "replace FUNCTION_NAME with a name of your own") {
		t.Errorf("a create that keeps the placeholder: code=%d", unnamed.Code)
	}

	env.srv.birdBinary = failingBirdBinary(t, "bird: bird.conf:7:6 syntax error, unexpected CF_SYM_UNDEFINED")
	gate := postAdaptiveForm(t, env, "/policies/functions/unused/edit", url.Values{"block": {"function unused() -> bool {\nreturn missing_helper();\n}"}})
	if gate.Code != http.StatusOK || !strings.Contains(gate.Body.String(), "CF_SYM_UNDEFINED") {
		t.Errorf("a body bird -p rejects: code=%d body=%s", gate.Code, gate.Body.String())
	}

	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Errorf("a refusal stored a draft (found=%v, err=%v)", ok, err)
	}
}

func TestAdaptiveFunctionRoutesAreAdaptiveOnly(t *testing.T) {
	env := newTestEnv(t, false)

	for _, path := range []string{"/policies/functions/new", functionBuilderPath, "/policies/functions/pick/edit"} {
		if rec := env.do(t, "GET", path, nil); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s outside Adaptive mode: code=%d, want 404", path, rec.Code)
		}
	}
	for _, path := range []string{functionBuilderPath, "/policies/functions/pick/delete"} {
		if rec := env.do(t, "POST", path, url.Values{"draftView": {""}}); rec.Code != http.StatusConflict {
			t.Errorf("POST %s outside Adaptive mode: code=%d, want 409", path, rec.Code)
		}
	}
}

func realBirdBinary(t *testing.T) string {
	t.Helper()
	bin := os.Getenv("BIRDY_TEST_BIRD_BINARY")
	if bin == "" {
		t.Skip("BIRDY_TEST_BIRD_BINARY names no bird checker")
	}
	return bin
}

func TestAdaptiveFunctionDeleteChecksTheMergedCandidate(t *testing.T) {
	bin := realBirdBinary(t)
	env := functionEnv(t)
	env.srv.birdBinary = bin

	rec := postAdaptiveForm(t, env, "/policies/orphan_export/edit", url.Values{
		"block": {"filter orphan_export {\n  if unused() then accept;\n  reject;\n}"},
	})
	assertSeeOther(t, rec, "stage a filter that calls the function")

	rec = deleteStagedFunction(t, env, "unused")

	assertSeeOther(t, rec, "delete a function a pending edit calls")
	if flash := flashOf(rec); !strings.Contains(flash, "The removal of function unused was not staged: function unused: another statement of the config still names this function") {
		t.Errorf("flash = %q, want the in-use refusal", flash)
	}
	if draft := storedDraft(t, env); draft.Revision != 1 || len(draft.Changes.Functions) != 0 {
		t.Errorf("draft = revision %d, functions %+v; want the filter edit alone", draft.Revision, draft.Changes.Functions)
	}
}

func TestAdaptiveFunctionDeleteFollowsAPendingEditThatDropsTheCall(t *testing.T) {
	bin := realBirdBinary(t)
	env := functionEnv(t)
	env.srv.birdBinary = bin

	rec := postAdaptiveForm(t, env, "/policies/orphan_export/edit", url.Values{"block": {"filter orphan_export {\n  reject;\n}"}})
	assertSeeOther(t, rec, "stage a filter that stops calling the function")

	rec = deleteStagedFunction(t, env, "pick")

	assertSeeOther(t, rec, "delete the function the pending edit no longer calls")
	if flash := flashOf(rec); !strings.Contains(flash, "Staged the removal of function pick (draft revision 2).") {
		t.Errorf("flash = %q, want the staged removal", flash)
	}
}

func TestAdaptiveFunctionSaveNeedsBIRDToCheckTheCandidate(t *testing.T) {
	env := functionEnv(t)
	env.srv.birdBinary = "definitely-not-a-real-bird-binary"

	rec := postAdaptiveForm(t, env, "/policies/functions/unused/edit", url.Values{"block": {"function unused() -> bool {\nreturn true;\n}"}})

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Cannot verify the function with bird -p") {
		t.Errorf("a save without a checker: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Errorf("an unchecked save stored a draft (found=%v, err=%v)", ok, err)
	}
}

func TestAdaptiveFunctionActionsReturnToTheFunctionsTab(t *testing.T) {
	env := functionEnv(t)

	for name, rec := range map[string]*httptest.ResponseRecorder{
		"edit":      postAdaptiveForm(t, env, "/policies/functions/pick/edit", url.Values{"block": {"function pick(int a; prefix p) -> bool\nint seen; {\n  return false;\n}"}}),
		"no change": postAdaptiveForm(t, env, "/policies/functions/unused/edit", url.Values{"block": {"function unused() -> bool {\n return false;\n}"}}),
	} {
		if got := rec.Header().Get("Location"); got != "/policies?tab=functions" {
			t.Errorf("%s redirects to %q, want the functions tab", name, got)
		}
	}
	if got := deleteStagedFunction(t, env, "unused").Header().Get("Location"); got != "/policies?tab=functions" {
		t.Errorf("delete redirects to %q, want the functions tab", got)
	}
}

func TestAdaptiveFunctionsTabShowsPendingChangesAndAmendsAPendingCreate(t *testing.T) {
	env := functionEnv(t)
	postAdaptiveForm(t, env, "/policies/functions/new", url.Values{
		"file": {peerFile(env)}, "block": {"function fresh(int a) -> int {\n  return a;\n}"},
	})
	postAdaptiveForm(t, env, "/policies/functions/pick/edit", url.Values{"block": {"function pick(int a; prefix p) -> bool\nint seen; {\n  return false;\n}"}})
	deleteStagedFunction(t, env, "unused")

	tab := env.do(t, "GET", "/policies?tab=functions", nil).Body.String()
	for _, want := range []string{"pending new", "pending edit", "pending removal", `href="/policies/functions/fresh/edit"`} {
		if !strings.Contains(tab, want) {
			t.Errorf("the functions tab should contain %q", want)
		}
	}
	if strings.Contains(tab, `action="/policies/functions/fresh/delete"`) {
		t.Error("a function only the draft creates must not offer a removal the updater would refuse")
	}

	page := env.do(t, "GET", "/policies/functions/fresh/edit", nil).Body.String()
	for _, want := range []string{"pending new function", "function fresh(int a) -&gt; int {", "return a;"} {
		if !strings.Contains(page, want) {
			t.Errorf("the reopened create should contain %q", want)
		}
	}
	rec := postAdaptiveForm(t, env, "/policies/functions/fresh/edit", url.Values{"block": {"function fresh(int a) -> int {\n  return a + 1;\n}"}})
	assertSeeOther(t, rec, "amend a pending create")

	var created []configmap.FunctionDraft
	for _, change := range storedDraft(t, env).Changes.Functions {
		if change.Name == "fresh" {
			created = append(created, change)
		}
	}
	if len(created) != 1 || created[0].Kind != configmap.ChangeCreate || *created[0].Body != "  return a + 1;" ||
		*created[0].Signature != "(int a) -> int" || created[0].File != peerFile(env) {
		t.Errorf("staged fresh = %+v, want one create with the new body and the original signature and file", created)
	}
}

func TestAdaptiveFunctionCallersFollowIncludeSites(t *testing.T) {
	root := t.TempDir()
	writeAdaptiveFile(t, filepath.Join(root, "bird.conf"), `function is_documentation() -> bool {
  return net ~ [ 192.0.2.0/24+ ];
}
filter import_first {
  include "shared.inc";
  accept;
}
filter import_second {
  if true then {
    include "shared.inc";
  }
  reject;
}
function wrapped_check() -> bool {
  include "shared.inc";
  return false;
}
`)
	writeAdaptiveFile(t, filepath.Join(root, "shared.inc"), `include "nested.inc";
`)
	writeAdaptiveFile(t, filepath.Join(root, "nested.inc"), `if is_documentation() then print "documentation";
`)
	parsed := birdcfg.ParseConfigTree(root, "bird.conf")
	if len(parsed.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", parsed.Diagnostics)
	}

	rows := adaptiveFunctionRows(parsed, configmap.Draft{})

	want := []adaptiveFunctionUse{
		{Label: "filter import_first", Href: "/policies/import_first/edit"},
		{Label: "filter import_second", Href: "/policies/import_second/edit"},
		{Label: "function wrapped_check", Href: "/policies/functions/wrapped_check/edit"},
	}
	if rows[0].Name != "is_documentation" || !slices.Equal(rows[0].Users, want) {
		t.Errorf("callers of %s = %v, want %v", rows[0].Name, rows[0].Users, want)
	}
}

func TestAdaptiveFunctionCreateAcceptsBrowserLineEndings(t *testing.T) {
	env := policyEnv(t)
	rec := postAdaptiveForm(t, env, "/policies/functions/new", url.Values{
		"file":  {env.confPath},
		"block": {"function from_edge(int asn) -> bool {\r\n  if bgp_path.first = asn then {\r\n    return true;\r\n  }\r\n}"},
	})
	assertSeeOther(t, rec, "create a function with CRLF line endings")
	functions := storedDraft(t, env).Changes.Functions
	if len(functions) != 1 || *functions[0].Body != "  if bgp_path.first = asn then {\n    return true;\n  }" {
		t.Fatalf("staged functions = %+v", functions)
	}
}

func TestAdaptiveFunctionBlockEditChangesNameAndSignature(t *testing.T) {
	env := functionEnv(t)
	const path = "/policies/functions/unused/edit"
	block := "# returns a level\nfunction level(int base) -> int {\n  return base;\n}"
	assertSeeOther(t, postAdaptiveForm(t, env, path, url.Values{"block": {block}}), "rename a function and change its signature")
	want := strings.Replace(adaptiveFunctionConf, "function unused() -> bool { return false; }", block, 1)
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bird.conf", want)

	if page := env.do(t, "GET", path+"?mode=code", nil).Body.String(); !strings.Contains(html.UnescapeString(page), ">"+block+"</textarea>") {
		t.Error("reopening lost the declaration as typed")
	}
	next := strings.Replace(block, "return base;", "return base + 1;", 1)
	assertSeeOther(t, postAdaptiveForm(t, env, path, url.Values{"block": {next}}), "edit the renamed function again")
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bird.conf", strings.Replace(want, block, next, 1))
}

func TestAdaptiveFunctionRenameIsRefusedWhileItIsCalled(t *testing.T) {
	env := functionEnv(t)
	rec := postAdaptiveForm(t, env, "/policies/functions/pick/edit", url.Values{
		"block": {"function chosen(int a; prefix p) -> bool {\n  return true;\n}"},
	})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "The config updater refuses this change") {
		t.Errorf("code=%d, want the refusal that names the remaining caller", rec.Code)
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Errorf("a refused rename stored a draft (found=%v, err=%v)", ok, err)
	}
}
