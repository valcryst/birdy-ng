package web

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

const builderPageConf = `define EDGE_TAG = (64496, 7, 42);

function ok_v4() -> bool { return true; }
function takes_asn(int asn) -> bool { return bgp_path.last = asn; }
function terminal_v4() { reject; }

` + adaptivePeerConf

func builderEnv(t *testing.T) *testEnv {
	t.Helper()
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), builderPageConf)
	adoptValidAdaptiveConfig(t, env)
	return env
}

func TestBGPTemplateBuilderPageOffersConfigObjectsAndSeedsNothing(t *testing.T) {
	env := builderEnv(t)
	page := env.do(t, "GET", "/peers/templates/new", nil).Body.String()
	for _, want := range []string{
		`data-bgp-template-builder`, `value="ok_v4"`, `value="filter verizon_in"`, `<option value="EDGE_TAG" label="(64496, 7, 42)" data-attribute="bgp_large_community"`, `label="takes_asn(int asn)"`,
		`name="mode" value="builder" data-mode-radio checked`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("new template page lacks %q", want)
		}
	}
	for _, unwanted := range []string{`>takes_asn()</option>`, `>terminal_v4()</option>`, `label="terminal_v4(`} {
		if strings.Contains(page, unwanted) {
			t.Errorf("new template page offers %q, which is not callable as a condition", unwanted)
		}
	}
	if got := regexp.MustCompile(`checked data-channel-toggle`).FindString(page); got != "" {
		t.Errorf("a channel is ticked before the operator chose it: %s", got)
	}
}

func TestBGPTemplateBuilderGroupsSessionOptionsLikeAPeer(t *testing.T) {
	env := builderEnv(t)
	for _, path := range []string{"/peers/templates/new", "/peers/templates/verizon/edit"} {
		page := env.do(t, "GET", path, nil).Body.String()
		for _, title := range []string{"Template", "Reachability", "Security", "Timers", "Interface and binding", "Relationship", "Route handling", "ipv4 channel", "ipv6 channel"} {
			_, rest, found := strings.Cut(page, `<span class="card-title">`+title+"</span>")
			if !found {
				t.Fatalf("%s: section %q is missing or out of order", path, title)
			}
			page = rest
		}
		page = env.do(t, "GET", path, nil).Body.String()
		for _, option := range bgpTemplateSessionOptions {
			if !strings.Contains(page, `name="`+option.Input+`"`) {
				t.Errorf("%s lacks %s", path, option.Input)
			}
		}
		if strings.Contains(page, `name="password"`) || strings.Contains(page, `name="description"`) {
			t.Errorf("%s offers an option the template builder does not write", path)
		}
	}
}

func TestBGPTemplateBuilderSeedsEditAndLeavesCloneSeparate(t *testing.T) {
	env := builderEnv(t)
	page := env.do(t, "GET", "/peers/templates/verizon/edit", nil).Body.String()
	for _, want := range []string{
		`data-preview-url="/peers/templates/verizon/edit/preview"`, `name="mode" value="builder" data-mode-radio checked`,
		`id="localAS" name="localAS" class="mono" value="65547"`,
		`id="multihop" name="multihop" class="mono control-number" value="2"`,
		`value="filter verizon_in"`, `value="none" selected`,
		`name="ipv4_channel" value="1" checked data-channel-toggle`,
		`data-section="channel-ipv4" data-channel-panel="ipv4"`,
		`data-section="channel-ipv6" data-channel-panel="ipv6"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("edit page lacks %q", want)
		}
	}
	if strings.Contains(page, `value="verizon_in"`) {
		t.Error("the import filter option does not use the channel option value")
	}
	clone := env.do(t, "GET", "/peers/templates/new?clone=verizon", nil).Body.String()
	if strings.Contains(clone, "data-bgp-template-builder") || !strings.Contains(clone, `<textarea id="block"`) {
		t.Fatal("clone no longer has its separate source editor")
	}
}

func TestBGPBuilderFormsHaveNoStatementCatchAll(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), templateEditFixture)
	adoptValidAdaptiveConfig(t, env)
	for _, path := range []string{"/peers/new", "/peers/AS702_SR3_V4/edit", "/peers/templates/new", "/peers/templates/inherited/edit"} {
		t.Run(path, func(t *testing.T) {
			res := env.do(t, "GET", path, nil)
			page := res.Body.String()
			if res.Code != http.StatusOK || !strings.Contains(page, "BIRD block") {
				t.Fatalf("expected the form with source mode, got HTTP %d", res.Code)
			}
			for _, unwanted := range []string{"Other statements", "Extra statements", "Add template statements", `name="extra"`, `name="ipv4_extra"`, `name="statement_`, ">Declared</"} {
				if strings.Contains(page, unwanted) {
					t.Errorf("form still shows %q", unwanted)
				}
			}
		})
	}
}

func TestBGPTemplateBuilderStagesTheGeneratedBlock(t *testing.T) {
	env := builderEnv(t)
	assertSeeOther(t, postAdaptiveForm(t, env, "/peers/templates/new", builderForm(
		"name", "edge_transit", "file", peerFile(env),
		"role", "customer",
		"ipv4_import_mode", "chain",
		"ipv4_import_rule_0_action", "reject",
		"ipv4_import_rule_0_cond_0_kind", "function", "ipv4_import_rule_0_cond_0_text", "ok_v4",
		"ipv4_import_default_action", "accept",
		"ipv4_export_mode", "filter", "ipv4_export_filter", "verizon_in",
	)), "stage")
	staged := writtenCandidateContent(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf")
	want := "template bgp edge_transit {\n  local role customer;\n  ipv4 {\n    import filter {\n      if (ok_v4()) then reject;\n      accept;\n    };\n    export filter verizon_in;\n  };\n}"
	if !strings.Contains(staged, want) {
		t.Fatalf("candidate lacks the generated block:\n%s", staged)
	}
}

func TestBGPTemplateBuilderStagesOnlyTheActiveMode(t *testing.T) {
	env := builderEnv(t)
	assertSeeOther(t, postAdaptiveForm(t, env, "/peers/templates/new", url.Values{
		"mode": {builderModeSource}, "file": {peerFile(env)}, "name": {"not_the_block"},
		"block": {"template bgp edge_raw {\n  multihop 2;\n}"}, "role": {"not-a-role"},
	}), "stage")
	staged := writtenCandidateContent(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf")
	if !strings.Contains(staged, "template bgp edge_raw {\n  multihop 2;\n}") {
		t.Fatalf("the BIRD block was not staged as typed:\n%s", staged)
	}
}

func TestBGPTemplateBuilderRefusalKeepsTheFormAndStagesNothing(t *testing.T) {
	env := builderEnv(t)
	rec := postAdaptiveForm(t, env, "/peers/templates/new", builderForm(
		"name", "edge_transit", "multihop", "999", "ipv4_import_mode", "chain",
	))
	page := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, want the form again", rec.Code)
	}
	for _, want := range []string{`value="edge_transit"`, `value="999"`, "between 1 and 255", "Default: choose accept or reject.", "Fix the marked fields"} {
		if !strings.Contains(page, want) {
			t.Errorf("refused form lacks %q", want)
		}
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("a refused form left a draft: ok=%v err=%v", ok, err)
	}
}

func TestBGPTemplateBuilderPreviewShowsTheBlockAndItsFile(t *testing.T) {
	env := builderEnv(t)
	const path = "/peers/templates/new/preview"
	view := shownDraftView(t, env, "/peers/templates/new")
	post := func(form url.Values) bgpTemplatePreviewResp {
		t.Helper()
		form.Set("draftView", view)
		var resp bgpTemplatePreviewResp
		if err := json.Unmarshal(env.do(t, "POST", path, form).Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		return resp
	}

	ok := post(builderForm("name", "edge_transit", "file", peerFile(env), "multihop", "2"))
	if !strings.Contains(ok.Preview, "template bgp edge_transit {\n  multihop 2;\n}") || ok.File != "bgp.d/verizon.conf" {
		t.Errorf("preview = %q in %q", ok.Preview, ok.File)
	}
	if ok.Block == nil || *ok.Block != "template bgp edge_transit {\n  multihop 2;\n}" {
		t.Errorf("block = %v, want the generated block the BIRD block mode loads", ok.Block)
	}

	refused := post(builderForm("name", "edge_transit", "multihop", "999"))
	if !strings.Contains(refused.Fields["multihop"], "between 1 and 255") || refused.Preview != "" {
		t.Errorf("refused preview = %+v, want the multihop refusal under its field and no code", refused)
	}
}
