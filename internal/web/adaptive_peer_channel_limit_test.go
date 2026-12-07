package web

import (
	"net/url"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const adaptivePeerConfImportLimit = `filter verizon_in { accept; }

template bgp verizon {
  local as 65547;
  ipv4 {
    import filter verizon_in;
    export none;
    import limit 100 action restart;
  };
  ipv6 {
    import filter verizon_in;
    export none;
  };
}

protocol bgp AS702_SR3_V4 from verizon {
  neighbor 10.77.3.3 as 702;
  ipv6 {
    import keep filtered;
    import limit 300;
    export limit 50 action block;
  };
}
`

// The form shows the number and the action beside it, and a rewrite names the action the
// channel applies today: BIRD replaces the whole statement, so a bare number would fall
// back to its default, disable.
func TestAdaptivePeerRouteLimitsStageTheActionBesideTheNumber(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfImportLimit)
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
	for _, want := range []string{
		`id="ipv4_import_limit" name="ipv4_import_limit" class="mono" value="100"`,
		`<option value="restart" selected>restart</option>`,
		`id="ipv6_import_limit" name="ipv6_import_limit" class="mono" value="300"`,
		`id="ipv6_export_limit" name="ipv6_export_limit" class="mono" value="50"`,
		`<option value="block" selected>block</option>`,
		"Hitting it applies restart.",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the form should contain %q", want)
		}
	}

	rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
		"neighbor":          {"10.77.3.3"},
		"ipv4_import_limit": {"0100"}, "ipv4_import_limit_action": {"restart"},
		"ipv6_import_limit": {"300"}, "ipv6_import_limit_action": {"disable"},
		"ipv6_export_limit": {"50"}, "ipv6_export_limit_action": {"block"},
	})
	assertNothingSaved(t, env, rec, "the unchanged limits")

	rec = postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
		"neighbor":          {"10.77.3.3"},
		"ipv4_import_limit": {"5000"}, "ipv4_import_limit_action": {"restart"},
		"ipv6_import_limit": {"300"}, "ipv6_import_limit_action": {"disable"},
		"ipv6_export_limit": {"50"}, "ipv6_export_limit_action": {"block"},
		"ipv6_receive_limit": {"400"}, "ipv6_receive_limit_action": {"warn"},
	})
	assertSeeOther(t, rec, "save")
	draft := storedDraft(t, env)
	change := onlyPeerChange(t, draft)
	if len(change.Channels) != 2 {
		t.Fatalf("channels = %+v, want the ipv4 and ipv6 limits", change.Channels)
	}
	if limit := change.Channels[0].LimitDraft("import"); limit.Value == nil || *limit.Value != 5000 || limit.Action != nil {
		t.Errorf("ipv4 import limit = %+v, want the number only, so the template's action stays", limit)
	}
	if limit := change.Channels[1].LimitDraft("receive"); limit.Value == nil || *limit.Value != 400 || limit.Action == nil || *limit.Action != "warn" {
		t.Errorf("ipv6 receive limit = %+v, want 400 with the action warn", limit)
	}
	assertAdaptiveCandidateExact(t, env, draft.Changes, "bgp.d/verizon.conf", `filter verizon_in { accept; }

template bgp verizon {
  local as 65547;
  ipv4 {
    import filter verizon_in;
    export none;
    import limit 100 action restart;
  };
  ipv6 {
    import filter verizon_in;
    export none;
  };
}

protocol bgp AS702_SR3_V4 from verizon {
  neighbor 10.77.3.3 as 702;
  ipv6 {
    import keep filtered;
    import limit 300;
    export limit 50 action block;
    receive limit 400 action warn;
  };
  ipv4 {
    import limit 5000 action restart;
  };
}
`)
}

func TestAdaptivePeerRouteLimitStaysReadOnlyWhereBirdyCannotWriteIt(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), "define CAP = 100;\n"+strings.Replace(adaptivePeerConfImportLimit, "import limit 100 action restart;", "import limit CAP;", 1))
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
	if want := `name="ipv4_import_limit" class="mono" value="CAP"`; !strings.Contains(page, want) {
		t.Errorf("the form should hold %q", want)
	}
	postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{"neighbor": {"10.77.3.3"}, "ipv4_import_limit": {"5000"}})
	assertNoPeerDraft(t, env, "a limit that is a symbol")

	body := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{"neighbor": {"10.77.3.3"}, "ipv6_import_limit": {"0"}}).Body.String()
	if !strings.Contains(body, limitRangeProblem) {
		t.Errorf("the form should refuse a limit of 0 with %q", limitRangeProblem)
	}
	assertNoPeerDraft(t, env, "a limit of 0")
}

// One statement carries both controls, so the draft reader has to keep them together: a
// number without an action keeps the one the channel applies, and off takes none.
func TestAdaptiveLimitDraftKeepsTheNumberAndTheActionTogether(t *testing.T) {
	number := func(value int64) *int64 { return &value }
	action := func(value string) *string { return &value }
	tests := []struct {
		name                    string
		shownValue, shownAction string
		typedValue, typedAction string
		want                    configmap.ChannelLimitDraft
		wantProblem             string
	}{
		{name: "an untouched statement", shownValue: "100", shownAction: "restart", typedValue: "100", typedAction: "restart"},
		{name: "the same number in hex", shownValue: "0x64", shownAction: "restart", typedValue: "100", typedAction: "restart"},
		{name: "a new number keeps the displayed action out of the draft", shownValue: "100", shownAction: "restart", typedValue: "5000", typedAction: "restart", want: configmap.ChannelLimitDraft{Value: number(5000)}},
		{name: "an action alone keeps the number it belongs to", shownValue: "100", shownAction: "restart", typedValue: "100", typedAction: "warn", want: configmap.ChannelLimitDraft{Value: number(100), Action: action("warn")}},
		{name: "off leaves the action beside it unread", shownValue: "100", shownAction: "restart", typedValue: "off", typedAction: "restart", want: configmap.ChannelLimitDraft{Off: true}},
		{name: "off with an action", shownValue: "100", shownAction: "restart", typedValue: "off", typedAction: "warn", wantProblem: "A limit that is off takes no action."},
		{name: "an action without a limit", shownValue: "", shownAction: "disable", typedValue: "", typedAction: "warn", wantProblem: "Enter the limit this action belongs to, or clear the action."},
		{name: "a value that is no number", shownValue: "100", shownAction: "restart", typedValue: "many", typedAction: "restart", wantProblem: limitRangeProblem},
		{name: "an action birdy does not know", shownValue: "100", shownAction: "restart", typedValue: "100", typedAction: "explode", wantProblem: "Choose one of BIRD's limit actions, warn, block, restart or disable."},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, problem := adaptiveLimitDraft(test.shownValue, test.shownAction, test.typedValue, test.typedAction)
			if problem != test.wantProblem {
				t.Fatalf("adaptiveLimitDraft(%q, %q, %q, %q) problem = %q, want %q",
					test.shownValue, test.shownAction, test.typedValue, test.typedAction, problem, test.wantProblem)
			}
			if !sameLimitDraft(got, test.want) {
				t.Errorf("draft = %+v, want %+v", got, test.want)
			}
		})
	}
}

func sameLimitDraft(got, want configmap.ChannelLimitDraft) bool {
	switch {
	case (got.Value == nil) != (want.Value == nil), (got.Action == nil) != (want.Action == nil), got.Off != want.Off:
		return false
	case got.Value != nil && *got.Value != *want.Value:
		return false
	case got.Action != nil && *got.Action != *want.Action:
		return false
	}
	return true
}
