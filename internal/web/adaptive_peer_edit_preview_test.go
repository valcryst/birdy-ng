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
		"ipv6_import_limit": {"1000"},
		"password":          {"lab-edit-secret"},
	}
	pr := decodePreview(t, env.do(t, "POST", path+"/preview", form).Body.String())
	assertNewIPv6PeerBlock(t, pr)
	assertNoPeerDraft(t, env, "an edit preview")
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "stage a channel with its options")
	form.Set("draftView", shownDraftView(t, env, path))
	staged := decodePreview(t, env.do(t, "POST", path+"/preview", url.Values{
		"draftView": form["draftView"], "neighbor": {"10.77.3.3"},
	}).Body.String())
	assertNewIPv6PeerBlock(t, staged)
	assertAdaptiveCandidateFile(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf", "import limit 1000;")
	assertPeerFileUnchanged(t, env, adaptivePeerConf)
}

func assertNewIPv6PeerBlock(t *testing.T, pr previewResp) {
	t.Helper()
	const channel = `ipv6 {
    import none;
    export none;
    import limit 1000;
  };`
	if pr.Err != "" || pr.File != "bgp.d/verizon.conf" || !strings.HasPrefix(pr.Preview, "protocol bgp AS702_SR3_V4 from verizon {") || !strings.Contains(pr.Preview, channel) {
		t.Fatalf("preview = %+v, want the edited peer with channel:\n%s", pr, channel)
	}
	assertMaskedSecret(t, "the edit preview", pr.Preview, "lab-edit-secret")
}
