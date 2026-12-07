package web

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// familyBoxChecked reports whether the named checkbox in html is checked, so a
// missing box fails here instead of passing as "not checked".
func familyBoxChecked(t *testing.T, html, name string) bool {
	t.Helper()
	m := regexp.MustCompile(`name="` + name + `"([^>]*)>`).FindStringSubmatch(html)
	if m == nil {
		t.Fatalf("no %s checkbox in the form:\n%s", name, html)
	}
	return strings.Contains(m[1], "checked")
}

// policyFormForFamilies is the smallest import form that saves, so a case varies
// only in what it is about.
func policyFormForFamilies(name string, families ...string) url.Values {
	form := url.Values{
		"name": {name}, "direction": {"import"}, "defaultRoute": {"reject"},
		"bogonAsns": {"off"}, "rov": {"off"},
	}
	for _, family := range families {
		form.Set(family, "on")
	}
	return form
}

// Mutation: drop FamiliesBoth from handlePolicyNew and a new policy opens with no
// scope, which the save then refuses.
func TestNewPolicyFormChecksBothFamilies(t *testing.T) {
	env := newTestEnv(t, false)
	body := env.do(t, "GET", "/policies/new", nil).Body.String()
	for _, box := range []string{"familyV4", "familyV6"} {
		if !familyBoxChecked(t, body, box) {
			t.Errorf("a new policy renders for both families, so %s starts checked", box)
		}
	}
}

// Mutation: drop the empty-scope check from previewPolicy and the live preview
// renders both functions for a form that chose neither.
func TestPolicyPreviewRefusesAnEmptyFamilyScope(t *testing.T) {
	env := newTestEnv(t, false)
	withIdentity(t, env)
	preview := decodePreview[previewResp](t, env.do(t, "POST", "/policies/preview", policyFormForFamilies("IMPORT_NONE")).Body.String())
	if preview.Err != "Choose IPv4, IPv6 or both." {
		t.Errorf("preview err = %q, want the missing scope", preview.Err)
	}
	if preview.Preview != "" {
		t.Errorf("a refused preview renders nothing:\n%s", preview.Preview)
	}
}

// Mutation: accept an empty Families in handlePolicySave and "neither box" saves a
// policy the operator never scoped; drop the length-window check in
// Policy.Validate and a v4-scoped policy saves a v6 window nothing reads.
func TestPolicySaveRefusesAnIncompleteFamilyScope(t *testing.T) {
	tests := []struct {
		name string
		form url.Values
		want string
	}{
		{
			name: "neither family checked",
			form: policyFormForFamilies("IMPORT_NONE"),
			want: "Choose IPv4, IPv6 or both.",
		},
		{
			name: "IPv6 window on a v4-scoped policy",
			form: func() url.Values {
				f := policyFormForFamilies("IMPORT_V4", "familyV4")
				f.Set("minLenV6", "32")
				f.Set("maxLenV6", "48")
				return f
			}(),
			want: "IPv6 is switched off for this policy.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newTestEnv(t, false)
			rec := env.do(t, "POST", "/policies/new", tt.form)
			if rec.Code != http.StatusOK {
				t.Fatalf("a refused save re-renders the form: %d", rec.Code)
			}
			if !strings.Contains(rec.Body.String(), tt.want) {
				t.Errorf("the refusal must be visible in the form, want %q:\n%s", tt.want, rec.Body.String())
			}
			if _, err := env.store.GetPolicyByName(tt.form.Get("name")); err == nil {
				t.Error("a refused save must not create the policy")
			}
		})
	}
}
