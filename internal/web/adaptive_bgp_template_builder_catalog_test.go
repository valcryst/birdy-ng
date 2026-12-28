package web

import (
	"encoding/json"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

const bgpTemplateAmbiguousFixture = `router id 192.0.2.1;
define EDGE_TAG = (64496, 7, 42);
define EDGE_TAG = (64496, 7, 43);
define SOLO_TAG = (64496, 7);
function twin_fn() -> bool { return true; }
function twin_fn() -> bool { return false; }
function shared() -> bool { return true; }
filter shared { accept; }
filter twin { accept; }
filter twin { reject; }
filter solo { accept; }
`

func TestBGPTemplateBuilderCatalogLeavesOutAmbiguousNames(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(root+"/bird.conf", []byte(bgpTemplateAmbiguousFixture), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog := newBGPTemplateCatalog(birdcfg.ParseConfigTree(root, "/bird.conf").Files)
	var offered []string
	for _, function := range catalog.Functions {
		offered = append(offered, "fn:"+function.Name)
	}
	for _, filter := range catalog.Filters {
		offered = append(offered, "filter:"+filter.Name)
	}
	for _, community := range catalog.Communities {
		offered = append(offered, "tag:"+community.Name)
	}
	if got, want := strings.Join(offered, ","), "filter:solo,tag:SOLO_TAG"; got != want {
		t.Errorf("offered = %q, want %q: a name declared twice, or once as a function and once as a filter, is ambiguous", got, want)
	}
}

func TestBGPTemplateBuilderAcceptsSetLiteralsAndLimitOff(t *testing.T) {
	catalog, entry := bgpTemplateBuilderCatalog(t)
	body, problems := parseBGPTemplateBuilder(builderForm(
		"ipv4_import_limit", "off", "ipv4_receive_limit", "off", "ipv4_export_mode", "none",
		"ipv4_import_mode", "chain", "ipv4_import_default_action", "accept",
		"ipv4_import_rule_0_action", "reject", "ipv4_import_rule_0_cond_0_kind", "expression",
		"ipv4_import_rule_0_cond_0_text", "net ~ [192.0.2.0/24{24,28}]",
		"ipv4_import_rule_1_action", "reject", "ipv4_import_rule_1_cond_0_kind", "expression",
		"ipv4_import_rule_1_cond_0_text", "bgp_path ~ [= 65001 * =]",
		"ipv4_import_rule_2_action", "reject", "ipv4_import_rule_2_cond_0_kind", "expression",
		"ipv4_import_rule_2_cond_0_text", "net ~ [ 10.0.0.0/8+, 198.51.100.0/24{25,26} ]",
	)).body(catalog, entry)
	if len(problems) != 0 {
		t.Fatalf("problems = %v", problems)
	}
	for _, want := range []string{"import limit off;", "receive limit off;", "if (net ~ [192.0.2.0/24{24,28}]) then reject;", "if (bgp_path ~ [= 65001 * =]) then reject;"} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	assertBirdParsesTemplate(t, entry, body)
}

func TestBGPTemplateBuilderRefusesBracesOutsideASetLiteral(t *testing.T) {
	catalog, entry := bgpTemplateBuilderCatalog(t)
	for _, expression := range []string{"true } then accept; if { true", "net ~ [192.0.2.0/24{24,28]", "net ~ [ 10.0.0.0/8 ; ]", "{ true }", "net ~ [10.0.0.0/8]] "} {
		_, problems := parseBGPTemplateBuilder(builderForm(
			"ipv4_import_mode", "chain", "ipv4_import_default_action", "accept",
			"ipv4_import_rule_0_action", "reject",
			"ipv4_import_rule_0_cond_0_kind", "expression", "ipv4_import_rule_0_cond_0_text", expression,
		)).body(catalog, entry)
		if _, refused := problems.byField()["ipv4_import_chain_box"]; !refused {
			t.Errorf("expression %q was accepted", expression)
		}
	}
	// The page hides the action of an off limit, so a value it still holds is dropped.
	body, problems := parseBGPTemplateBuilder(builderForm("ipv4_import_limit", "off", "ipv4_import_limit_action", "warn")).body(catalog, entry)
	if len(problems) != 0 || body != "  ipv4 {\n    import limit off;\n  };" {
		t.Errorf("body = %q, problems = %v, want the off limit without an action", body, problems)
	}
}

func TestBGPTemplateBuilderWritesAnEmptyTemplateAndLongPrepends(t *testing.T) {
	catalog, entry := bgpTemplateBuilderCatalog(t)
	body, problems := parseBGPTemplateBuilder(builderForm()).body(catalog, entry)
	if body != "" || len(problems) != 0 {
		t.Fatalf("empty form = (%q, %v), want an empty valid body", body, problems)
	}
	assertBirdParsesTemplate(t, entry, body)

	export := func(count string) (string, builderProblems) {
		return parseBGPTemplateBuilder(builderForm(
			"ipv4_import_mode", "none", "ipv4_export_mode", "chain",
			"ipv4_export_default_action", "reject",
			"ipv4_export_rule_0_action", "accept",
			"ipv4_export_rule_0_cond_0_kind", "function", "ipv4_export_rule_0_cond_0_text", "ok_v4",
			"ipv4_export_rule_0_act_0_kind", "prepend", "ipv4_export_rule_0_act_0_text", "65001",
			"ipv4_export_rule_0_act_0_number", count,
		)).body(catalog, entry)
	}
	for count, wantCount := range map[string]int{"20": 20, "256": 256} {
		generated, problems := export(count)
		if len(problems) != 0 || strings.Count(generated, "bgp_path.prepend(65001);") != wantCount {
			t.Fatalf("prepend %s: problems=%v", count, problems)
		}
		assertBirdParsesTemplate(t, entry, generated)
	}
	if _, problems := export("99999999"); problems.byField()["ipv4_export_chain_box"] == "" {
		t.Error("an expansion beyond the editor budget must be refused")
	}
}

const bgpTemplateOrderFixture = builderPageConf + `
function late_v4() -> bool { return true; }
`

func orderEnv(t *testing.T) *testEnv {
	t.Helper()
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), bgpTemplateOrderFixture)
	adoptValidAdaptiveConfig(t, env)
	return env
}

func TestBGPTemplateBuilderPickerFollowsTheDestinationFile(t *testing.T) {
	env := orderEnv(t)
	page := env.do(t, "GET", "/peers/templates/new", nil).Body.String()
	visible := func(function string) string {
		match := regexp.MustCompile(`value="` + function + `"[^>]*data-visible-in="([^"]*)"`).FindStringSubmatch(page)
		if match == nil {
			t.Fatalf("the page offers no %s with a reading order", function)
		}
		return match[1]
	}
	if got := visible("ok_v4"); got != ",0,1," {
		t.Errorf("ok_v4 visible in %q, want both files", got)
	}
	if got := visible("late_v4"); got != ",0," {
		t.Errorf("late_v4 visible in %q, want only the entry file: it stands below the sessions of the other file", got)
	}

	refused := postAdaptiveForm(t, env, "/peers/templates/new", builderForm(
		"name", "edge_late", "file", peerFile(env),
		"ipv4_import_mode", "chain", "ipv4_import_default_action", "accept",
		"ipv4_import_rule_0_action", "reject",
		"ipv4_import_rule_0_cond_0_kind", "function", "ipv4_import_rule_0_cond_0_text", "late_v4",
	))
	if refused.Code != 200 || !strings.Contains(refused.Body.String(), "late_v4 is declared below the place this template takes") {
		t.Fatalf("code=%d, want the form with the declaration-order refusal", refused.Code)
	}
	assertSeeOther(t, postAdaptiveForm(t, env, "/peers/templates/new", builderForm(
		"name", "edge_late", "file", env.confPath,
		"ipv4_import_mode", "chain", "ipv4_import_default_action", "accept",
		"ipv4_import_rule_0_action", "reject",
		"ipv4_import_rule_0_cond_0_kind", "function", "ipv4_import_rule_0_cond_0_text", "late_v4",
	)), "stage in the entry file")
	writtenCandidateContent(t, env, storedDraft(t, env).Changes, "bird.conf")
}

func TestBGPTemplateBuilderPickerIncludesStagedCreatesAndDropsStagedRemovals(t *testing.T) {
	env := builderEnv(t)
	signature, body := "() -> bool", "  return true;"
	if _, err := localDrafts(t, env).SaveDraft(configmap.Draft{Functions: []configmap.FunctionDraft{
		{Name: "fresh_v4", Kind: configmap.ChangeCreate, File: peerFile(env), Signature: &signature, Body: &body},
		{Name: "ok_v4", Kind: configmap.ChangeDelete},
	}}, adoptedLogicalHash(t, env)); err != nil {
		t.Fatal(err)
	}
	page := env.do(t, "GET", "/peers/templates/new", nil).Body.String()
	if !strings.Contains(page, `value="fresh_v4"`) {
		t.Error("a staged function create is not offered")
	}
	if strings.Contains(page, `value="ok_v4"`) {
		t.Error("a staged function removal is still offered")
	}
}

func TestBGPTemplateBuilderPreviewAndSaveShareTheDestinationFile(t *testing.T) {
	env := builderEnv(t)
	const path = "/peers/templates/new/preview"
	form := builderForm("name", "edge_default", "multihop", "2")
	form.Set("draftView", shownDraftView(t, env, "/peers/templates/new"))
	var resp bgpTemplatePreviewResp
	if err := json.Unmarshal(env.do(t, "POST", path, form).Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.File == "" || resp.Err != "" {
		t.Fatalf("preview = %+v, want the file the block lands in", resp)
	}
	assertSeeOther(t, postAdaptiveForm(t, env, "/peers/templates/new", builderForm("name", "edge_default", "multihop", "2")), "stage without a file")
	if !strings.Contains(writtenCandidateContent(t, env, storedDraft(t, env).Changes, resp.File), "template bgp edge_default {") {
		t.Errorf("the save did not write the block to %s, the file the preview named", resp.File)
	}
}

func TestBGPTemplateBuilderPreviewsReceiveLimit(t *testing.T) {
	env := builderEnv(t)
	form := builderForm("name", "edge_receive", "file", peerFile(env),
		"ipv4_keep_filtered", "on", "ipv4_receive_limit", "1000", "ipv4_receive_limit_action", "warn")
	form.Set("draftView", shownDraftView(t, env, "/peers/templates/new"))
	var resp bgpTemplatePreviewResp
	if err := json.Unmarshal(env.do(t, "POST", "/peers/templates/new/preview", form).Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Err != "" || !strings.Contains(resp.Preview, "    receive limit 1000 action warn;") {
		t.Fatalf("preview = %+v, want the generated receive limit without an error", resp)
	}
}

func TestBGPTemplateBuilderKeepsTheGeneratedCodeWhenBIRDRefuses(t *testing.T) {
	env := builderEnv(t)
	env.srv.birdBinary = failingBirdBinary(t, "bird: syntax error")
	form := builderForm("name", "edge_refused", "multihop", "2")
	form.Set("draftView", shownDraftView(t, env, "/peers/templates/new"))
	var resp bgpTemplatePreviewResp
	if err := json.Unmarshal(env.do(t, "POST", "/peers/templates/new/preview", form).Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resp.Err, "BIRD rejected the config") || resp.Block == nil || *resp.Block != "template bgp edge_refused {\n  multihop 2;\n}" || resp.Preview == "" {
		t.Errorf("preview = %+v, want the BIRD refusal beside the generated code", resp)
	}

	rec := postAdaptiveForm(t, env, "/peers/templates/new", builderForm("name", "edge_refused", "multihop", "2"))
	page := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(page, "BIRD rejected the config") || !strings.Contains(page, "  multihop 2;\n}</textarea>") {
		t.Errorf("code=%d: a BIRD refusal must show the form again with the generated code in the BIRD block", rec.Code)
	}
}

func TestBGPTemplateBuilderBlockEditSurvivesARefusedSave(t *testing.T) {
	env := builderEnv(t)
	env.srv.birdBinary = failingBirdBinary(t, "bird: syntax error")
	rec := postAdaptiveForm(t, env, "/peers/templates/new", builderForm(
		"name", "edge_raw", "multihop", "2", "rawEdited", "1", "block", "template bgp edge_raw {\n  hold time 30;\n}",
	))
	page := rec.Body.String()
	if !strings.Contains(page, "BIRD rejected the config") || !strings.Contains(page, `name="rawEdited" value="1"`) || !strings.Contains(page, "  hold time 30;\n}</textarea>") {
		t.Error("a refused builder save must keep the handwritten source rather than replace it with generated code")
	}
}

func TestBGPTemplateBuilderStagesSetLiteralsAgainstRealBIRD(t *testing.T) {
	bin := os.Getenv("BIRDY_TEST_BIRD_BINARY")
	if bin == "" {
		t.Skip("BIRDY_TEST_BIRD_BINARY names no checker")
	}
	env := builderEnv(t)
	env.srv.birdBinary = bin
	assertSeeOther(t, postAdaptiveForm(t, env, "/peers/templates/new", builderForm(
		"name", "edge_sets", "file", peerFile(env), "ipv4_import_limit", "off",
		"ipv4_import_mode", "chain", "ipv4_import_default_action", "accept",
		"ipv4_import_rule_0_action", "reject",
		"ipv4_import_rule_0_cond_0_kind", "expression",
		"ipv4_import_rule_0_cond_0_text", "net ~ [192.0.2.0/24{24,28}]",
	)), "stage a set literal")
	rec := postAdaptiveForm(t, env, "/peers/templates/new", url.Values{"mode": {builderModeSource}, "block": {"template bgp edge_bad {\n  multihop banana;\n}"}})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "BIRD rejected the config") {
		t.Errorf("code=%d, want real BIRD to refuse invalid code in the BIRD block:\n%s", rec.Code, regexp.MustCompile(`(?s)card-danger.*?</div>`).FindString(rec.Body.String()))
	}
}

func TestBGPTemplateBuilderOffersTheTablesAChannelCanUse(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), "ipv4 table edge4;\nipv6 table edge6;\n"+adaptivePeerConf+"\ntemplate bgp labelled {\n  ipv4 mpls;\n}\nipv4 table late4;\n")
	adoptValidAdaptiveConfig(t, env)
	page := env.do(t, "GET", "/peers/templates/labelled/edit", nil).Body.String()

	options := func(family string) string {
		_, rest, found := strings.Cut(page, `<select id="`+family+`_table"`)
		if !found {
			t.Fatalf("the page has no table menu for %s", family)
		}
		menu, _, _ := strings.Cut(rest, "</select>")
		return menu
	}
	for family, tables := range map[string]struct{ offered, absent []string }{
		"ipv4":      {[]string{"master4", "edge4"}, []string{"master6", "edge6"}},
		"ipv6":      {[]string{"master6", "edge6"}, []string{"master4", "edge4"}},
		"ipv4_mpls": {[]string{"master4", "edge4"}, []string{"edge6"}},
	} {
		menu := options(family)
		for _, name := range tables.offered {
			if !strings.Contains(menu, `value="`+name+`"`) {
				t.Errorf("%s does not offer %s:\n%s", family, name, menu)
			}
		}
		for _, name := range tables.absent {
			if strings.Contains(menu, `value="`+name+`"`) {
				t.Errorf("%s offers %s, a table of another family", family, name)
			}
		}
	}
	if !regexp.MustCompile(`value="late4"[^>]* hidden disabled`).MatchString(options("ipv4")) {
		t.Error("a table declared below the template is selectable, though BIRD has not read it there")
	}
}

func TestBGPTemplateBuilderKeepsATableItCannotFind(t *testing.T) {
	view := bgpTemplateBuilderView{}
	choices := view.tableChoices("ipv4", "gone4")
	if last := choices[len(choices)-1]; last.Value != "gone4" || last.Hidden {
		t.Errorf("choices = %+v, want the selected table kept", choices)
	}
}
