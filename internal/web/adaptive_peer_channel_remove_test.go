package web

import (
	"net/url"
	"strings"
	"testing"
)

const adaptivePeerConfRemovableOverrides = `filter verizon_in { accept; }

template bgp verizon {
  local as 65547;
  ipv4 {
    import filter verizon_in;
    export none;
    import limit 100;
  };
  ipv6 {
    import filter verizon_in;
    export none;
  };
}

protocol bgp AS702_SR3_V4 from verizon {
  neighbor 10.77.3.3 as 702;
  ipv4 {
    import all;
    import limit 5000;
    export all;
  };
}
`

func TestAdaptivePeerRemoveOverrideDeletesOnlyTheOwnStatements(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfRemovableOverrides)
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
	if !strings.Contains(page, `<option value="all" selected>`) {
		t.Error("the form should show the statement the channel makes itself")
	}

	rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
		"neighbor": {"10.77.3.3"}, "ipv4_import": {""}, "ipv4_import_limit": {""},
	})
	assertSeeOther(t, rec, "save")
	draft := storedDraft(t, env)
	channels := onlyPeerChange(t, draft).Channels
	if len(channels) != 1 || !channels[0].RemoveImport || !channels[0].RemoveImportLimit || channels[0].RemoveExport ||
		channels[0].Import != nil || channels[0].ImportLimit != nil {
		t.Errorf("channels = %+v, want only the removal of the import and the import limit", channels)
	}
	assertAdaptiveCandidateExact(t, env, draft.Changes, "bgp.d/verizon.conf", strings.Replace(adaptivePeerConfRemovableOverrides,
		"    import all;\n    import limit 5000;\n    export all;\n", "    export all;\n", 1))
	if event := newestEvent(t, env); !strings.HasSuffix(event.Message, "peer AS702_SR3_V4 ipv4 import removed ipv4 import limit removed") {
		t.Errorf("audit message = %q, want both removals", event.Message)
	}
}

func TestAdaptivePeerRemoveOverrideRefusesWhatLeavesNoPolicy(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), strings.Replace(adaptivePeerConfRemovableOverrides, "    export none;\n    import limit 100;", "    import limit 100;", 1))
	adoptValidAdaptiveConfig(t, env)

	body := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
		"neighbor": {"10.77.3.3"}, "ipv4_export": {""},
	}).Body.String()
	if want := "removing this statement leaves an eBGP channel without an explicit policy"; !strings.Contains(body, want) {
		t.Errorf("the form should show the updater's refusal %q", want)
	}
	assertNoPeerDraft(t, env, "a removal that leaves an eBGP channel without an export policy")
}

func TestAdaptivePeerRemoveOverrideSurvivesALaterSaveUntilAValueReplacesIt(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfRemovableOverrides)
	adoptValidAdaptiveConfig(t, env)
	save := func(form url.Values) {
		t.Helper()
		form.Set("neighbor", "10.77.3.3")
		assertSeeOther(t, postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", form), "save")
	}

	save(url.Values{"ipv4_import": {""}})
	save(url.Values{"ipv4_export": {"none"}})
	if got := onlyPeerChange(t, storedDraft(t, env)).Channels[0]; !got.RemoveImport || got.Export == nil || got.Export.CanonicalText() != "none" {
		t.Errorf("channel after the second save = %+v, want the removal kept beside the export", got)
	}

	save(url.Values{"ipv4_import": {"none"}})
	if got := onlyPeerChange(t, storedDraft(t, env)).Channels[0]; got.RemoveImport || got.Import == nil || got.Import.CanonicalText() != "none" {
		t.Errorf("channel after the third save = %+v, want the value to replace the removal", got)
	}
}
