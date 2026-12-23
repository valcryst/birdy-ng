package web

import (
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const adaptivePeerConfFilterAfterPeer = `template bgp verizon {
  local as 65547;
}

protocol bgp AS702_SR3_V4 from verizon {
  neighbor 10.77.3.3 as 702;
  ipv4 {
    import all;
    export none;
  };
}

filter late_in { accept; }
`

const adaptivePeerConfOwnChannel = `filter verizon_in { accept; }
filter verizon_out { accept; }

template bgp verizon {
  local as 65547;
  multihop 2;
  ipv4 {
    import filter verizon_in;
    export none;
  };
}

protocol bgp AS702_SR3_V4 from verizon {
  source address 10.77.3.1;
  neighbor 10.77.3.3 as 702;
  ipv4 {
    import keep filtered;
    import filter verizon_in;
    export none;
  };
}
`

const adaptivePeerConfTwoFilters = `filter verizon_in { accept; }
filter verizon_out { accept; }

template bgp verizon {
  local as 65547;
  multihop 2;
  ipv4 {
    import filter verizon_in;
    export none;
  };
}

protocol bgp AS702_SR3_V4 from verizon {
  source address 10.77.3.1;
  neighbor 10.77.3.3 as 702;
}
`

const adaptivePeerConfInheritedInline = `template bgp verizon {
  local as 65547;
  multihop 2;
  ipv4 {
    import filter /* keep */ { accept; };
    export none;
  };
}

protocol bgp AS702_SR3_V4 from verizon {
  source address 10.77.3.1;
  neighbor 10.77.3.3 as 702;
}
`

const adaptivePeerConfLocalOverInlineTemplate = `template bgp verizon {
  local as 65547;
  ipv4 {
    import filter { accept; };
    export none;
  };
}

protocol bgp AS702_SR3_V4 from verizon {
  neighbor 10.77.3.3 as 702;
  ipv4 {
    import all;
  };
}
`

const adaptivePeerConfDuplicateImport = `protocol bgp AS702_SR3_V4 {
  local as 65547;
  neighbor 10.77.3.3 as 702;
  ipv4 {
    import all;
    import none;
    export none;
  };
}
`

const adaptivePeerConfInheritedDuplicate = `template bgp verizon {
  local as 65547;
  ipv4 {
    import all;
    import none;
    export none;
  };
}

protocol bgp AS702_SR3_V4 from verizon {
  neighbor 10.77.3.3 as 702;
}
`

const adaptivePeerConfWhereImport = `protocol bgp AS702_SR3_V4 {
  local as 65547;
  neighbor 10.77.3.3 as 702;
  ipv4 {
    import /* legacy */ where net ~ [ 10.0.0.0/8+ ];
    export none;
  };
}
`

const adaptivePeerConfBrokenTemplateChain = `template bgp transit from missing_parent {
  local as 65547;
  multihop 2;
}

protocol bgp AS702_SR3_V6 from transit {
  neighbor 2001:db8:77::3 as 702;
  ipv6 {
    import all;
    export none;
  };
}
`

const adaptivePeerConfNestedTemplateChain = `define OWNAS = 64500;

filter chain_in_v4 { accept; }
filter chain_out_v4 { accept; }

template bgp chain_base {
  local as OWNAS;
}

template bgp chain_peer from chain_base {
  local role peer;
}

template bgp chain_peer_v4 from chain_peer {
  ipv4 {
    import table on;
    import filter chain_in_v4;
    export filter chain_out_v4;
  };
}

protocol bgp EDGE_V4 from chain_peer_v4 {
  neighbor 10.77.8.4 as 701;
}
`

const adaptivePeerConfMulticastFirst = `filter verizon_in { accept; }

template bgp verizon {
  local as 65547;
  multihop 2;
}

protocol bgp AS702_SR3_V4 from verizon {
  neighbor 10.77.3.3 as 702;
  ipv4 multicast {
    import none;
    export none;
  };
  ipv4 {
    import all;
    export none;
  };
}
`

const adaptivePeerConfDualStack = `filter v6_in { accept; }

template bgp transit {
  local as 65547;
}

protocol bgp AS702_SR3_V6 from transit {
  neighbor 2001:db8:77::3 as 702;
  ipv4 {
    import all;
    export none;
  };
  ipv6 {
    import all;
    export none;
  };
}
`

func TestAdaptivePeerChannelFilterSaveOfTheInheritedValueStagesNoOverride(t *testing.T) {
	env := localPeerEnv(t)

	page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
	for _, want := range []string{
		`<select id="ipv4_import" name="ipv4_import"`,
		`<select id="ipv4_export" name="ipv4_export"`,
		`<summary class="inherited-policy">Inherited by template verizon</summary>`,
		`<option value="" selected>Use template verizon</option>`,
		"Comes from template verizon",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the form should contain %q", want)
		}
	}

	rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
		"neighbor": {"10.77.3.3"}, "ipv4_import": {""}, "ipv4_export": {""},
	})
	assertNothingSaved(t, env, rec, "an unchanged inherited import filter")
	assertPeerFileUnchanged(t, env, adaptivePeerConf)
}

func TestAdaptivePeerChannelFilterOverridesAnInheritedChannel(t *testing.T) {
	env := localPeerEnv(t)

	rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
		"neighbor":    {"10.77.3.3"},
		"ipv4_import": {"none"},
	})
	assertSeeOther(t, rec, "save")
	draft := storedDraft(t, env)
	change := onlyPeerChange(t, draft)
	if len(change.Channels) != 1 || change.Channels[0].Family != "ipv4" ||
		change.Channels[0].Import == nil || change.Channels[0].Import.Mode != configmap.FilterNone ||
		change.Channels[0].Export != nil || change.Channels[0].ImportLimit != nil {
		t.Errorf("channels = %+v, want only the ipv4 import none", change.Channels)
	}
	assertPeerFileUnchanged(t, env, adaptivePeerConf)
	assertAdaptiveCandidateExact(t, env, draft.Changes, "bgp.d/verizon.conf", `filter verizon_in { accept; }

template bgp verizon {
  local as 65547;
  multihop 2;
  ipv4 {
    import filter verizon_in;
    export none;
  };
}

protocol bgp AS702_SR3_V4 from verizon {
  source address 10.77.3.1;
  neighbor 10.77.3.3 as 702;
  ipv4 {
    import none;
  };
}
`)
	if event := newestEvent(t, env); event.Message != "saved pending config draft revision 1: peer AS702_SR3_V4 ipv4 import none" {
		t.Errorf("audit message = %q, want the staged channel option", event.Message)
	}
}

// A form save rewrites only the channel direction it was given: the statements
// beside it and the other channel variant keep their bytes.
func TestAdaptivePeerChannelFilterEditsOnlyTheGivenDirection(t *testing.T) {
	tests := []struct {
		name, config, want string
		form               url.Values
	}{
		{
			name:   "options beside the changed import stay",
			config: adaptivePeerConfOwnChannel,
			form:   url.Values{"neighbor": {"10.77.3.3"}, "ipv4_import": {"all"}, "ipv4_export": {"filter verizon_out"}},
			want: `filter verizon_in { accept; }
filter verizon_out { accept; }

template bgp verizon {
  local as 65547;
  multihop 2;
  ipv4 {
    import filter verizon_in;
    export none;
  };
}

protocol bgp AS702_SR3_V4 from verizon {
  source address 10.77.3.1;
  neighbor 10.77.3.3 as 702;
  ipv4 {
    import keep filtered;
    import all;
    export filter verizon_out;
  };
}
`,
		},
		{
			name:   "the multicast variant is left alone",
			config: adaptivePeerConfMulticastFirst,
			form:   url.Values{"neighbor": {"10.77.3.3"}, "ipv4_import": {"filter verizon_in"}},
			want: `filter verizon_in { accept; }

template bgp verizon {
  local as 65547;
  multihop 2;
}

protocol bgp AS702_SR3_V4 from verizon {
  neighbor 10.77.3.3 as 702;
  ipv4 multicast {
    import none;
    export none;
  };
  ipv4 {
    import filter verizon_in;
    export none;
  };
}
`,
		},
		{
			name:   "a local statement over an inline template filter",
			config: adaptivePeerConfLocalOverInlineTemplate,
			form:   url.Values{"neighbor": {"10.77.3.3"}, "ipv4_import": {"none"}},
			want: `template bgp verizon {
  local as 65547;
  ipv4 {
    import filter { accept; };
    export none;
  };
}

protocol bgp AS702_SR3_V4 from verizon {
  neighbor 10.77.3.3 as 702;
  ipv4 {
    import none;
  };
}
`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := localPeerEnv(t)
			writeAdaptiveFile(t, peerFile(env), test.config)
			adoptValidAdaptiveConfig(t, env)

			rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", test.form)

			assertSeeOther(t, rec, "save")
			assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf", test.want)
			assertPeerFileUnchanged(t, env, test.config)
		})
	}
}

func TestAdaptivePeerChannelFilterRefusesUnknownFilterWithTheUpdaterBlocker(t *testing.T) {
	env := localPeerEnv(t)

	rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
		"neighbor":    {"10.77.3.3"},
		"ipv4_export": {"filter nowhere"},
	})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "The config updater refuses this change") {
		t.Fatalf("code=%d, want the form with the updater's refusal", rec.Code)
	}
	assertNoPeerDraft(t, env, "an undeclared filter name")
}

func TestAdaptivePeerChannelFilterRefusesAFilterDeclaredAfterThePeer(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfFilterAfterPeer)
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
	if strings.Contains(page, `<option value="filter late_in"`) {
		t.Error("an undeclared-at-use filter must not appear in the dropdown")
	}
	rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
		"neighbor":    {"10.77.3.3"},
		"ipv4_import": {"filter late_in"},
	})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "the filter is declared after this protocol") {
		t.Fatalf("code=%d, want the form with the declared-after refusal", rec.Code)
	}
	assertNoPeerDraft(t, env, "a filter declared after the peer")
	assertPeerFileUnchanged(t, env, adaptivePeerConfFilterAfterPeer)
}

type lockedChannelCase struct {
	name, config, peer, neighbor, family, hint string
	checkStaged, malformed                     bool
}

var lockedChannelCases = []lockedChannelCase{
	{name: "inherited inline with comment", config: adaptivePeerConfInheritedInline, family: "ipv4", hint: "the statement carries a comment birdy would drop", checkStaged: true},
	{name: "duplicate local", config: adaptivePeerConfDuplicateImport, family: "ipv4", hint: "the option is set more than once"},
	{name: "duplicate inherited", config: adaptivePeerConfInheritedDuplicate, family: "ipv4", hint: "the option is set more than once"},
	{name: "where with comment", config: adaptivePeerConfWhereImport, family: "ipv4", hint: "the statement carries a comment birdy would drop"},
	{name: "unresolved template inheritance", config: adaptivePeerConfBrokenTemplateChain, peer: "AS702_SR3_V6",
		neighbor: "2001:db8:77::3", family: "ipv6", hint: "template inheritance is not resolved", checkStaged: true, malformed: true},
}

func TestAdaptivePeerChannelFilterStaysLockedWhenTheFilesAreAmbiguous(t *testing.T) {
	for _, tc := range lockedChannelCases {
		if tc.peer == "" {
			tc.peer, tc.neighbor = "AS702_SR3_V4", "10.77.3.3"
		}
		t.Run(tc.name, func(t *testing.T) { assertChannelFilterLocked(t, tc, false) })
		if tc.checkStaged {
			t.Run(tc.name+" with an active draft", func(t *testing.T) { assertChannelFilterLocked(t, tc, true) })
		}
	}
}

func assertChannelFilterLocked(t *testing.T, tc lockedChannelCase, staged bool) {
	t.Helper()
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), tc.config)
	if tc.malformed {
		adoptAdaptiveConfig(t, env)
	} else {
		adoptValidAdaptiveConfig(t, env)
	}
	stagedChannels := []configmap.ChannelDraft{{Family: tc.family, Import: &configmap.ChannelFilterRef{Mode: configmap.FilterNone}}}
	if staged {
		saveTestDraft(t, env, localDrafts(t, env), configmap.Draft{Peers: []configmap.PeerDraft{{
			Name: tc.peer, Kind: configmap.ChangeUpdate, Channels: stagedChannels,
		}}})
	}

	input := tc.family + "_import"
	page := env.do(t, "GET", "/peers/"+tc.peer+"/edit", nil).Body.String()
	field := regexp.MustCompile(`<input[^>]*id="` + input + `"[^>]*>`).FindString(page)
	if !strings.Contains(field, " disabled>") || strings.Contains(field, `value="none"`) {
		t.Errorf("input = %q, want it disabled and showing the files' value", field)
	}
	if !strings.Contains(page, tc.hint) {
		t.Errorf("the form should say %q", tc.hint)
	}

	rec := postAdaptiveForm(t, env, "/peers/"+tc.peer+"/edit", url.Values{"neighbor": {tc.neighbor}, input: {"all"}})
	assertSeeOther(t, rec, "save")
	if flash := flashOf(rec); !strings.Contains(flash, "changed nothing") {
		t.Errorf("flash = %q, want the nothing-saved message", flash)
	}
	if !staged {
		assertNoPeerDraft(t, env, "a locked channel option")
	} else if draft := storedDraft(t, env); draft.Revision != 1 ||
		!reflect.DeepEqual(onlyPeerChange(t, draft).Channels, stagedChannels) {
		t.Errorf("draft = revision %d %+v, want the staged draft untouched", draft.Revision, draft.Changes.Peers)
	}
	assertPeerFileUnchanged(t, env, tc.config)
}

func TestAdaptivePeerEditResolvesTemplateChainFields(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfNestedTemplateChain)
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", "/peers/EDGE_V4/edit", nil).Body.String()
	for _, want := range []string{
		`<input type="text" id="localAS" class="mono" value="OWNAS" disabled>`,
		`Comes from template chain_base.`,
		`Comes from template chain_peer.`,
		`<input type="checkbox" name="passive" value="1">`,
		`<summary class="inherited-policy">Inherited by template chain_peer_v4</summary>`,
		`<select id="ipv4_import" name="ipv4_import" class="mono" data-peer-channel="ipv4">`,
		`<input type="checkbox" id="channel_ipv4" value="on" checked disabled>`,
		`<input type="checkbox" id="channel_ipv6" name="channel_ipv6" value="on">`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the edit form should contain %q", want)
		}
	}
	if strings.Contains(page, "template inheritance is not resolved") {
		t.Error("a complete template chain must not lock the form")
	}

	rec := postAdaptiveForm(t, env, "/peers/EDGE_V4/edit", url.Values{
		"neighbor":    {"10.77.8.4"},
		"passive":     {"1"},
		"ipv4_import": {"none"},
	})
	assertSeeOther(t, rec, "save through a template chain")
	draft := storedDraft(t, env)
	change := onlyPeerChange(t, draft)
	if change.Passive == nil || !*change.Passive {
		t.Errorf("passive = %v, want staged on", change.Passive)
	}
	if len(change.Channels) != 1 || change.Channels[0].Family != "ipv4" ||
		change.Channels[0].Import == nil || change.Channels[0].Import.Mode != configmap.FilterNone {
		t.Errorf("channels = %+v, want the ipv4 import none override", change.Channels)
	}
	assertPeerFileUnchanged(t, env, adaptivePeerConfNestedTemplateChain)
	assertAdaptiveCandidateFile(t, env, draft.Changes, "bgp.d/verizon.conf",
		"protocol bgp EDGE_V4 from chain_peer_v4 {\n  neighbor 10.77.8.4 as 701;\n  passive;\n  ipv4 {\n    import none;\n  };\n}")
}

func TestAdaptivePeerChannelFilterEditsTheIPv6ChannelAndLeavesIPv4Alone(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfDualStack)
	adoptValidAdaptiveConfig(t, env)

	rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V6/edit", url.Values{
		"neighbor":    {"2001:db8:77::3"},
		"ipv4_import": {"all"},
		"ipv4_export": {"none"},
		"ipv6_import": {"filter v6_in"},
		"ipv6_export": {"none"},
	})
	assertSeeOther(t, rec, "save")
	draft := storedDraft(t, env)
	if got := onlyPeerChange(t, draft).Channels; len(got) != 1 || got[0].Family != "ipv6" ||
		got[0].Import == nil || got[0].Import.Name != "v6_in" || got[0].Export != nil {
		t.Errorf("channels = %+v, want only the ipv6 import filter v6_in", got)
	}
	assertAdaptiveCandidateExact(t, env, draft.Changes, "bgp.d/verizon.conf", `filter v6_in { accept; }

template bgp transit {
  local as 65547;
}

protocol bgp AS702_SR3_V6 from transit {
  neighbor 2001:db8:77::3 as 702;
  ipv4 {
    import all;
    export none;
  };
  ipv6 {
    import filter v6_in;
    export none;
  };
}
`)
}

func TestAdaptivePeerChannelFilterGreysOutTheOptionsOfADisabledChannel(t *testing.T) {
	env := localPeerEnv(t)

	page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
	for _, want := range []string{
		`<select id="ipv4_import" name="ipv4_import" class="mono" data-peer-channel="ipv4">`,
		`<select id="ipv4_export" name="ipv4_export" class="mono" data-peer-channel="ipv4">`,
		`<select id="ipv6_import" name="ipv6_import" class="mono" data-peer-channel="ipv6" disabled>`,
		`<select id="ipv6_export" name="ipv6_export" class="mono" data-peer-channel="ipv6" disabled>`,
		"The ipv6 channel is disabled",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the form should contain %q", want)
		}
	}
}

func TestAdaptivePeerChannelFilterIgnoresADisabledChannelsOptionsInARequest(t *testing.T) {
	env := localPeerEnv(t)

	rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
		"neighbor":    {"10.77.3.4"},
		"ipv6_import": {"all"},
	})
	assertSeeOther(t, rec, "save")
	if got := onlyPeerChange(t, storedDraft(t, env)).Channels; len(got) != 0 {
		t.Errorf("channels = %+v, want no change for the disabled ipv6 channel", got)
	}
}

func TestAdaptivePeerChannelFilterGreysOutAChannelTheDraftDisables(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfDualStack)
	adoptValidAdaptiveConfig(t, env)
	off := false
	saveTestDraft(t, env, localDrafts(t, env), configmap.Draft{Peers: []configmap.PeerDraft{{
		Name: "AS702_SR3_V6", Kind: configmap.ChangeUpdate,
		Channels: []configmap.ChannelDraft{{Family: "ipv6", Present: &off}},
	}}})

	page := env.do(t, "GET", "/peers/AS702_SR3_V6/edit", nil).Body.String()
	for _, want := range []string{
		`<select id="ipv4_import" name="ipv4_import" class="mono" data-peer-channel="ipv4">`,
		`<select id="ipv6_import" name="ipv6_import" class="mono" data-peer-channel="ipv6" disabled>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the form should contain %q", want)
		}
	}
}

func TestAdaptivePeerChannelFilterShowsOnlyAFreshDraft(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfTwoFilters)
	adoptValidAdaptiveConfig(t, env)
	saveTestDraft(t, env, localDrafts(t, env), configmap.Draft{Peers: []configmap.PeerDraft{{
		Name: "AS702_SR3_V4", Kind: configmap.ChangeUpdate,
		Channels: []configmap.ChannelDraft{{Family: "ipv4", Export: &configmap.ChannelFilterRef{Mode: configmap.FilterNamed, Name: "verizon_out"}}},
	}}})

	page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
	if want := `<option value="filter verizon_out" selected>`; !strings.Contains(page, want) {
		t.Errorf("the form should contain %q", want)
	}

	rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
		"neighbor":    {"10.77.3.3"},
		"ipv4_import": {"all"},
		"ipv4_export": {"filter verizon_out"},
	})
	assertSeeOther(t, rec, "save")
	channel := onlyPeerChange(t, storedDraft(t, env)).Channels
	if len(channel) != 1 || channel[0].Import == nil || channel[0].Import.Mode != configmap.FilterAll ||
		channel[0].Export == nil || channel[0].Export.Name != "verizon_out" {
		t.Errorf("channels = %+v, want the new import and the staged export", channel)
	}
}

func TestAdaptivePeerChannelFilterIgnoresAStaleDraft(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfTwoFilters)
	adoptValidAdaptiveConfig(t, env)
	if _, err := localDrafts(t, env).SaveDraft(configmap.Draft{Peers: []configmap.PeerDraft{{
		Name: "AS702_SR3_V4", Kind: configmap.ChangeUpdate,
		Channels: []configmap.ChannelDraft{{Family: "ipv4", Export: &configmap.ChannelFilterRef{Mode: configmap.FilterNamed, Name: "verizon_out"}}},
	}}}, strings.Repeat("a", 64)); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}

	page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
	block := regexp.MustCompile(`(?s)<label for="ipv4_export">.*?<select id="ipv4_export"`).FindString(page)
	if !strings.Contains(block, `<summary class="inherited-policy">Inherited by template verizon</summary>`) {
		t.Errorf("the form should show the files' export as inherited, got %q", block)
	}
	if strings.Contains(page, `<option value="filter verizon_out" selected>`) {
		t.Error("the stale draft reached the form")
	}
}

// The filter is read before the include, so every peer may reference it.
const adaptiveEntryMarkedFilter = `router id 10.99.0.1;
filter imp_TRANSIT_v4 {
  # birdy-channel: ipv4 import
  accept;
}
include "bgp.d/*.conf";
cli "/run/birdy/bird.ctl";
`

func channelFilterSelect(t *testing.T, page, input string) string {
	t.Helper()
	open := strings.Index(page, `<select id="`+input+`"`)
	if open < 0 {
		t.Fatalf("the page renders no select for %s", input)
	}
	closeAt := strings.Index(page[open:], "</select>")
	if closeAt < 0 {
		t.Fatalf("the select for %s is not closed", input)
	}
	return page[open : open+closeAt]
}

func TestAdaptivePeerFilterAssignmentIsDirectionNeutral(t *testing.T) {
	cases := []struct{ name, filterName, body string }{
		{"no marker", "plain_filter", "  accept;"},
		{"import-like name", "import_example", "  accept;"},
		{"export-like name", "export_example", "  accept;"},
		{"legacy import marker", "marked_import", "  # birdy-channel: ipv4 import\n  accept;"},
		{"legacy export marker", "marked_export", "  # birdy-channel: ipv6 export\n  accept;"},
		{"incomplete legacy marker", "legacy_incomplete", "  # birdy-channel: ipv4\n  accept;"},
		{"invalid legacy marker", "broken_marker", "  # birdy-channel: ipv9 sideways\n  accept;"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := localPeerEnv(t)
			entry := "router id 10.99.0.1;\nfilter " + tc.filterName + " {\n" + tc.body + "\n}\ninclude \"bgp.d/*.conf\";\ncli \"/run/birdy/bird.ctl\";\n"
			conf := "template bgp verizon {\n  local as 65547;\n  ipv4 {\n    import none;\n    export none;\n  };\n}\n" +
				"protocol bgp AS702_SR3_V4 from verizon {\n  source address 10.77.3.1;\n  neighbor 10.77.3.3 as 702;\n  ipv4 {\n    import none;\n    export none;\n  };\n}\n" +
				"protocol bgp AS702_USER {\n  local as 65547;\n  source address 10.77.3.1;\n  neighbor 10.77.3.4 as 702;\n  ipv4 {\n    import filter " + tc.filterName + ";\n    export none;\n  };\n}\n"
			writeAdaptiveFile(t, env.confPath, entry)
			writeAdaptiveFile(t, peerFile(env), conf)
			adoptValidAdaptiveConfig(t, env)

			page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
			for _, input := range []string{"ipv4_import", "ipv4_export", "ipv6_import", "ipv6_export"} {
				options := channelFilterSelect(t, page, input)
				if !strings.Contains(options, `<option value="filter `+tc.filterName+`">`) &&
					!strings.Contains(options, `<option value="filter `+tc.filterName+`" selected>`) {
					t.Errorf("the %s select should offer %s, got %s", input, tc.filterName, options)
				}
			}

			rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
				"neighbor":    {"10.77.3.3"},
				"ipv4_import": {"filter " + tc.filterName},
				"ipv4_export": {"filter " + tc.filterName},
			})
			assertSeeOther(t, rec, "save the filter in both directions")
			draft := storedDraft(t, env)
			channels := onlyPeerChange(t, draft).Channels
			wantRef := "filter " + tc.filterName
			if len(channels) != 1 || channels[0].Family != "ipv4" || refText(channels[0].Import) != wantRef || refText(channels[0].Export) != wantRef {
				t.Errorf("channels = %+v, want the same filter in both ipv4 directions", channels)
			}
			assertAdaptiveCandidateFile(t, env, draft.Changes, "bgp.d/verizon.conf",
				"protocol bgp AS702_SR3_V4 from verizon {\n  source address 10.77.3.1;\n  neighbor 10.77.3.3 as 702;\n  ipv4 {\n    import filter "+tc.filterName+";\n    export filter "+tc.filterName+";\n  };\n}")
			if got := readAdaptiveFile(t, env.confPath); got != entry {
				t.Errorf("the filter declaration changed:\n%s", got)
			}

			reopened := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
			for _, input := range []string{"ipv4_import", "ipv4_export"} {
				options := channelFilterSelect(t, reopened, input)
				if !strings.Contains(options, `<option value="`+wantRef+`" selected>`) {
					t.Errorf("the reopened %s select should keep %s, got %s", input, wantRef, options)
				}
			}
		})
	}
}

func TestAdaptivePeerCreateAssignsTheSameMarkedFilterInBothDirections(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, env.confPath, adaptiveEntryMarkedFilter)
	writeAdaptiveFile(t, peerFile(env), newPeerFilterTemplate("    import all;\n"))
	adoptValidAdaptiveConfig(t, env)

	rec := postNewPeerFilters(t, env, url.Values{
		"ipv4_import": {"filter imp_TRANSIT_v4"},
		"ipv4_export": {"filter imp_TRANSIT_v4"},
	})
	assertSeeOther(t, rec, "create the filter in both directions")
	draft := storedDraft(t, env)
	channels := onlyPeerChange(t, draft).Channels
	if len(channels) != 1 || channels[0].Family != "ipv4" || refText(channels[0].Import) != "filter imp_TRANSIT_v4" || refText(channels[0].Export) != "filter imp_TRANSIT_v4" {
		t.Errorf("channels = %+v, want the marked filter in both ipv4 directions", channels)
	}
	assertAdaptiveCandidateFile(t, env, draft.Changes, "bgp.d/verizon.conf",
		"  ipv4 {\n    import filter imp_TRANSIT_v4;\n    export filter imp_TRANSIT_v4;\n  };")
}
