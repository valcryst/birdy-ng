package web

import (
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestAdaptiveFunctionBuilderUsesTheEditDiagram(t *testing.T) {
	env := policyEnv(t)
	page := env.do(t, "GET", functionBuilderPath+"?preset=EXPORT_OWN", nil)
	for _, want := range []string{`<h1>New function</h1>`, `data-function-rules=`, `data-fn-layout="expand"`,
		`name="editMode" value="rules"`, `name="signature" type="text" class="mono" value="() -&gt; bool"`, `name="file"`, `href="/policies/functions/new"`, subnavFunctions} {
		if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), want) {
			t.Errorf("new function (HTTP %d) lacks %q", page.Code, want)
		}
	}
	for _, unwanted := range []string{`name="familyV4"`, `name="maxAsPathLen"`, `name="functionDigest"`, `name="preset"`} {
		if strings.Contains(page.Body.String(), unwanted) {
			t.Errorf("new function still contains %q", unwanted)
		}
	}
}

func newFunctionBuilderPost(t *testing.T, env *testEnv) url.Values {
	t.Helper()
	return url.Values{
		"editMode": {"rules"}, "name": {"pick_value"}, "signature": {"(int x) -> int"},
		"file": {peerFile(env)}, "functionBody": {"case x { 0: return 1; else: return x; }"},
		"draftView": {shownDraftView(t, env, functionBuilderPath)},
	}
}

func functionBuilderPreview(t *testing.T, env *testEnv, form url.Values) previewResp {
	t.Helper()
	rec := env.do(t, "POST", functionBuilderPath+"/preview", form)
	var payload previewResp
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("preview HTTP %d: %s (%v)", rec.Code, rec.Body.String(), err)
	}
	return payload
}

func TestAdaptiveFunctionBuilderPreviewsStagesAndReopensOneFunction(t *testing.T) {
	env := policyEnv(t)
	form := newFunctionBuilderPost(t, env)
	preview := functionBuilderPreview(t, env, form)
	if preview.Err != "" || !strings.Contains(preview.Preview, "function pick_value(int x) -> int {") || preview.File == "" {
		t.Fatalf("preview = %+v", preview)
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("preview wrote a draft: exists=%t, err=%v", ok, err)
	}
	staged := env.do(t, "POST", functionBuilderPath, form)
	assertSeeOther(t, staged, "stage one function")
	if got := staged.Header().Get("Location"); got != adaptiveFunctionsPath {
		t.Errorf("redirect = %q", got)
	}
	changes := storedDraft(t, env).Changes
	if len(changes.Policies) != 0 || len(changes.Functions) != 1 {
		t.Fatalf("draft = %+v, want one function", changes)
	}
	f := changes.Functions[0]
	if f.Kind != configmap.ChangeCreate || f.Name != "pick_value" || f.File != form.Get("file") || *f.Signature != form.Get("signature") || *f.Body != form.Get("functionBody") {
		t.Errorf("function draft = %+v", f)
	}
	page := env.do(t, "GET", "/policies/functions/pick_value/edit", nil).Body.String()
	for _, want := range []string{`data-function-rules=`, `name="functionDigest"`, "pending new function", "return x;"} {
		if !strings.Contains(page, want) {
			t.Errorf("reopened edit lacks %q", want)
		}
	}
	form.Set("name", "second")
	if got := functionBuilderPreview(t, env, form); got.Err != staleDraftViewRefusal {
		t.Errorf("stale preview = %+v", got)
	}
	if rec := env.do(t, "POST", functionBuilderPath, form); !strings.Contains(rec.Body.String(), staleDraftViewRefusal) {
		t.Errorf("stale submit HTTP %d did not explain the refusal", rec.Code)
	}
	if got := len(storedDraft(t, env).Changes.Functions); got != 1 {
		t.Errorf("stale submit left %d functions in the draft", got)
	}
}

func TestAdaptiveFunctionBuilderCanStageAnEmptyVoidFunction(t *testing.T) {
	env := policyEnv(t)
	form := newFunctionBuilderPost(t, env)
	form.Set("signature", "()")
	form.Set("functionBody", "")
	assertSeeOther(t, env.do(t, "POST", functionBuilderPath, form), "stage an empty function")
	functions := storedDraft(t, env).Changes.Functions
	if len(functions) != 1 || functions[0].Body == nil || *functions[0].Body != "" {
		t.Errorf("draft functions = %+v, want one with an empty body", functions)
	}
}

func TestAdaptiveFunctionBuilderValidatesTheFormAndFullCandidate(t *testing.T) {
	env := policyEnv(t)
	for _, tc := range []struct{ field, value, problem string }{
		{"name", "", "A function needs a name."},
		{"signature", "", "A function needs its parameter list, at least ()."},
		{"file", "missing.conf", "Choose a file of this config."},
		{"functionBody", "", "did not submit a body"},
		{"functionBody", "return no_such_value;", "no_such_value"},
	} {
		t.Run(tc.field+tc.value, func(t *testing.T) {
			if tc.value == "return no_such_value;" {
				env.srv.birdBinary = realBirdBinary(t)
			}
			form := newFunctionBuilderPost(t, env)
			if tc.field == "functionBody" && tc.value == "" {
				form.Del(tc.field)
			} else {
				form.Set(tc.field, tc.value)
			}
			got := functionBuilderPreview(t, env, form)
			if got.Preview != "" || (!strings.Contains(got.Err, tc.problem) && got.Fields[tc.field] != tc.problem) {
				t.Errorf("preview = %+v, want %q", got, tc.problem)
			}
			rec := env.do(t, "POST", functionBuilderPath, form)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.problem) || !strings.Contains(rec.Body.String(), `data-function-rules=`) {
				t.Errorf("save HTTP %d did not return the builder with %q", rec.Code, tc.problem)
			}
			if tc.value == "return no_such_value;" && !strings.Contains(rec.Body.String(), `&#34;no_such_value&#34;`) {
				t.Error("invalid rule was not retained")
			}
		})
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("invalid submits stored a draft: exists=%t, err=%v", ok, err)
	}
}

func TestAdaptiveFunctionBuilderScopeFollowsTheTargetFile(t *testing.T) {
	env := policyEnv(t)
	writeAdaptiveFile(t, env.confPath, strings.Replace(adaptivePolicyConf, `cli "/run/birdy/bird.ctl";`, `roa4 table after_peers;
function later_helper() -> bool { return false; }
include "late.conf";
cli "/run/birdy/bird.ctl";`, 1))
	late := filepath.Join(filepath.Dir(env.confPath), "late.conf")
	writeAdaptiveFile(t, late, "# local helpers\n")
	adoptValidAdaptiveConfig(t, env)
	form, err := env.srv.adaptiveFunctionForm("", "")
	if err != nil || !form.CanSave {
		t.Fatalf("new form not available: %+v (%v)", form, err)
	}
	scope := env.srv.newFunctionRuleScope(form)
	after := scope[late]
	for _, file := range []string{peerFile(env), env.confPath} {
		before := scope[file]
		if !slices.Contains(before.Symbols, "lab_helper()") || slices.Contains(before.Symbols, "later_helper()") || slices.Contains(before.Tables, "after_peers") {
			t.Errorf("scope at %s = %+v", file, before)
		}
	}
	if !slices.Contains(after.Symbols, "later_helper()") || !slices.Contains(after.Tables, "after_peers") {
		t.Errorf("scope at the file behind the peers = %+v", after)
	}
}
