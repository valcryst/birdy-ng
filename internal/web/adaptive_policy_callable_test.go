package web

import (
	"encoding/json"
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

	rec := postAdaptiveForm(t, env, "/policies/new?direction=import", url.Values{
		"policyBuilder": {"1"}, "direction": {"import"}, "name": {"LAB"}, "file": {peerFile(env)},
		"familyV4": {"on"}, "maxAsPathLen": {"64"}, "callable": {"on"},
	})
	assertSeeOther(t, rec, "stage a filter")
	if got := rec.Header().Get("Location"); got != "/policies" {
		t.Errorf("redirect = %q, want the Filters tab", got)
	}
	changes := storedDraft(t, env).Changes
	if len(changes.Policies) != 1 || changes.Policies[0].Name != "LAB_v4" || len(changes.Functions) != 0 {
		t.Fatalf("staged changes = %+v, want the one filter LAB_v4 and no function", changes)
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
	if !strings.Contains(page, "Builder") || !strings.Contains(page, "BIRD code") {
		t.Error("the raw function form does not offer the Builder and BIRD code views")
	}
}

func TestAdaptiveFunctionBuilderPageSharesTheStructuredFormWithoutACheckbox(t *testing.T) {
	env := policyEnv(t)
	for _, query := range []string{"", "?direction=export", "?direction=import&preset=EXPORT_OWN"} {
		rec := env.do(t, "GET", functionBuilderPath+query, nil)
		if rec.Code != 200 {
			t.Fatalf("builder%s answered %d", query, rec.Code)
		}
		page := rec.Body.String()
		if control := adaptiveBuilderControlTag(page, "callable"); control != "" {
			t.Errorf("builder%s shows a callable checkbox: %q", query, control)
		}
		for _, want := range []string{`name="name"`, `href="/policies/functions/new"`, subnavFunctions, "<h1>New function</h1>", `name="maxAsPathLen"`} {
			if !strings.Contains(page, want) {
				t.Errorf("builder%s lacks %q", query, want)
			}
		}
		for _, banned := range []string{`name="direction"`, `name="announceEverything"`, `name="roleTag"`, "Direction", `class="badge">import`, `class="badge">export`, "New import", "New export", subnavFilters} {
			if strings.Contains(page, banned) {
				t.Errorf("builder%s still shows %q", query, banned)
			}
		}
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

func TestAdaptiveFunctionBuilderStagesOnlyBoolFunctions(t *testing.T) {
	env := policyEnv(t)
	rec := postAdaptiveForm(t, env, functionBuilderPath, url.Values{
		"policyBuilder": {"1"}, "name": {"LAB"}, "file": {peerFile(env)},
		"familyV4": {"on"}, "familyV6": {"on"}, "maxAsPathLen": {"64"},
	})
	assertSeeOther(t, rec, "stage builder functions")
	if got := rec.Header().Get("Location"); got != "/policies?tab=functions" {
		t.Fatalf("redirect = %q, want the Functions tab", got)
	}
	changes := storedDraft(t, env).Changes
	if len(changes.Policies) != 0 || len(changes.Functions) != 2 {
		t.Fatalf("staged changes = %+v, want two functions and no filter", changes)
	}
	for _, function := range changes.Functions {
		if function.Kind != configmap.ChangeCreate || function.Signature == nil || *function.Signature != "() -> bool" {
			t.Errorf("staged function = %+v, want a create with () -> bool", function)
		}
	}
}

// A stale direction in the URL or the post must not select the export rule set.
func TestAdaptiveFunctionBuilderIgnoresAStaleDirection(t *testing.T) {
	env := policyEnv(t)
	rec := postAdaptiveForm(t, env, functionBuilderPath+"?direction=export", url.Values{
		"policyBuilder": {"1"}, "direction": {"export"}, "name": {"LAB"}, "file": {peerFile(env)},
		"familyV4": {"on"}, "announceEverything": {"on"},
	})
	if rec.Code != 200 {
		t.Fatalf("export rule answered %d, want the form back refusing it", rec.Code)
	}
	if draft, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Errorf("a refused form stored a draft: %+v (ok %t, err %v)", draft, ok, err)
	}
	v, _ := newAdaptivePolicyBuilderTest(t, configmap.Draft{})
	v.Callable = true
	if _, err := v.structuredPolicyDraft(url.Values{
		"direction": {"export"}, "name": {"LAB"}, "file": {v.File}, "familyV4": {"on"}, "announceEverything": {"on"},
	}); err == nil || v.Errs["announceEverything"] != "AnnounceEverything is an export setting and has no place in an import policy." {
		t.Errorf("announceEverything error = %q (err %v), want the import rule set to refuse it", v.Errs["announceEverything"], err)
	}
	rec = postAdaptiveForm(t, env, functionBuilderPath+"?direction=export", url.Values{
		"policyBuilder": {"1"}, "direction": {"bogus"}, "name": {"LAB"}, "file": {peerFile(env)},
		"familyV4": {"on"}, "maxAsPathLen": {"64"},
	})
	assertSeeOther(t, rec, "stage a function despite a stale direction")
}

func TestAdaptiveFunctionBuilderRefusesAnEmptyFunction(t *testing.T) {
	env := policyEnv(t)
	rec := postAdaptiveForm(t, env, functionBuilderPath, url.Values{
		"policyBuilder": {"1"}, "name": {"LAB"}, "file": {peerFile(env)}, "familyV4": {"on"},
	})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "An empty policy cannot be saved.") {
		t.Fatalf("empty function answered %d, want the form back with the refusal", rec.Code)
	}
	if draft, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Errorf("a refused form stored a draft: %+v (ok %t, err %v)", draft, ok, err)
	}
}

func TestAdaptiveFunctionBuilderPreviewShowsFunctions(t *testing.T) {
	env := policyEnv(t)
	rec := env.do(t, "POST", functionBuilderPath+"/preview", url.Values{
		"policyBuilder": {"1"}, "name": {"LAB"}, "file": {peerFile(env)}, "familyV4": {"on"}, "maxAsPathLen": {"64"},
	})
	if rec.Code != 200 {
		t.Fatalf("preview answered %d: %s", rec.Code, rec.Body.String())
	}
	var payload previewResp
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("preview is not JSON: %v", err)
	}
	if payload.Err != "" || !strings.Contains(payload.Preview, "function LAB_v4() -> bool {") || strings.Contains(payload.Preview, "filter ") {
		t.Errorf("preview = %+v, want the function and no filter", payload)
	}

	rec = env.do(t, "POST", "/policies/preview", url.Values{
		"policyBuilder": {"1"}, "direction": {"import"}, "name": {"LAB"}, "file": {peerFile(env)}, "familyV4": {"on"}, "maxAsPathLen": {"64"}, "callable": {"on"},
	})
	payload = previewResp{}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("filter preview is not JSON: %v", err)
	}
	if !strings.Contains(payload.Preview, "filter LAB_v4") || strings.Contains(payload.Preview, "function ") {
		t.Errorf("filter preview = %q, want a filter despite callable=on", payload.Preview)
	}
}
