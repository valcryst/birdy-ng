package web

import (
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestNamedFilterCommunityLiteralNotations(t *testing.T) {
	for _, tc := range []struct {
		kind, attribute, colon, comma, tuple string
	}{
		{"standard", "bgp_community", "64500:100", "64500, 100", "(64500, 100)"},
		{"extended", "bgp_ext_community", "rt:64500:100", "rt, 64500, 100", "(rt, 64500, 100)"},
		{"extended", "bgp_ext_community", "rt:192.0.2.1:100", "rt, 192.0.2.1, 100", "(rt, 192.0.2.1, 100)"},
		{"large", "bgp_large_community", "64500:100:200", "64500, 100, 200", "(64500, 100, 200)"},
	} {
		for _, method := range []string{"add", "delete", "filter"} {
			a, ok := filterCommunityKind(chainActionKind(method + "-" + tc.kind + "-community"))
			if !ok {
				t.Fatalf("no %s action for %s", method, tc.kind)
			}
			operand := tc.tuple
			if method == "filter" {
				operand = "[" + operand + "]"
			}
			want := tc.attribute + "." + method + "(" + operand + ");"
			for _, input := range []string{tc.colon, "(" + tc.colon + ")", tc.comma, tc.tuple} {
				if got, problem := a.statement(input); got != want || problem != "" {
					t.Errorf("%s %q = %q (%q), want %q", method, input, got, problem, want)
				}
			}
		}
	}
}

func TestNamedFilterCommunityBIRDExpressionsStayIntact(t *testing.T) {
	for _, tc := range []struct{ kind, attribute, method, operand string }{
		{"add-standard-community", "bgp_community", "add", "(my_as, 3 * 10)"},
		{"add-extended-community", "bgp_ext_community", "add", "(ro, my_as, 3 * 10)"},
		{"filter-large-community", "bgp_large_community", "filter", "[(64500, *, *)]"},
		{"filter-standard-community", "bgp_community", "filter", "export_communities"},
	} {
		a, _ := filterCommunityKind(chainActionKind(tc.kind))
		want := tc.attribute + "." + tc.method + "(" + tc.operand + ");"
		if got, problem := a.statement(tc.operand); got != want || problem != "" {
			t.Errorf("%s = %q (%q), want %q", tc.kind, got, problem, want)
		}
	}
}

func TestAdaptiveNamedFilterCommunityPreviewAndStage(t *testing.T) {
	for _, tc := range []struct{ path, mode string }{{adaptiveFilterNewPath, "new"}, {"/policies/orphan_export/edit", "edit"}} {
		t.Run(tc.mode, func(t *testing.T) {
			env := policyEnv(t)
			if bin := os.Getenv("BIRDY_TEST_BIRD_BINARY"); bin != "" {
				env.srv.birdBinary = bin
			}
			form := url.Values{
				"editMode": {"chain"}, "draftView": {shownDraftView(t, env, tc.path)}, "filter_default_action": {"accept"},
				"filter_default_act_0_kind": {"add-standard-community"}, "filter_default_act_0_text": {"64500:100"},
				"filter_default_act_1_kind": {"delete-extended-community"}, "filter_default_act_1_text": {"rt, 64500, 100"},
				"filter_default_act_2_kind": {"filter-large-community"}, "filter_default_act_2_text": {"(64500:100:200)"},
			}
			if tc.mode == "new" {
				form.Set("name", "edge_communities")
				form.Set("file", peerFile(env))
			} else {
				form.Set("policyBuilder", "1")
			}
			verify := func(code string) {
				t.Helper()
				for _, want := range []string{"bgp_community.add((64500, 100));", "bgp_ext_community.delete((rt, 64500, 100));", "bgp_large_community.filter([(64500, 100, 200)]);", "bgp_community.filter([(64500, 105)]);"} {
					if !strings.Contains(code, want) {
						t.Errorf("missing %q:\n%s", want, code)
					}
				}
			}
			form.Set("filter_default_act_3_kind", "filter-standard-community")
			form.Set("filter_default_act_3_text", "64500:99999")
			if res := policyEditPreview(t, env, tc.path, form); res.Preview != "" || res.Fields["filter_default_act_3_text"] == "" {
				t.Fatalf("preview didn't identify the invalid community field: %+v", res)
			}
			if rec := env.do(t, http.MethodPost, tc.path, form); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `value="64500:99999" aria-invalid="true"`) {
				t.Fatalf("stage didn't mark the field (status %d)", rec.Code)
			}
			form.Set("filter_default_act_3_text", "64500:105")
			res := policyEditPreview(t, env, tc.path, form)
			if res.Err != "" || len(res.Fields) != 0 {
				t.Fatalf("preview rejected valid shorthand: %+v", res)
			}
			verify(res.Preview)
			assertSeeOther(t, env.do(t, http.MethodPost, tc.path, form), "stage the community actions")
			changes := storedDraft(t, env).Changes.Policies
			if len(changes) != 1 || changes[0].Body == nil {
				t.Fatalf("staged policies = %+v", changes)
			}
			verify(*changes[0].Body)
		})
	}
}
