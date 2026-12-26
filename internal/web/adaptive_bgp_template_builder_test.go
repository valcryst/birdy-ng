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
		`data-bgp-template-builder`, `value="ok_v4"`, `value="filter verizon_in"`, `>EDGE_TAG</span>`, `label="takes_asn(int asn)"`,
		`name="mode" value="builder" data-mode-radio checked`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("new template page lacks %q", want)
		}
	}
	for _, unwanted := range []string{`>takes_asn()</option>`, `value="terminal_v4"`} {
		if strings.Contains(page, unwanted) {
			t.Errorf("new template page offers %q, which is not callable as a condition", unwanted)
		}
	}
	if got := regexp.MustCompile(`data-channel-declare[^>]*checked`).FindString(page); got != "" {
		t.Errorf("a channel is ticked before the operator chose it: %s", got)
	}
}

func TestBGPTemplateBuilderGroupsSessionControls(t *testing.T) {
	env := builderEnv(t)
	for _, path := range []string{"/peers/templates/new", "/peers/templates/verizon/edit"} {
		t.Run(path, func(t *testing.T) {
			page := env.do(t, "GET", path, nil).Body.String()
			start := strings.Index(page, ">Session</span></div>")
			if start == -1 {
				t.Fatal("missing Session section")
			}
			session, _, _ := strings.Cut(page[start:], "</section>")
			for _, name := range []string{"localAS", "multihop", "role", "requireRoles", "enforceFirstAS", "deterministicMed", "gracefulRestart", "holdTime", "keepaliveTime", "passive", "bfd", "rrClient", "ttlSecurity"} {
				if !strings.Contains(session, `name="`+name+`"`) {
					t.Errorf("Session lacks %s", name)
				}
			}
			if count := strings.Count(session, `type="checkbox"`); count != 4 {
				t.Errorf("Session has %d checkboxes, want 4", count)
			}
			if strings.Contains(page, "Transport &amp; timers") {
				t.Error("Session options are still split into two sections")
			}
		})
	}
}

func TestBGPTemplateBuilderSeedsEditAndLeavesCloneSeparate(t *testing.T) {
	env := builderEnv(t)
	page := env.do(t, "GET", "/peers/templates/verizon/edit", nil).Body.String()
	for _, want := range []string{
		`data-preview-url="/peers/templates/verizon/edit/preview"`, `name="mode" value="builder" data-mode-radio checked`,
		`id="localAS" name="localAS" class="mono" inputmode="text" value="65547"`,
		`id="multihop" name="multihop" class="mono" inputmode="numeric" value="2"`,
		`value="filter verizon_in"`, `value="none" selected`,
		`name="ipv4_remove" value="1" data-channel-remove`,
		`> Remove the ipv4 channel</label>`, `>ipv4 import</label>`, `>ipv4 export</label>`,
		`>Keep filtered ipv4 routes</label>`, `>ipv4 next hop self</label>`,
		`>ipv4 import limit</label>`, `>When exceeded</label>`,
		`data-section="channel-ipv4" data-channel-card="ipv4"`,
		`data-section="channel-ipv6" data-channel-card="ipv6"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("edit page lacks %q", want)
		}
	}
	if strings.Contains(page, `name="ipv4_channel"`) {
		t.Error("an existing channel still offers declare instead of explicit removal")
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
