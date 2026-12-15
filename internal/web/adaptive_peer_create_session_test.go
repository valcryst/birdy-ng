package web

import (
	"bytes"
	"net/url"
	"strings"
	"testing"
)

const newPeerSessionBlock = `protocol bgp AS64500_LAB from verizon {
  neighbor 10.77.9.2 as 64500;
  local role customer;
  require roles on;
  enforce first as on;
  graceful restart off;
  deterministic med on;
  hold time 90;
  keepalive time 30;
}`

func newPeerSessionForm() url.Values {
	return url.Values{
		"name": {"AS64500_LAB"}, "template": {"verizon"}, "neighbor": {"10.77.9.2"}, "remoteAS": {"64500"},
		"role": {"customer"}, "requireRoles": {"on"}, "enforceFirstAS": {"on"},
		"gracefulRestart": {"off"}, "deterministicMed": {"on"}, "holdTime": {"90"}, "keepaliveTime": {"30"},
	}
}

// The session options the create form offers reach the staged block in the order the
// block writes them, and the pane shows that block before anything is staged.
func TestAdaptivePeerCreateStagesTheSessionOptionsItOffers(t *testing.T) {
	env := localPeerEnv(t)
	form := newPeerSessionForm()

	preview := postNewPeerPreview(t, env, form)
	if preview.Err != "" || preview.File != "bgp.d/verizon.conf" || strings.TrimSpace(preview.Preview) != newPeerSessionBlock {
		t.Fatalf("preview = %+v, want the new block in the template's file", preview)
	}
	assertNoPeerDraft(t, env, "the preview of a block with session options")

	assertSeeOther(t, postAdaptiveForm(t, env, "/peers/new", form), "create")
	draft := storedDraft(t, env)
	change := onlyPeerChange(t, draft)
	if change.Role == nil || *change.Role != "customer" ||
		change.RequireRoles == nil || !*change.RequireRoles ||
		change.EnforceFirstAS == nil || !*change.EnforceFirstAS ||
		change.GracefulRestart == nil || *change.GracefulRestart != "off" ||
		change.DeterministicMED == nil || !*change.DeterministicMED ||
		change.HoldTime == nil || *change.HoldTime != 90 ||
		change.KeepaliveTime == nil || *change.KeepaliveTime != 30 {
		t.Errorf("session fields = %+v, want role customer, all three switches on, graceful restart off, 90/30 seconds", change)
	}
	assertAdaptiveCandidateFile(t, env, draft.Changes, "bgp.d/verizon.conf", newPeerSessionBlock)
}

// The session controls partial renders the options the form stages: the builder's own
// definitions, the posted choice, and the refusal beside the control it belongs to.
func TestAdaptivePeerSessionControlsRenderTheOptionsTheFormStages(t *testing.T) {
	v := adaptivePeerNewView{CanSave: true, Session: map[string]string{"role": "customer", "holdTime": "90"}}
	v.Errs = map[string]string{"keepaliveTime": "A keepalive time cannot exceed the hold time."}

	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "peer-session-controls", v); err != nil {
		t.Fatalf("render the session controls: %v", err)
	}
	page := buf.String()
	for _, want := range []string{
		`<select id="role" name="role" class="mono">`,
		`<option value="customer" selected>customer</option>`,
		`<option value="rs_server">rs_server</option>`,
		`<select id="deterministicMed" name="deterministicMed" class="mono">`,
		`<input type="text" id="holdTime" name="holdTime" class="mono" inputmode="numeric" value="90"`,
		`<input type="text" id="keepaliveTime" name="keepaliveTime" class="mono" inputmode="numeric" value=""`,
		`A keepalive time cannot exceed the hold time.`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the session controls should contain %q, got %s", want, page)
		}
	}
}

// BIRD refuses a role on an iBGP session and a keepalive time above the hold time, so
// the form names the refused field before the block reaches the updater.
func TestAdaptivePeerCreateRefusesSessionOptionsBirdRejects(t *testing.T) {
	cases := []struct {
		name    string
		form    url.Values
		refused string
	}{
		{
			name:    "role on an iBGP session",
			form:    url.Values{"role": {"customer"}, "localAS": {"64500"}, "remoteAS": {"64500"}},
			refused: "A local role is valid on an eBGP session only, and this block states the same local and remote AS.",
		},
		{
			name:    "keepalive time above the hold time",
			form:    url.Values{"localAS": {"65547"}, "remoteAS": {"64500"}, "holdTime": {"90"}, "keepaliveTime": {"120"}},
			refused: "A keepalive time cannot exceed the hold time.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := localPeerEnv(t)
			writeAdaptiveFile(t, peerFile(env), adaptivePeerConfWithoutTemplate)
			adoptValidAdaptiveConfig(t, env)

			form := url.Values{"name": {"AS64496_TEST"}, "neighbor": {"10.77.9.2"}}
			for key, values := range tc.form {
				form[key] = values
			}
			if got := postNewPeerPreview(t, env, form).Err; got != tc.refused {
				t.Fatalf("preview error = %q, want %q", got, tc.refused)
			}
		})
	}
}
