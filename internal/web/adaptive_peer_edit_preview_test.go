package web

import (
	"net/url"
	"strings"
	"testing"
)

func TestAdaptivePeerEditPreviewsAndStagesNewChannelOptionsTogether(t *testing.T) {
	env := localPeerEnv(t)
	const path = "/peers/AS702_SR3_V4/edit"
	form := url.Values{
		"draftView":    {shownDraftView(t, env, path)},
		"neighbor":     {"10.77.3.3"},
		"channel_ipv6": {"on"}, "ipv6_import": {"none"}, "ipv6_export": {"none"},
		"ipv6_import_limit": {"1000"}, "ipv6_keep_filtered": {"on"},
		"password": {"lab-edit-secret"},
	}
	pr := decodePreview[adaptivePeerPreviewResp](t, env.do(t, "POST", path+"/preview", form).Body.String())
	assertNewIPv6PeerBlock(t, pr.previewResp)
	assertNoPeerDraft(t, env, "an edit preview")
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "stage a channel with its options")
	form.Set("draftView", shownDraftView(t, env, path))
	staged := decodePreview[previewResp](t, env.do(t, "POST", path+"/preview", url.Values{
		"draftView": form["draftView"], "neighbor": {"10.77.3.3"},
	}).Body.String())
	assertNewIPv6PeerBlock(t, staged)
	assertAdaptiveCandidateFile(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf", "import keep filtered on;")
	assertPeerFileUnchanged(t, env, adaptivePeerConf)
}

func TestAdaptivePeerEditPreviewKeepsTableInCodeOnly(t *testing.T) {
	env := localPeerEnv(t)
	conf := strings.Replace(adaptivePeerConfChannelOptions, "    table master4;\n", "", 1)
	conf = strings.Replace(conf, "    import keep filtered;", "    table master4;\n    import keep filtered;", 1)
	writeAdaptiveFile(t, peerFile(env), conf)
	const path = "/peers/AS702_SR3_V4/edit"
	form := url.Values{"draftView": {shownDraftView(t, env, path)}, "neighbor": {"10.77.3.3"}}
	rec := env.do(t, "POST", path+"/preview", form)
	body := rec.Body.String()
	pr := decodePreview[previewResp](t, body)
	if pr.Err != "" || !strings.Contains(pr.Preview, "table master4;") || strings.Contains(body, `"channels":`) {
		t.Fatalf("preview = %s, want the table in BIRD code only", body)
	}
	assertNoPeerDraft(t, env, "a preview of the channel table")
}

func TestAdaptivePeerEditTurnsExistingKeepFilteredOff(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfChannelOptions)
	assertSeeOther(t, postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
		"neighbor": {"10.77.3.3"}, "ipv4_keep_filtered": {"off"},
	}), "stage keep filtered off")
	content := writtenCandidateContent(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf")
	if strings.Count(content, "import keep filtered") != 1 || !strings.Contains(content, "    import keep filtered off;") {
		t.Fatalf("candidate must replace the existing statement with import keep filtered off:\n%s", content)
	}
}

func assertNewIPv6PeerBlock(t *testing.T, pr previewResp) {
	t.Helper()
	const channel = `ipv6 {
    import none;
    export none;
    import limit 1000;
    import keep filtered on;
  };`
	if pr.Err != "" || pr.File != "bgp.d/verizon.conf" || !strings.HasPrefix(pr.Preview, "protocol bgp AS702_SR3_V4 from verizon {") || !strings.Contains(pr.Preview, channel) {
		t.Fatalf("preview = %+v, want the edited peer with channel:\n%s", pr, channel)
	}
	assertMaskedSecret(t, "the edit preview", pr.Preview, "lab-edit-secret")
}
