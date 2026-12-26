package web

import (
	"net/url"
	"strings"
	"testing"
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
		`id="ipv4_import_limit" name="ipv4_import_limit" class="mono control-number" value="" placeholder="100"`,
		`<option value="restart" selected>restart</option>`,
		`id="ipv6_import_limit" name="ipv6_import_limit" class="mono control-number" value="300"`,
		`id="ipv6_export_limit" name="ipv6_export_limit" class="mono control-number" value="50"`,
		`<option value="block" selected>block</option>`,
		"Template verizon sets 100, action restart.",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the form should contain %q", want)
		}
	}

	rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
		"neighbor":          {"10.77.3.3"},
		"ipv4_import_limit": {""}, "ipv4_import_limit_action": {"restart"},
		"ipv6_import_limit": {"0300"}, "ipv6_import_limit_action": {"disable"},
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
	if want := `name="ipv4_import_limit" class="mono control-number" value="CAP"`; !strings.Contains(page, want) {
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
