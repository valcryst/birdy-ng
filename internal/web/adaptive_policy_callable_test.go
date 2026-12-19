package web

import (
	"net/url"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

// The callable option swaps the staged object and nothing else: without it the same
// form still stages filters, and with it the rendered rules arrive as functions.
func TestAdaptivePolicyBuilderStagesCallableFunctionsOnlyWhenAsked(t *testing.T) {
	form := func(v adaptivePolicyBuilderView, callable bool) url.Values {
		values := url.Values{
			"direction": {"import"}, "name": {"CUST_IN"}, "file": {v.File}, "familyV4": {"on"}, "familyV6": {"on"},
			"acceptOnlyV4": {"ALLOW_V4"}, "acceptOnlyV6": {"ALLOW_V6"}, "acceptBlackhole": {"on"}, "minLenV4": {"8"}, "maxLenV4": {"24"},
			"addCommunity": {"64500:100"},
		}
		if callable {
			values.Set("callable", "on")
		}
		return values
	}

	v, _ := newAdaptivePolicyBuilderTest(t, configmap.Draft{})
	plain, err := v.structuredPolicyDraft(form(v, false))
	if err != nil {
		t.Fatalf("structuredPolicyDraft: %v (errs %v)", err, v.Errs)
	}
	if len(plain.Policies) != 2 || len(plain.Functions) != 0 {
		t.Fatalf("default draft = %d filters, %d functions, want two filters", len(plain.Policies), len(plain.Functions))
	}

	v, _ = newAdaptivePolicyBuilderTest(t, configmap.Draft{})
	callable, err := v.structuredPolicyDraft(form(v, true))
	if err != nil {
		t.Fatalf("structuredPolicyDraft: %v (errs %v)", err, v.Errs)
	}
	if len(callable.Policies) != 0 || len(callable.Functions) != 2 {
		t.Fatalf("callable draft = %d filters, %d functions, want two functions", len(callable.Policies), len(callable.Functions))
	}
	function := callable.Functions[0]
	if function.Name != "CUST_IN_v4" || function.Kind != configmap.ChangeCreate || function.File != v.File || *function.Signature != "() -> bool" {
		t.Errorf("staged function = %+v, want a create of CUST_IN_v4 with () -> bool", function)
	}
	for _, want := range []string{
		"if ! (net ~ ALLOW_V4) then return false;",
		"dest = RTD_BLACKHOLE;\n\t\treturn true;",
		"bgp_community.add((64500, 100));\n\treturn true;",
	} {
		if !strings.Contains(*function.Body, want) {
			t.Errorf("function body lacks %q:\n%s", want, *function.Body)
		}
	}
	if !strings.Contains(v.Preview, "function CUST_IN_v4() -> bool {") || strings.Contains(v.Preview, "filter ") ||
		strings.Contains(v.Preview, "# birdy-channel:") || strings.Contains(*function.Body, "# birdy-channel:") {
		t.Errorf("preview does not show the functions:\n%s", v.Preview)
	}
}

// A function and a filter share BIRD's one symbol namespace, so a pending or existing
// function claims the name the derived block would take.
func TestAdaptivePolicyBuilderRefusesANameAFunctionHolds(t *testing.T) {
	pending := configmap.Draft{Functions: []configmap.FunctionDraft{{Name: "LAB_v4", Kind: configmap.ChangeCreate}}}
	v, _ := newAdaptivePolicyBuilderTest(t, pending)
	_, err := v.structuredPolicyDraft(url.Values{
		"direction": {"import"}, "name": {"LAB"}, "file": {v.File}, "familyV4": {"on"}, "maxAsPathLen": {"64"}, "callable": {"on"},
	})
	if err == nil || v.Errs["name"] != "A pending draft already changes a function LAB_v4." {
		t.Fatalf("name error = %q (err %v), want the pending function named", v.Errs["name"], err)
	}
}

func TestAdaptivePolicyBuilderStagesCallableFunctionsThroughTheSavePath(t *testing.T) {
	env := policyEnv(t)
	page := env.do(t, "GET", "/policies/new", nil).Body.String()
	if control := adaptiveBuilderControlTag(page, "callable"); control == "" || strings.Contains(control, "checked") {
		t.Fatalf("the callable option is missing or on by default: %q", control)
	}
	rec := postAdaptiveForm(t, env, "/policies/new?direction=import", url.Values{
		"policyBuilder": {"1"}, "direction": {"import"}, "name": {"LAB"}, "file": {peerFile(env)},
		"familyV4": {"on"}, "maxAsPathLen": {"64"}, "callable": {"on"},
	})
	assertSeeOther(t, rec, "stage callable functions")
	if got := rec.Header().Get("Location"); got != "/policies?tab=functions" {
		t.Fatalf("redirect = %q, want the Functions tab", got)
	}
	changes := storedDraft(t, env).Changes
	if len(changes.Functions) != 1 || changes.Functions[0].Name != "LAB_v4" || len(changes.Policies) != 0 {
		t.Fatalf("staged changes = %+v, want the one function LAB_v4 and no filter", changes)
	}
}
