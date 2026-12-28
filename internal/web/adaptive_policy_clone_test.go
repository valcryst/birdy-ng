package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestAdaptivePolicyClonesKeepDependenciesInScope(t *testing.T) {
	bin := realBirdBinary(t)
	env := functionEnv(t)
	env.srv.birdBinary = bin
	before := readAdaptiveFile(t, env.confPath)
	cases := []struct {
		list, form, source, copy, body, signature, want string
	}{
		{
			list: "/policies?tab=functions", form: "/policies/functions/new", source: "pick", copy: "pick_copy",
			body: "  seen = a;\n  return true;", signature: "(int a; prefix p) -> bool\nint seen;",
			want: "function pick_copy(int a; prefix p) -> bool\nint seen; {\n  seen = a;\n  return true;\n}\n\nfunction pick(",
		},
		{
			list: "/policies", form: "/policies/new", source: "orphan_export", copy: "orphan_export_copy",
			body: "  if pick(1, net) then accept;\n  reject;",
			want: "filter orphan_export_copy {\n  if pick(1, net) then accept;\n  reject;\n}\n\nfilter orphan_export {",
		},
	}
	for _, tc := range cases {
		path := tc.form + "?clone=" + tc.source
		list := env.do(t, http.MethodGet, tc.list, nil).Body.String()
		if !strings.Contains(list, `href="`+path+`"`) {
			t.Fatalf("list is missing the clone action %s", path)
		}
		rec := env.do(t, http.MethodGet, path, nil)
		page := rec.Body.String()
		for _, want := range []string{"Clone " + tc.source, tc.body + "\n}</textarea>"} {
			if rec.Code != http.StatusOK || !strings.Contains(page, want) {
				t.Fatalf("clone form %s lacks %q: code=%d", path, want, rec.Code)
			}
		}
		if tc.signature != "" && !strings.Contains(page, strings.ReplaceAll(tc.signature, ">", "&gt;")+" {\n") {
			t.Fatal("clone form lost the function's multiline signature")
		}
		block := configmap.FilterBlockText(tc.copy, tc.body)
		if tc.signature != "" {
			block = configmap.FunctionBlockText(tc.copy, tc.signature, tc.body)
		}
		form := url.Values{
			"clone": {tc.source}, "block": {block},
			"draftView": {shownDraftView(t, env, path)},
		}
		rec = env.do(t, http.MethodPost, tc.form, form)
		assertSeeOther(t, rec, "stage a clone")
		assertAdaptiveCandidateFile(t, env, storedDraft(t, env).Changes, "bird.conf", tc.want)
	}
	draft := storedDraft(t, env)
	if len(draft.Changes.Policies) != 1 || draft.Changes.Policies[0].Kind != configmap.ChangeCreate ||
		len(draft.Changes.Functions) != 1 || draft.Changes.Functions[0].Kind != configmap.ChangeCreate {
		t.Fatalf("staged %+v, want two creates", draft.Changes)
	}
	if got := readAdaptiveFile(t, env.confPath); got != before {
		t.Fatal("staging clones wrote the config file")
	}
}

func TestAdaptiveFilterCloneDoesNotWriteOnOpenOrReuseOriginalName(t *testing.T) {
	env := policyEnv(t)
	path := "/policies/new?clone=orphan_export"
	rec := env.do(t, http.MethodGet, path, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("open clone: status %d", rec.Code)
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("opening a clone stored a draft (found=%v, err=%v)", ok, err)
	}
	rec = env.do(t, http.MethodPost, "/policies/new", url.Values{
		"clone": {"orphan_export"}, "block": {"filter orphan_export {\n  reject;\n}"},
		"draftView": {shownDraftView(t, env, path)},
	})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "The config updater refuses this change") {
		t.Errorf("using the original name did not show a refusal: code=%d", rec.Code)
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Errorf("a refused clone stored a draft (found=%v, err=%v)", ok, err)
	}
}

func TestAdaptivePendingFunctionCloneCanBeEditedButKeepsItsSource(t *testing.T) {
	env := functionEnv(t)
	cloneURL := "/policies/functions/new?clone=unused"
	assertSeeOther(t, env.do(t, http.MethodPost, "/policies/functions/new", url.Values{
		"clone": {"unused"}, "block": {"function unused_copy() -> bool {\n  return true;\n}"},
		"draftView": {shownDraftView(t, env, cloneURL)},
	}), "stage a clone")
	path := "/policies/functions/unused_copy/edit"
	page := env.do(t, http.MethodGet, path, nil).Body.String()
	if !strings.Contains(page, ">function unused_copy() -&gt; bool {\n  return true;\n}</pre>") {
		t.Fatal("the reopened draft does not display the cloned declaration")
	}
	assertSeeOther(t, postAdaptiveForm(t, env, path, url.Values{
		"block": {"function unused_copy() -> bool {\n  return false;\n}"},
	}), "amend a clone")
	delete := deleteStagedFunction(t, env, "unused")
	assertSeeOther(t, delete, "refuse removal of a pending clone source")
	if !strings.Contains(flashOf(delete), "apply the clone before removing its source") {
		t.Errorf("unexpected removal outcome: %s", flashOf(delete))
	}
	draft := storedDraft(t, env)
	if len(draft.Changes.Functions) != 1 || draft.Changes.Functions[0].CloneFrom != "unused" ||
		*draft.Changes.Functions[0].Body != "  return false;" {
		t.Fatalf("expected the amended clone alone, got %+v", draft.Changes.Functions)
	}
}

func TestAdaptiveListsHideCloneInReadOnlyMode(t *testing.T) {
	env := functionEnv(t)
	env.srv.readOnly = true
	for _, path := range []string{"/policies", "/policies?tab=functions"} {
		if page := env.do(t, http.MethodGet, path, nil).Body.String(); strings.Contains(page, "?clone=") {
			t.Errorf("read-only list %s offers cloning", path)
		}
	}
}
