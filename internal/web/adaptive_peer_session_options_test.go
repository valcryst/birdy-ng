package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const adaptivePeerConfSessionOptions = `filter verizon_in { accept; }

template bgp verizon {
  local as 65547;
  local role customer;
  hold time 90;
  ipv4 {
    import filter verizon_in;
    export none;
  };
}

protocol bgp AS702_SR3_V4 from verizon {
  source address 10.77.3.1;
  neighbor 10.77.3.3 as 702;
  graceful restart off;
}
`

func TestAdaptivePeerEditOverridesInheritedDeterministicMED(t *testing.T) {
	env := localPeerEnv(t)
	conf := strings.Replace(adaptivePeerConf, "  multihop 2;", "  multihop 2;\n  deterministic med yes;", 1)
	writeAdaptiveFile(t, peerFile(env), conf)
	const path = "/peers/AS702_SR3_V4/edit"

	page := env.do(t, "GET", path, nil).Body.String()
	const control = `<select id="deterministicMed" name="deterministicMed" class="mono">`
	for _, want := range []string{control, `<option value="on" selected>on</option>`, "Comes from template verizon."} {
		if !strings.Contains(page, want) {
			t.Errorf("the edit form should contain %q", want)
		}
	}

	form := url.Values{"neighbor": {"10.77.3.3"}, "deterministicMed": {"on"}}
	assertNothingSaved(t, env, postAdaptiveForm(t, env, path, form), "an unchanged inherited deterministic MED")
	form.Set("deterministicMed", "off")
	form.Set("draftView", shownDraftView(t, env, path))
	preview := decodePreview[previewResp](t, env.do(t, "POST", path+"/preview", form).Body.String())
	if preview.Err != "" || !strings.Contains(preview.Preview, "deterministic med off;") {
		t.Fatalf("preview = %+v, want the peer override", preview)
	}
	assertNoPeerDraft(t, env, "previewing deterministic MED")
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "stage deterministic MED off")
	assertSeeOther(t, postAdaptiveForm(t, env, path, url.Values{"neighbor": {"10.77.3.4"}}), "stage a neighbor change")
	content := writtenCandidateContent(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf")
	want := strings.Replace(conf, "neighbor 10.77.3.3 as 702;", "neighbor 10.77.3.4 as 702;\n  deterministic med off;", 1)
	if content != want {
		t.Errorf("candidate = %s, want %s", content, want)
	}
	assertPeerFileUnchanged(t, env, conf)
}

func TestAdaptivePeerEditShowsAndStagesSessionOptions(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfSessionOptions)

	page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
	for _, want := range []string{
		`<select id="role" name="role" class="mono">`,
		`<option value="customer" selected>customer</option>`,
		`Comes from template verizon.`,
		`<input type="text" id="holdTime" name="holdTime" class="mono" inputmode="numeric" value="90"`,
		`<option value="off" selected>off</option>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the edit form should contain %q", want)
		}
	}

	assertSeeOther(t, postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
		"neighbor": {"10.77.3.3"}, "role": {"customer"}, "requireRoles": {"on"},
		"enforceFirstAS": {"off"}, "gracefulRestart": {"aware"}, "holdTime": {"90"},
		"keepaliveTime": {"30"},
	}), "stage the session options")
	draft := storedDraft(t, env)
	change := onlyPeerChange(t, draft)
	if change.Role != nil || change.HoldTime != nil {
		t.Errorf("change = %+v, want no local role or hold time for values the template already states", change)
	}
	if change.RequireRoles == nil || !*change.RequireRoles ||
		change.EnforceFirstAS == nil || *change.EnforceFirstAS ||
		change.GracefulRestart == nil || *change.GracefulRestart != "aware" ||
		change.KeepaliveTime == nil || *change.KeepaliveTime != 30 {
		t.Errorf("session fields = %+v, want both switches, graceful restart aware and 30 seconds", change)
	}

	content := writtenCandidateContent(t, env, draft.Changes, "bgp.d/verizon.conf")
	const wantBlock = `protocol bgp AS702_SR3_V4 from verizon {
  source address 10.77.3.1;
  neighbor 10.77.3.3 as 702;
  graceful restart aware;
  require roles on;
  enforce first as off;
  keepalive time 30;
}`
	if !strings.Contains(content, wantBlock) {
		t.Errorf("candidate must rewrite the peer's switch and add the stated options:\n%s", content)
	}
	if strings.Count(content, "local role customer;") != 1 || strings.Count(content, "hold time 90;") != 1 {
		t.Errorf("the candidate must keep the template's role and hold time once, not copy them into the peer:\n%s", content)
	}
	wantAudit := "saved pending config draft revision 1: peer AS702_SR3_V4 require roles on enforce first as off graceful restart aware keepalive time 30"
	if event := newestEvent(t, env); event.Message != wantAudit {
		t.Errorf("audit = %q, want %q", event.Message, wantAudit)
	}

	// A second save must keep the staged options: the page shows them as staged, and the
	// next change to the same peer replaces only what it states itself.
	assertSeeOther(t, postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
		"neighbor": {"10.77.3.4"},
	}), "stage a neighbor beside the session options")
	merged := onlyPeerChange(t, storedDraft(t, env))
	if merged.RequireRoles == nil || !*merged.RequireRoles || merged.EnforceFirstAS == nil || *merged.EnforceFirstAS ||
		merged.GracefulRestart == nil || *merged.GracefulRestart != "aware" || merged.KeepaliveTime == nil || *merged.KeepaliveTime != 30 {
		t.Errorf("second save = %+v, want the staged session options kept", merged)
	}

	t.Run("keepalive above the inherited hold time", func(t *testing.T) {
		env := localPeerEnv(t)
		writeAdaptiveFile(t, peerFile(env), adaptivePeerConfSessionOptions)

		rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
			"neighbor": {"10.77.3.3"}, "keepaliveTime": {"120"},
		})
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "A keepalive time cannot exceed the hold time.") {
			t.Fatalf("save = %d, want the rendered form naming the timer refusal:\n%s", rec.Code, rec.Body.String())
		}
		assertNoPeerDraft(t, env, "a refused session edit")
	})
}
