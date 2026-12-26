package web

import (
	"net/url"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const (
	functionBuilderPath = "/policies/functions/new/builder"
	subnavFilters       = `<a href="/policies" class="active" aria-current="page">`
	subnavFunctions     = `<a href="/policies?tab=functions" class="active" aria-current="page">`
)

func callableBuilderForm(file string) url.Values {
	return url.Values{
		"direction": {"import"}, "name": {"CUST_IN"}, "file": {file}, "familyV4": {"on"}, "familyV6": {"on"},
		"acceptOnlyV4": {"ALLOW_V4"}, "acceptOnlyV6": {"ALLOW_V6"}, "acceptBlackhole": {"on"}, "minLenV4": {"8"}, "maxLenV4": {"24"},
		"addCommunity": {"64500:100"},
	}
}

// The same rules render as filters or functions; only the route decides which, so a
// posted "callable" must never flip the filter builder.
func TestAdaptivePolicyBuilderStagesFiltersUnlessTheFunctionRouteAsks(t *testing.T) {
	v, _ := newAdaptivePolicyBuilderTest(t, configmap.Draft{})
	form := callableBuilderForm(v.File)
	form.Set("callable", "on")
	plain, err := v.structuredPolicyDraft(form)
	if err != nil {
		t.Fatalf("structuredPolicyDraft: %v (errs %v)", err, v.Errs)
	}
	if len(plain.Policies) != 2 || len(plain.Functions) != 0 {
		t.Fatalf("draft = %d filters, %d functions, want two filters despite callable=on", len(plain.Policies), len(plain.Functions))
	}

	v, _ = newAdaptivePolicyBuilderTest(t, configmap.Draft{})
	v.Callable = true
	callable, err := v.structuredPolicyDraft(callableBuilderForm(v.File))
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
	for _, callable := range []bool{false, true} {
		v, _ := newAdaptivePolicyBuilderTest(t, pending)
		v.Callable = callable
		_, err := v.structuredPolicyDraft(url.Values{
			"direction": {"import"}, "name": {"LAB"}, "file": {v.File}, "familyV4": {"on"}, "maxAsPathLen": {"64"},
		})
		if err == nil || v.Errs["name"] != "A pending draft already changes a function LAB_v4." {
			t.Fatalf("callable=%t: name error = %q (err %v), want the pending function named", callable, v.Errs["name"], err)
		}
	}
}

func TestAdaptiveFilterBuilderIgnoresAForgedCallableFlag(t *testing.T) {
	env := policyEnv(t)
	page := env.do(t, "GET", "/policies/new", nil).Body.String()
	if control := adaptiveBuilderControlTag(page, "callable"); control != "" {
		t.Errorf("the filter builder still offers a callable control: %q", control)
	}
	if !strings.Contains(page, subnavFilters) {
		t.Error("the filter builder does not mark Filters in the sidebar")
	}

	rec := postAdaptiveForm(t, env, "/policies/new", url.Values{
		"editMode": {"chain"}, "name": {"LAB"}, "file": {peerFile(env)},
		"filter_default_action": {"reject"}, "callable": {"on"}, "familyV4": {"on"}, "familyV6": {"on"},
	})
	assertSeeOther(t, rec, "stage a filter")
	if got := rec.Header().Get("Location"); got != "/policies" {
		t.Errorf("redirect = %q, want the Filters tab", got)
	}
	changes := storedDraft(t, env).Changes
	if len(changes.Policies) != 1 || changes.Policies[0].Name != "LAB" || len(changes.Functions) != 0 {
		t.Fatalf("staged changes = %+v, want the one filter LAB and no function", changes)
	}
}

func TestAdaptiveFunctionFormOffersBothWaysToCreate(t *testing.T) {
	env := policyEnv(t)
	page := env.do(t, "GET", "/policies/functions/new", nil).Body.String()
	for _, want := range []string{`name="signature"`, `name="body"`, `href="` + functionBuilderPath + `"`, subnavFunctions} {
		if !strings.Contains(page, want) {
			t.Errorf("the raw function form lacks %q", want)
		}
	}
	if !strings.Contains(page, "Builder") || !strings.Contains(page, "BIRD block") {
		t.Error("the raw function form does not offer the Builder and BIRD block views")
	}
}

func TestAdaptiveFunctionsPageOpensTheBuilderAndKeepsClone(t *testing.T) {
	env := policyEnv(t)
	page := env.do(t, "GET", "/policies?tab=functions", nil).Body.String()
	if !strings.Contains(page, `href="`+functionBuilderPath+`">`) {
		t.Error("Add function does not open the builder")
	}
	if strings.Contains(page, `href="/policies/functions/new">`) {
		t.Error("Add function still opens the BIRD code form")
	}
}
