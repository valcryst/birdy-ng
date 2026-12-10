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
	if pr.Channels == nil || *pr.Channels != "" {
		t.Fatalf("preview channels = %+v, want an empty sidebar when both channels are modeled", pr)
	}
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

func TestAdaptivePeerEditPreviewShowsCandidateChannelOptions(t *testing.T) {
	env := localPeerEnv(t)
	conf := strings.Replace(adaptivePeerConfChannelOptions, "    next hop self;\n", "", 1)
	conf = strings.Replace(conf, "    import keep filtered;", "    import none;\n    next hop self;", 1)
	writeAdaptiveFile(t, peerFile(env), conf)
	const path = "/peers/AS702_SR3_V4/edit"
	form := url.Values{
		"draftView": {shownDraftView(t, env, path)}, "neighbor": {"10.77.3.3"},
		"ipv4_import": {"chain"}, "ipv4_import_default_action": {"reject"},
		"ipv4_next_hop_self": {"on"}, "ipv4_next_hop_self_remove": {"1"},
	}
	pr := decodePreview[struct {
		previewResp
		Channels string
	}](t, env.do(t, "POST", path+"/preview", form).Body.String())
	if pr.Err != "" || !strings.Contains(pr.Preview, "# birdy-chain: ipv4 import") || strings.Contains(pr.Preview, "next hop self;") {
		t.Fatalf("preview = %+v, want the replacement filter and no next hop self", pr)
	}
	if !strings.Contains(pr.Channels, `<span class="mono">master4</span>`) || strings.Count(pr.Channels, `class="card"`) != 1 {
		t.Fatalf("channel details should show only the IPv4 card with the unsupported table:\n%s", pr.Channels)
	}
	for _, duplicate := range []string{"inline chain", "Next hop", "Keep filtered routes", "Import limit", ">Export<"} {
		if strings.Contains(pr.Channels, duplicate) {
			t.Errorf("channel details should not repeat %q:\n%s", duplicate, pr.Channels)
		}
	}
	assertNoPeerDraft(t, env, "a preview of replaced channel options")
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
