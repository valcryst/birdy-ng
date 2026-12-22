package web

import (
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const adaptivePolicyEditHandWrittenConf = `router id 10.99.0.1;
filter edge_in {
	# keep documentation space out
	if net = 192.0.2.0/24 || net = 198.51.100.0/24 then reject; /* trailing note */
	# local pref for the rest
	if bgp_path.len > 64 then reject; else bgp_local_pref = 200;
	accept;
}
function edge_check() -> bool
{
	# own space is never valid
	if net = 192.0.2.0/24 then return false;
	return true;
}
include "bgp.d/*.conf";
cli "/run/birdy/bird.ctl";
`

type adaptivePolicyEditCase struct {
	name     string
	block    string
	editPath string
	create   string
	createIn url.Values
	marker   string
	callable bool
}

func adaptivePolicyEditCases(file string) []adaptivePolicyEditCase {
	functionForm := url.Values{
		"editMode": {"rules"}, "name": {"EDIT_FN_v4"}, "file": {file},
		"signature": {"() -> bool"}, "functionBody": {"if bgp_path.len > 64 then return false;\nreturn true;"},
	}
	return []adaptivePolicyEditCase{
		{name: "import filter", block: "EDIT_IN", editPath: "/policies/EDIT_IN/edit", create: adaptiveFilterNewPath,
			createIn: url.Values{"name": {"EDIT_IN"}, "file": {file}}, marker: "bgp_path.len > 50"},
		{name: "export filter", block: "EDIT_OUT", editPath: "/policies/EDIT_OUT/edit", create: adaptiveFilterNewPath,
			createIn: url.Values{"name": {"EDIT_OUT"}, "file": {file}}, marker: "bgp_community.add((65000, 2))"},
		{name: "function", block: "EDIT_FN_v4", editPath: "/policies/functions/EDIT_FN_v4/edit", create: functionBuilderPath,
			createIn: functionForm, marker: "bgp_path.len > 50", callable: true},
	}
}

func stageAdaptivePolicyEditCases(t *testing.T, env *testEnv, cases []adaptivePolicyEditCase) {
	t.Helper()
	for _, tc := range cases {
		form := tc.createIn
		if !tc.callable {
			form = tc.editForm(t, env, false)
			form.Del("policyBuilder")
			form.Set("name", tc.createIn.Get("name"))
			form.Set("file", tc.createIn.Get("file"))
		}
		rec := postAdaptiveForm(t, env, tc.create, form)
		assertSeeOther(t, rec, "stage "+tc.name)
	}
}

func cloneAdaptivePolicyEditForm(form url.Values) url.Values {
	next := url.Values{}
	for name, values := range form {
		next[name] = append([]string(nil), values...)
	}
	return next
}

func assertAdaptivePolicyEditBuilder(t *testing.T, env *testEnv, tc adaptivePolicyEditCase) {
	t.Helper()
	rec := env.do(t, "GET", tc.editPath, nil)
	if rec.Code != http.StatusOK {
		t.Errorf("%s edit page answered %d", tc.name, rec.Code)
		return
	}
	page := rec.Body.String()
	mode, field := "chain", "filter_default_action"
	if tc.callable {
		mode, field = "rules", "functionBody"
	}
	for _, want := range []string{`name="editMode" value="` + mode + `"`, `name="policyBuilder"`, `name="` + field + `"`} {
		if !strings.Contains(page, want) {
			t.Errorf("%s edit page lacks %q", tc.name, want)
		}
	}
	if tc.callable && strings.Contains(page, `name="maxAsPathLen"`) {
		t.Error("function EDIT still offers filter preset controls")
	}
}

func (tc adaptivePolicyEditCase) editForm(t *testing.T, env *testEnv, changed bool) url.Values {
	t.Helper()
	if tc.callable {
		v, err := env.srv.adaptiveFunctionForm(tc.block, "")
		if err != nil {
			t.Fatal(err)
		}
		form := functionEditFormFromPage(t, env, tc.editPath, v.Body)
		if changed {
			form.Set("functionBody", strings.Replace(v.Body, "bgp_path.len > 64", tc.marker, 1))
		}
		return form
	}
	form := url.Values{"policyBuilder": {"1"}, "editMode": {"chain"}, "filter_default_action": {"accept"}}
	if tc.name == "import filter" {
		limit := "64"
		if changed {
			limit = "50"
		}
		form.Set("filter_rule_0_action", "reject")
		form.Set("filter_rule_0_message", `"AS path too long"`)
		form.Set("filter_rule_0_cond_0_kind", "path-length")
		form.Set("filter_rule_0_cond_0_op", ">")
		form.Set("filter_rule_0_cond_0_text", limit)
	} else {
		community := "(65000, 1)"
		if changed {
			community = "(65000, 2)"
		}
		form.Set("filter_default_act_0_kind", "add-standard-community")
		form.Set("filter_default_act_0_text", community)
	}
	return form
}

func applyAndConfirmAdaptiveDraft(t *testing.T, env *testEnv) {
	t.Helper()
	if rec := env.do(t, "POST", "/apply", nil); rec.Code != 303 {
		t.Fatalf("apply: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := env.do(t, "POST", "/apply/confirm", nil); rec.Code != 303 {
		t.Fatalf("confirm: code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func discardAdaptiveDraft(t *testing.T, env *testEnv) {
	t.Helper()
	view := shownDraftView(t, env, "/changes")
	if rec := env.do(t, "POST", "/changes/draft/discard", url.Values{"draftView": {view}}); rec.Code != 303 {
		t.Fatalf("discard: code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestAdaptivePolicyEditOpensPendingBuilderBlocks(t *testing.T) {
	env := policyEnv(t)
	cases := adaptivePolicyEditCases(peerFile(env))
	stageAdaptivePolicyEditCases(t, env, cases)

	for _, tc := range cases {
		assertAdaptivePolicyEditBuilder(t, env, tc)
		if page := env.do(t, "GET", tc.editPath, nil).Body.String(); !strings.Contains(page, "pending new") {
			t.Errorf("%s edit page does not say the block is a pending create", tc.name)
		}
	}

	tc := cases[0]
	form := tc.editForm(t, env, true)
	assertSeeOther(t, postAdaptiveForm(t, env, tc.editPath, form), "amend a pending filter")
	changes := storedDraft(t, env).Changes
	for _, change := range changes.Policies {
		if change.Name == tc.block {
			if change.Kind != configmap.ChangeCreate || change.File != peerFile(env) || change.Structured ||
				change.Body == nil || !strings.Contains(*change.Body, tc.marker) {
				t.Fatalf("amended filter = %+v, want the original create with the new body", change)
			}
			return
		}
	}
	t.Fatal("draft no longer creates the edited filter")
}

func TestAdaptivePolicyEditOpensBuilderBlocksAfterApply(t *testing.T) {
	env := policyEnv(t)
	cases := adaptivePolicyEditCases(peerFile(env))
	stageAdaptivePolicyEditCases(t, env, cases)

	applyAndConfirmAdaptiveDraft(t, env)
	written := readAdaptiveFile(t, peerFile(env))
	for _, tc := range cases {
		if !regexp.MustCompile(`(?:filter|function) ` + tc.block + `\b`).MatchString(written) {
			t.Fatalf("the apply did not write %s:\n%s", tc.block, written)
		}
		assertAdaptivePolicyEditBuilder(t, env, tc)
		if page := env.do(t, "GET", tc.editPath, nil).Body.String(); strings.Contains(page, "pending new") {
			t.Errorf("%s edit page still calls the applied block a pending create", tc.name)
		}
	}
}

func TestAdaptivePolicyEditUnchangedBuilderRewritesNothing(t *testing.T) {
	env := policyEnv(t)
	cases := adaptivePolicyEditCases(peerFile(env))
	stageAdaptivePolicyEditCases(t, env, cases)
	applyAndConfirmAdaptiveDraft(t, env)
	written := readAdaptiveFile(t, peerFile(env))
	info, err := os.Stat(peerFile(env))
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range cases {
		form := tc.editForm(t, env, false)
		rec := postAdaptiveForm(t, env, tc.editPath, form)
		assertSeeOther(t, rec, "save the unchanged "+tc.name)
		if flash := flashOf(rec); !strings.Contains(flash, "The form changed nothing on "+tc.block+"; nothing was saved.") {
			t.Errorf("%s flash = %q, want the unchanged refusal", tc.name, flash)
		}
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Errorf("unchanged saves left a draft (found=%v, err=%v)", ok, err)
	}
	after, err := os.Stat(peerFile(env))
	if err != nil {
		t.Fatal(err)
	}
	if readAdaptiveFile(t, peerFile(env)) != written || !after.ModTime().Equal(info.ModTime()) {
		t.Error("an unchanged save rewrote the config file")
	}
}

func TestAdaptivePolicyEditStagesOnlyTheSelectedBody(t *testing.T) {
	env := policyEnv(t)
	cases := adaptivePolicyEditCases(peerFile(env))
	stageAdaptivePolicyEditCases(t, env, cases)
	applyAndConfirmAdaptiveDraft(t, env)
	written := readAdaptiveFile(t, peerFile(env))

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			form := tc.editForm(t, env, true)
			rec := postAdaptiveForm(t, env, tc.editPath, form)
			assertSeeOther(t, rec, "save the changed "+tc.name)
			if flash := flashOf(rec); !strings.Contains(flash, "Staged a change to "+tc.block+" (draft revision ") {
				t.Fatalf("flash = %q, want the staged change", flash)
			}
			changes := storedDraft(t, env).Changes
			var body *string
			switch {
			case tc.callable && len(changes.Functions) == 1 && len(changes.Policies) == 0:
				change := changes.Functions[0]
				if change.Name != tc.block || change.Kind != configmap.ChangeUpdate || change.Signature != nil {
					t.Fatalf("staged function = %+v, want a body-only update of %s", change, tc.block)
				}
				body = change.Body
			case !tc.callable && len(changes.Policies) == 1 && len(changes.Functions) == 0:
				change := changes.Policies[0]
				if change.Name != tc.block || change.Kind != configmap.ChangeUpdate {
					t.Fatalf("staged filter = %+v, want an update of %s", change, tc.block)
				}
				body = change.Body
			default:
				t.Fatalf("staged changes = %+v, want only %s", changes, tc.block)
			}
			if body == nil || !strings.Contains(*body, tc.marker) {
				t.Errorf("staged body = %v, want it to hold %q", body, tc.marker)
			}
			if got := readAdaptiveFile(t, peerFile(env)); got != written {
				t.Error("staging wrote the config file")
			}
			assertAdaptiveCandidateFile(t, env, changes, "bgp.d/verizon.conf", tc.marker)
			discardAdaptiveDraft(t, env)
		})
	}
}

func functionEditFormFromPage(t *testing.T, env *testEnv, path, body string) url.Values {
	t.Helper()
	page := env.do(t, "GET", path, nil).Body.String()
	digest := regexp.MustCompile(`name="functionDigest" value="([^"]*)"`).FindStringSubmatch(page)
	if digest == nil {
		t.Fatalf("the page offers no function builder:\n%s", page)
	}
	return url.Values{"policyBuilder": {"1"}, "editMode": {"rules"},
		"functionDigest": {digest[1]}, "functionBody": {body}, "draftView": {shownDraftView(t, env, path)}}
}

func policyEditPreview(t *testing.T, env *testEnv, path string, form url.Values) previewResp {
	t.Helper()
	rec := env.do(t, "POST", path+"/preview", form)
	var response previewResp
	if err := json.Unmarshal(rec.Body.Bytes(), &response); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("preview: code=%d, response=%s, error=%v", rec.Code, rec.Body.String(), err)
	}
	return response
}

func TestAdaptivePolicyEditPreviewsOnlyTheSelectedBlock(t *testing.T) {
	env := policyEnv(t)
	cases := adaptivePolicyEditCases(peerFile(env))
	stageAdaptivePolicyEditCases(t, env, cases)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			form := tc.editForm(t, env, true)
			form.Set("draftView", shownDraftView(t, env, tc.editPath))
			res := policyEditPreview(t, env, tc.editPath, form)
			if res.Err != "" || !strings.Contains(res.Preview, tc.block) || !strings.Contains(res.Preview, tc.marker) {
				t.Fatalf("preview = %+v, want %s with %q", res, tc.block, tc.marker)
			}
			form.Set("draftView", "stale")
			if res := policyEditPreview(t, env, tc.editPath, form); res.Err != staleDraftViewRefusal || res.Preview != "" {
				t.Fatalf("preview = %+v, want a stale draft refusal", res)
			}
		})
	}
}

func TestAdaptivePolicyEditRejectsBodyOutsideFunction(t *testing.T) {
	env := functionEnv(t)
	const path = "/policies/functions/pick/edit"
	form := functionEditFormFromPage(t, env, path, "return true; } function other() -> bool { return false;")
	if res := policyEditPreview(t, env, path, form); res.Err == "" || res.Preview != "" {
		t.Fatalf("preview = %+v, want a refusal", res)
	}
	if rec := env.do(t, "POST", path, form); rec.Code != http.StatusOK {
		t.Fatalf("save: code=%d, want the form back", rec.Code)
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("invalid rules left a draft (found=%v, err=%v)", ok, err)
	}
}

func TestAdaptivePolicyEditHandWrittenFunctionKeepsComments(t *testing.T) {
	env := policyEnv(t)
	writeAdaptiveFile(t, env.confPath, adaptivePolicyEditHandWrittenConf)
	adoptValidAdaptiveConfig(t, env)
	for _, tc := range []struct {
		name, path, before, after, gone, want, kept string
	}{
		{"function", "/policies/functions/edge_check/edit", "true", "false", "return true;", "\n\treturn false;", "# own space is never valid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := env.do(t, "GET", tc.path, nil).Body.String()
			if !strings.Contains(page, `name="editMode" value="rules"`) || strings.Contains(page, `name="maxAsPathLen"`) {
				t.Fatalf("the default editor of a hand-written %s is not the rule builder:\n%s", tc.name, page)
			}
			if !strings.Contains(page, tc.kept) {
				t.Errorf("the rule builder hides the comment %q", tc.kept)
			}

			v, err := env.srv.adaptiveFunctionForm("edge_check", "")
			if err != nil {
				t.Fatal(err)
			}
			form := functionEditFormFromPage(t, env, tc.path, v.Body)
			unchanged := postAdaptiveForm(t, env, tc.path, cloneAdaptivePolicyEditForm(form))
			if flash := flashOf(unchanged); !strings.Contains(flash, "nothing was saved") {
				t.Fatalf("unchanged rule form: flash = %q, want nothing saved", flash)
			}
			if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
				t.Fatalf("an unchanged rule form left a draft (found=%v, err=%v)", ok, err)
			}

			form.Set("functionBody", strings.Replace(v.Body, tc.before, tc.after, 1))
			rec := postAdaptiveForm(t, env, tc.path, form)
			assertSeeOther(t, rec, "stage the rule edit of "+tc.name)
			changes := storedDraft(t, env).Changes
			var body string
			if len(changes.Policies)+len(changes.Functions) != 1 {
				t.Fatalf("staged changes = %+v, want exactly the edited block", changes)
			}
			if len(changes.Policies) == 1 {
				body = *changes.Policies[0].Body
			} else {
				body = *changes.Functions[0].Body
			}
			if !strings.Contains(body, tc.kept) || !strings.Contains(body, tc.want) || strings.Contains(body, tc.gone) {
				t.Errorf("staged body lost a comment or missed the edit:\n%s", body)
			}
			discardAdaptiveDraft(t, env)
		})
	}
}

func TestAdaptivePolicyEditHandWrittenRawModeStaysUsable(t *testing.T) {
	env := policyEnv(t)
	writeAdaptiveFile(t, env.confPath, adaptivePolicyEditHandWrittenConf)
	adoptValidAdaptiveConfig(t, env)
	for _, tc := range []struct{ name, path, head string }{
		{"filter", "/policies/edge_in/edit", "filter edge_in {"},
		{"function", "/policies/functions/edge_check/edit", "function edge_check() -&gt; bool"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := env.do(t, "GET", tc.path+"?mode=code", nil).Body.String()
			for _, want := range []string{`<textarea id="block" name="block"`, tc.head, "# keep documentation space out", "/* trailing note */"} {
				if tc.name == "function" && want != tc.head && want != `<textarea id="block" name="block"` {
					want = "# own space is never valid"
				}
				if !strings.Contains(page, want) {
					t.Errorf("the raw %s editor lacks %q", tc.name, want)
				}
			}
			if strings.Contains(page, `data-function-rules=`) {
				t.Errorf("the raw %s editor still shows rule fields", tc.name)
			}

			block := html.UnescapeString(regexp.MustCompile(`(?s)<textarea id="block" name="block"[^>]*>(.*?)</textarea>`).FindStringSubmatch(page)[1])
			block = strings.Replace(block, "accept;", "accept; # raw edit", 1)
			block = strings.Replace(block, "return true;", "return true; # raw edit", 1)
			rec := postAdaptiveForm(t, env, tc.path, url.Values{"block": {block}})
			assertSeeOther(t, rec, "stage the raw edit of "+tc.name)
			changes := storedDraft(t, env).Changes
			if len(changes.Policies)+len(changes.Functions) != 1 {
				t.Fatalf("staged changes = %+v, want exactly the edited block", changes)
			}
			discardAdaptiveDraft(t, env)
		})
	}
}
