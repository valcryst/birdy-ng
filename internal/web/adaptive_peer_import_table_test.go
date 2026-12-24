package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const adaptivePeerConfImportTable = `template bgp edge {
  local as 64496;
  ipv4 {
    import table on;
    import all;
    export none;
  };
}

protocol bgp AS64497_V4 from edge {
  neighbor 192.0.2.2 as 64497;
  ipv4 {
    import table off;
    next hop self on;
  };
}
`

func TestAdaptivePeerImportTableIsReadOnlyAndSurvivesOtherEdits(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfImportTable)
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", "/peers/AS64497_V4/edit", nil).Body.String()
	for _, want := range []string{
		`<input type="text" id="ipv4_import_table" value="On" disabled>`,
		"Comes from template edge. BIRD keeps the import table a template switched on",
		`<input type="text" id="ipv4_keep_filtered" value="On" disabled>`,
		"The import table is on, so BIRD always keeps filtered routes.",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the form should contain %q", want)
		}
	}

	assertSeeOther(t, postAdaptiveForm(t, env, "/peers/AS64497_V4/edit", url.Values{
		"neighbor": {"192.0.2.2"}, "ipv4_next_hop_self": {"ebgp"}, "ipv4_import_table": {"off"}, "ipv4_keep_filtered": {"off"},
	}), "stage next hop self ebgp")
	content := writtenCandidateContent(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf")
	want := strings.Replace(adaptivePeerConfImportTable, "next hop self on;", "next hop self ebgp;", 1)
	if content != want {
		t.Fatalf("candidate = %s\nwant %s", content, want)
	}

	reopened := env.do(t, "GET", "/peers/AS64497_V4/edit", nil).Body.String()
	if !strings.Contains(reopened, `<input type="text" id="ipv4_import_table" value="On" disabled>`) {
		t.Error("the reopened form should still show the import table on")
	}
}

const adaptivePeerConfTemplateSwitch = `template bgp edge {
  local as 64496;
  ipv4 { import table on; import all; export none; };
}

template bgp plain {
  local as 64496;
  ipv4 { import all; export none; };
}

protocol bgp AS64497_V4 from plain {
  neighbor 192.0.2.2 as 64497;
  ipv4 { import keep filtered off; };
}
`

func TestAdaptivePeerTemplateSwitchRefusesAKeepFilteredOffUnderItsImportTable(t *testing.T) {
	env := localPeerEnv(t)
	env.srv.birdBinary = realBirdBinary(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfTemplateSwitch)
	adoptValidAdaptiveConfig(t, env)

	const path = "/peers/AS64497_V4/edit"
	form := url.Values{"neighbor": {"192.0.2.2"}, "template": {"edge"}, "draftView": {shownDraftView(t, env, path)}}

	preview := decodePreview[previewResp](t, env.do(t, "POST", path+"/preview", form).Body.String())
	if !strings.Contains(preview.Err, "BIRD rejected the config") {
		t.Fatalf("preview error = %q, want the checker's refusal", preview.Err)
	}
	rec := env.do(t, "POST", path, form)

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "BIRD rejected the config") {
		t.Fatalf("save: code=%d, want the checker's refusal on the form", rec.Code)
	}
	if _, stored, err := localDrafts(t, env).CurrentDraft(); err != nil || stored {
		t.Fatalf("CurrentDraft = (_, %v, %v), want no stored draft", stored, err)
	}
}

func TestAdaptivePeerKeepFilteredOffFollowsAPendingTemplateEdit(t *testing.T) {
	env := localPeerEnv(t)
	env.srv.birdBinary = realBirdBinary(t)
	writeAdaptiveFile(t, peerFile(env), strings.Replace(adaptivePeerConfTemplateSwitch,
		"from plain {\n  neighbor 192.0.2.2 as 64497;\n  ipv4 { import keep filtered off; };",
		"from edge {\n  neighbor 192.0.2.2 as 64497;\n  ipv4 { import keep filtered on; };", 1))
	adoptValidAdaptiveConfig(t, env)
	saveTestDraft(t, env, localDrafts(t, env), configmap.Draft{BGPTemplates: []configmap.BGPTemplateDraft{{
		Name: "edge", Kind: configmap.ChangeUpdate, Body: "\n  local as 64496;\n  ipv4 { import all; export none; };\n",
	}}})

	assertSeeOther(t, postAdaptiveForm(t, env, "/peers/AS64497_V4/edit", url.Values{
		"neighbor": {"192.0.2.2"}, "ipv4_keep_filtered": {"off"},
	}), "stage keep filtered off beside the pending template edit")

	content := writtenCandidateContent(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf")
	if !strings.Contains(content, "import keep filtered off;") || strings.Contains(content, "import table") {
		t.Errorf("candidate = %s", content)
	}
}
