package web

import (
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func switchPeerConf(templateBody, peerBody string) string {
	return "protocol device {}\ntemplate bgp verizon {\n  local as 65547;\n" + templateBody +
		"}\nprotocol bgp AS702_SR3_V4 from verizon {\n  neighbor 10.77.3.3 as 702;\n" + peerBody + "}\n"
}

func ptrBool(value bool) *bool { return &value }

func TestAdaptivePeerSwitchHasThreeStates(t *testing.T) {
	cases := []struct {
		name, template, peer string
		shown                string
		post                 string
		want                 *bool
		clear                bool
		written              string
	}{
		{name: "turn an absent switch on", shown: `name="passive" value="" checked>`, post: "on", want: ptrBool(true), written: "  passive on;\n"},
		{name: "turn a template switch off", template: "  passive;\n", shown: "Template verizon sets on.", post: "off", want: ptrBool(false), written: "  passive off;\n"},
		{name: "return a local switch to the template", template: "  passive;\n", peer: "  passive off;\n", shown: `name="passive" value="off" checked>`, clear: true},
		{name: "keep a bare statement", peer: "  passive;\n", shown: `name="passive" value="on" checked>`, post: "on"},
		{name: "keep the default", template: "  passive;\n", shown: `name="passive" value="" checked>`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := localPeerEnv(t)
			writeAdaptiveFile(t, peerFile(env), switchPeerConf(tc.template, tc.peer))
			adoptValidAdaptiveConfig(t, env)

			if page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String(); !strings.Contains(page, tc.shown) {
				t.Fatalf("the form should contain %q", tc.shown)
			}
			rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{"neighbor": {"10.77.3.3"}, "passive": {tc.post}})
			if tc.want == nil && !tc.clear {
				assertNothingSaved(t, env, rec, tc.name)
				return
			}
			assertSeeOther(t, rec, "save")
			draft := storedDraft(t, env)
			change := onlyPeerChange(t, draft)
			if cleared := slices.Contains(change.ClearOptions, "passive"); cleared != tc.clear {
				t.Errorf("cleared = %v, want %v", cleared, tc.clear)
			}
			if tc.want != nil && (change.Passive == nil || *change.Passive != *tc.want) {
				t.Errorf("staged passive = %v, want %v", change.Passive, *tc.want)
			}
			if got, want := writtenCandidateContent(t, env, draft.Changes, "bgp.d/verizon.conf"), switchPeerConf(tc.template, tc.written); got != want {
				t.Errorf("candidate = %q, want %q", got, want)
			}
		})
	}
}

func TestAdaptivePeerSwitchStaysReadOnlyWhereItSaysMore(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), switchPeerConf("", "  bfd { interval 300 ms; };\n"))
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
	for _, want := range []string{`name="bfd" value="on" checked disabled>`, "Read-only: this statement turns BFD on"} {
		if !strings.Contains(page, want) {
			t.Errorf("the form should contain %q", want)
		}
	}
	rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{"neighbor": {"10.77.3.3"}, "bfd": {"off"}})
	assertNothingSaved(t, env, rec, "a bfd block")
}

// A later save must be able to undo what an earlier one staged, in both directions.
func TestAdaptivePeerClearAndValueReplaceEachOtherInTheDraft(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), switchPeerConf("", "  hold time 90;\n  multihop 2;\n  description \"old\";\n"))
	adoptValidAdaptiveConfig(t, env)
	const path = "/peers/AS702_SR3_V4/edit"

	assertSeeOther(t, postAdaptiveForm(t, env, path, url.Values{
		"neighbor": {"10.77.3.3"}, "holdTime": {""}, "multihopMode": {""}, "multihop": {"2"}, "description": {""},
	}), "clear")
	change := onlyPeerChange(t, storedDraft(t, env))
	slices.Sort(change.ClearOptions)
	if want := []string{"description", "hold time", "multihop"}; !slices.Equal(change.ClearOptions, want) {
		t.Fatalf("cleared = %v, want %v", change.ClearOptions, want)
	}
	if got := writtenCandidateContent(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf"); got != switchPeerConf("", "") {
		t.Errorf("candidate = %q, want the three statements gone", got)
	}

	assertSeeOther(t, postAdaptiveForm(t, env, path, url.Values{
		"neighbor": {"10.77.3.3"}, "holdTime": {"60"}, "multihop": {"3"}, "description": {"Example transit"},
	}), "set")
	change = onlyPeerChange(t, storedDraft(t, env))
	if len(change.ClearOptions) != 0 || change.HoldTime == nil || change.Multihop == nil || change.Description == nil {
		t.Fatalf("change = %+v, want three values and nothing cleared", change)
	}

	assertSeeOther(t, postAdaptiveForm(t, env, path, url.Values{"neighbor": {"10.77.3.3"}, "holdTime": {""}}), "clear again")
	change = onlyPeerChange(t, storedDraft(t, env))
	if !slices.Equal(change.ClearOptions, []string{"hold time"}) || change.HoldTime != nil || change.Multihop == nil || *change.Multihop != 3 {
		t.Errorf("change = %+v, want only the hold time cleared and the hop count kept", change)
	}
}

func TestAdaptivePeerDescriptionRefusesWhatAStringCannotHold(t *testing.T) {
	env := localPeerEnv(t)
	rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{"neighbor": {"10.77.3.3"}, "description": {`a "b"`}})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Quotes and line breaks are not allowed here.") {
		t.Fatalf("code=%d, want the form with the description error", rec.Code)
	}
	assertNoPeerDraft(t, env, "a description with quotes")
}

func TestAdaptivePeerCreateStagesClientSwitchesForTheRightSessionOnly(t *testing.T) {
	cases := []struct {
		name, input, remoteAS, written, refused string
	}{
		{name: "rr client on iBGP", input: "rrClient", remoteAS: "65547", written: "rr client on;"},
		{name: "rs client on eBGP", input: "rsClient", remoteAS: "64500", written: "rs client on;"},
		{name: "rr client on eBGP", input: "rrClient", remoteAS: "64500", refused: "RR client is valid on an iBGP session only"},
		{name: "rs client on iBGP", input: "rsClient", remoteAS: "65547", refused: "RS client is valid on an eBGP session only"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := localPeerEnv(t)
			writeAdaptiveFile(t, peerFile(env), newPeerTemplateConf(""))
			adoptValidAdaptiveConfig(t, env)

			rec := postAdaptiveForm(t, env, "/peers/new", url.Values{
				"name": {"AS64500_LAB"}, "template": {"verizon"}, "neighbor": {"10.77.9.2"}, "remoteAS": {tc.remoteAS}, tc.input: {"on"},
			})
			if tc.refused != "" {
				if rec.Code != 200 || !strings.Contains(rec.Body.String(), tc.refused) {
					t.Fatalf("create: code=%d, want the form with %q", rec.Code, tc.refused)
				}
				assertNoPeerDraft(t, env, tc.name)
				return
			}
			assertSeeOther(t, rec, "create")
			assertAdaptiveCandidateFile(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf", "neighbor 10.77.9.2 as "+tc.remoteAS+";\n  "+tc.written)
		})
	}
}

func TestPeerSessionKindReadsDefines(t *testing.T) {
	defines := map[string]int64{"LOCAL_AS": 64496, "ALIAS": 64496}
	cases := []struct{ local, remote, want string }{
		{"64496", "64496", peerSessionInternal},
		{"LOCAL_AS", "64496", peerSessionInternal},
		{"LOCAL_AS", "ALIAS", peerSessionInternal},
		{"UNKNOWN", "UNKNOWN", peerSessionInternal},
		{"LOCAL_AS", "64497", peerSessionExternal},
		{"UNKNOWN", "64497", ""},
		{"", "", ""},
	}
	for _, tc := range cases {
		if got := peerSessionKind(tc.local, tc.remote, defines); got != tc.want {
			t.Errorf("peerSessionKind(%q, %q) = %q, want %q", tc.local, tc.remote, got, tc.want)
		}
	}
}

func TestAdaptivePeerSwitchInputsAreReadFromThePostedBodyOnly(t *testing.T) {
	env := localPeerEnv(t)
	rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit?bfd=on", url.Values{"neighbor": {"10.77.3.3"}})
	assertNothingSaved(t, env, rec, "a switch in the query")
	assertNoAuditRow(t, env)

	rec = postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{"neighbor": {"10.77.3.4"}, "bfd": {"0"}})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Choose on or off.") {
		t.Fatalf("edit: code=%d, want the form with the switch error", rec.Code)
	}
	preview := postNewPeerPreview(t, env, url.Values{
		"name": {"AS64500_LAB"}, "template": {"verizon"}, "neighbor": {"10.77.9.2"}, "remoteAS": {"64500"}, "bfd": {"0"},
	})
	if preview.Err != "Choose on or off." {
		t.Errorf("preview err = %q, want the switch error", preview.Err)
	}
	assertNoPeerDraft(t, env, "an invalid switch value")
	assertNoAuditRow(t, env)
}

func assertNoAuditRow(t *testing.T, env *testEnv) {
	t.Helper()
	if event := newestEvent(t, env); event.Message != "" {
		t.Errorf("audit message = %q, want no audit row", event.Message)
	}
}

// Every option needs a slot in the draft, or the form would drop it without a word.
func TestPeerSessionSpecsWriteAndReadTheirDraftSlot(t *testing.T) {
	for _, spec := range peerSessionSpecs {
		value := "on"
		if spec.number != nil {
			value = "30"
		}
		var draft configmap.PeerDraft
		if problem := spec.set(&draft, value); problem != "" {
			t.Errorf("%s: %s", spec.field, problem)
		}
		if got, stated := spec.staged(&draft); !stated || got != value {
			t.Errorf("%s = %q, %v, want %q", spec.field, got, stated, value)
		}
	}
}
