package web

import (
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const newPeerFilterBlock = "protocol bgp AS64500_LAB from verizon {\n  neighbor 10.77.9.2 as 64500;\n"

func postNewPeerFilters(t *testing.T, env *testEnv, extra url.Values) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{
		"name": {"AS64500_LAB"}, "template": {"verizon"}, "neighbor": {"10.77.9.2"}, "remoteAS": {"64500"},
	}
	for key, values := range extra {
		form[key] = values
	}
	return postAdaptiveForm(t, env, "/peers/new", form)
}

// newPeerFilterTemplate states an export policy unless the channel brings one,
// because BIRD rejects an EBGP channel without it.
func newPeerFilterTemplate(channel string) string {
	if !strings.Contains(channel, "export") {
		channel += "    export none;\n"
	}
	return "protocol device {}\nfilter a_in { accept; }\nfilter b_out { accept; }\n" +
		"template bgp verizon {\n  local as 65547;\n  ipv4 {\n" + channel + "  };\n}\n"
}

func assertCreateChannels(t *testing.T, env *testEnv, want ...configmap.ChannelDraft) {
	t.Helper()
	got := onlyPeerChange(t, storedDraft(t, env)).Channels
	if len(got) != len(want) {
		t.Fatalf("channels = %+v, want %+v", got, want)
	}
	for at := range want {
		if got[at].Family != want[at].Family || refText(got[at].Import) != refText(want[at].Import) || refText(got[at].Export) != refText(want[at].Export) {
			t.Errorf("channel %d = %+v, want %+v", at, got[at], want[at])
		}
	}
}

func refText(ref *configmap.ChannelFilterRef) string {
	if ref == nil {
		return "<none>"
	}
	return ref.CanonicalText()
}

func named(name string) *configmap.ChannelFilterRef {
	return &configmap.ChannelFilterRef{Mode: configmap.FilterNamed, Name: name}
}

func TestAdaptivePeerCreateAFilledFilterSelectsItsChannel(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), newPeerFilterTemplate("    import filter a_in;\n"))
	adoptValidAdaptiveConfig(t, env)

	rec := postNewPeerFilters(t, env, url.Values{
		"channel":     {"ipv6", "ipv6"},
		"ipv4_export": {" filter   b_out "},
		"ipv6_import": {"all"},
		"ipv6_export": {"none"},
	})
	assertSeeOther(t, rec, "create")

	assertCreateChannels(t, env,
		configmap.ChannelDraft{Family: "ipv4", Export: named("b_out")},
		configmap.ChannelDraft{Family: "ipv6", Import: &configmap.ChannelFilterRef{Mode: configmap.FilterAll}, Export: &configmap.ChannelFilterRef{Mode: configmap.FilterNone}})
	assertAdaptiveCandidateFile(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf", newPeerFilterBlock+`  ipv4 {
    export filter b_out;
  };
  ipv6 {
    import all;
    export none;
  };
}`)
}

func TestAdaptivePeerCreateStagesIPv6ChannelRules(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), newPeerFilterTemplate("    import all;\n"))
	adoptValidAdaptiveConfig(t, env)

	rec := postAdaptiveForm(t, env, "/peers/new", url.Values{
		"name": {"EDGE_V6"}, "localAS": {"65000"}, "neighbor": {"2001:db8::2"}, "remoteAS": {"65001"},
		"ipv6_import": {"all"}, "ipv6_export": {"chain"}, "ipv6_export_default_action": {"reject"},
		"ipv6_export_rule_10_action": {"accept"}, "ipv6_export_rule_10_cond_0_kind": {"expression"},
		"ipv6_export_rule_10_cond_0_text": {"true"}, "ipv6_export_rule_10_act_0_kind": {"add-community"},
		"ipv6_export_rule_10_act_0_text": {"65000:42"},
		"ipv6_export_rule_2_action":      {"reject"}, "ipv6_export_rule_2_cond_0_kind": {"expression"},
		"ipv6_export_rule_2_cond_0_text": {"bgp_path.len > 64"},
	})
	assertSeeOther(t, rec, "create with IPv6 rules")
	draft := storedDraft(t, env)
	channels := onlyPeerChange(t, draft).Channels
	want := "if (bgp_path.len > 64) then reject;\n" +
		"if (true) then {\n  bgp_community.add((65000, 42));\n  accept;\n}\nreject;"
	if len(channels) != 1 || channels[0].ExportChain == nil || channels[0].ExportChain.Body != want {
		t.Fatalf("channels = %+v, want the IPv6 export rules in numeric order:\n%s", channels, want)
	}
	assertAdaptiveCandidateFile(t, env, draft.Changes, "bird.conf", `      if (bgp_path.len > 64) then reject;
      if (true) then {
        bgp_community.add((65000, 42));
        accept;
      }
      reject;`)
}

func TestAdaptivePeerCreateKeepsTheChannelWithoutAnOverride(t *testing.T) {
	cases := []struct {
		name  string
		typed url.Values
	}{
		{name: "empty fields", typed: url.Values{"channel": {"ipv4"}}},
		{name: "template filter spelled with other spacing", typed: url.Values{"ipv4_import": {"filter  a_in"}}},
		{name: "template filter on a ticked channel", typed: url.Values{"channel": {"ipv4"}, "ipv4_import": {"filter a_in"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := localPeerEnv(t)
			writeAdaptiveFile(t, peerFile(env), newPeerFilterTemplate("    import filter a_in;\n"))
			adoptValidAdaptiveConfig(t, env)

			assertSeeOther(t, postNewPeerFilters(t, env, tc.typed), "create")

			assertCreateChannels(t, env, configmap.ChannelDraft{Family: "ipv4"})
			assertAdaptiveCandidateFile(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf", newPeerFilterBlock+"  ipv4;\n}")
		})
	}
}

func TestAdaptivePeerCreateOverridesOnlyWhatDiffersFromTheTemplate(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), newPeerFilterTemplate("    import filter a_in;\n    export none;\n"))
	adoptValidAdaptiveConfig(t, env)

	rec := postNewPeerFilters(t, env, url.Values{"ipv4_import": {"filter a_in"}, "ipv4_export": {"all"}})
	assertSeeOther(t, rec, "create")

	assertCreateChannels(t, env, configmap.ChannelDraft{Family: "ipv4", Export: &configmap.ChannelFilterRef{Mode: configmap.FilterAll}})
}

func TestAdaptivePeerCreateRefusesAFilterTheTemplateLocks(t *testing.T) {
	cases := []struct {
		name         string
		config       string
		included     string
		lockedImport bool
		lockedExport bool
		malformed    bool
	}{
		{name: "commented inline filter", config: newPeerFilterTemplate("    import filter /* keep */ { accept; };\n    export none;\n"), lockedImport: true},
		{name: "plain inline filter", config: newPeerFilterTemplate("    import filter { accept; };\n    export none;\n")},
		{name: "plain where filter", config: newPeerFilterTemplate("    import where net.len > 8;\n    export none;\n")},
		{name: "duplicate statement", config: newPeerFilterTemplate("    import all;\n    import none;\n    export none;\n"), lockedImport: true},
		{name: "include in the template", config: "protocol device {}\nfilter b_out { accept; }\ntemplate bgp verizon {\n  local as 65547;\n  include \"extra.inc\";\n}\n", included: "ipv4 { import all; export none; };\n", lockedImport: true, lockedExport: true},
		{name: "unresolved chain", config: "protocol device {}\nfilter b_out { accept; }\ntemplate bgp verizon from missing_parent {\n  ipv4 { export none; };\n}\n", lockedImport: true, lockedExport: true, malformed: true},
	}
	for _, tc := range cases {
		for direction, locked := range map[string]bool{"import": tc.lockedImport, "export": tc.lockedExport} {
			t.Run(tc.name+" "+direction, func(t *testing.T) {
				env := localPeerEnv(t)
				writeAdaptiveFile(t, peerFile(env), tc.config)
				writeAdaptiveFile(t, filepath.Join(filepath.Dir(peerFile(env)), "extra.inc"), tc.included)
				if tc.malformed {
					adoptAdaptiveConfig(t, env)
				} else {
					adoptValidAdaptiveConfig(t, env)
				}

				rec := postNewPeerFilters(t, env, url.Values{"ipv4_" + direction: {"filter b_out"}})

				if !locked {
					assertSeeOther(t, rec, "create")
					channels := onlyPeerChange(t, storedDraft(t, env)).Channels
					if len(channels) != 1 || channels[0].Family != "ipv4" {
						t.Errorf("channels = %+v, want ipv4", channels)
					} else if direction == "import" && (channels[0].Import == nil || channels[0].Import.Name != "b_out") {
						t.Errorf("channels = %+v, want the ipv4 import override b_out", channels)
					} else if direction == "export" && (channels[0].Export == nil || channels[0].Export.Name != "b_out") {
						t.Errorf("channels = %+v, want the ipv4 export override b_out", channels)
					}
					return
				}
				page := rec.Body.String()
				if rec.Code != 200 || !strings.Contains(page, "The config updater refuses this block") {
					t.Errorf("code=%d, want the refused form", rec.Code)
				}
				if !strings.Contains(page, `<option value="filter b_out" selected>`) {
					t.Error("the refused form should keep the chosen value")
				}
				assertNoPeerDraft(t, env, "a locked "+direction)
			})
		}
	}
}

func TestAdaptivePeerCreateLockedTemplateStillTakesAnEmptyChannel(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), newPeerFilterTemplate("    import filter /* keep */ { accept; };\n"))
	adoptValidAdaptiveConfig(t, env)

	assertSeeOther(t, postNewPeerFilters(t, env, url.Values{"channel": {"ipv4"}}), "create")

	assertCreateChannels(t, env, configmap.ChannelDraft{Family: "ipv4"})
}

func TestAdaptivePeerCreateChecksTheFilterWhereTheBlockIsWritten(t *testing.T) {
	cases := []struct {
		name  string
		entry string
		peer  string
		want  bool
	}{
		{name: "filter below the template in its file", peer: "protocol device {}\ntemplate bgp verizon { local as 65547; ipv4 { export none; }; }\nfilter late_in { accept; }\n", want: true},
		{name: "filter above the include in the entry file", entry: "filter late_in { accept; }\n", peer: "protocol device {}\ntemplate bgp verizon { local as 65547; ipv4 { export none; }; }\n", want: true},
		{name: "filter below the include in the entry file", entry: "filter late_in { accept; }\n", peer: "protocol device {}\ntemplate bgp verizon { local as 65547; ipv4 { export none; }; }\n"},
		{name: "unknown filter", peer: "protocol device {}\ntemplate bgp verizon { local as 65547; ipv4 { export none; }; }\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := localPeerEnv(t)
			entry := adaptiveBirdConf
			switch tc.name {
			case "filter above the include in the entry file":
				entry = "router id 10.99.0.1;\n" + tc.entry + "include \"bgp.d/*.conf\";\n"
			case "filter below the include in the entry file":
				entry += tc.entry
			}
			writeAdaptiveFile(t, env.confPath, entry)
			writeAdaptiveFile(t, peerFile(env), tc.peer)
			adoptValidAdaptiveConfig(t, env)

			rec := postNewPeerFilters(t, env, url.Values{"ipv4_import": {"filter late_in"}})

			if tc.want {
				assertSeeOther(t, rec, "create")
				assertAdaptiveCandidateFile(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf", "    import filter late_in;")
				return
			}
			if rec.Code != 200 || !strings.Contains(rec.Body.String(), "The config updater refuses this block") {
				t.Errorf("code=%d, want the refused form", rec.Code)
			}
			assertNoPeerDraft(t, env, "an unresolved filter")
		})
	}
}

func TestAdaptivePeerCreateRefusesAMalformedFilter(t *testing.T) {
	env := localPeerEnv(t)

	rec := postNewPeerFilters(t, env, url.Values{"ipv4_import": {"filter"}, "ipv6_export": {"permit"}})

	page := rec.Body.String()
	if rec.Code != 200 || strings.Count(page, "Use all, none or filter NAME.") != 2 {
		t.Errorf("code=%d, want the form with an error beside both fields", rec.Code)
	}
	assertNoPeerDraft(t, env, "a malformed filter")
}

func TestPeerCreateWriterRefusesChannelsItCannotWriteSafely(t *testing.T) {
	cases := []struct {
		name  string
		draft func(*configmap.PeerDraft)
	}{
		{name: "locked template direction", draft: func(d *configmap.PeerDraft) {
			d.Channels = []configmap.ChannelDraft{{Family: "ipv4", Import: named("a_in")}}
		}},
		{name: "family twice", draft: func(d *configmap.PeerDraft) {
			d.Channels = []configmap.ChannelDraft{{Family: "ipv4"}, {Family: "ipv4"}}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := localPeerEnv(t)
			writeAdaptiveFile(t, peerFile(env), newPeerFilterTemplate("    import where /* keep */ net.len > 8;\n"))
			adoptValidAdaptiveConfig(t, env)
			source, err := env.srv.readAdaptiveConfig()
			if err != nil {
				t.Fatal(err)
			}
			neighbor, remoteAS := "10.77.9.2", int64(64500)
			peer := configmap.PeerDraft{Name: "AS64500_LAB", Kind: configmap.ChangeCreate, Template: "verizon", Neighbor: &neighbor, RemoteAS: &remoteAS}
			tc.draft(&peer)

			_, blockers, err := env.srv.adaptiveEdits(source.parsed, configmap.Draft{Peers: []configmap.PeerDraft{peer}})

			if err != nil || len(blockers) == 0 {
				t.Errorf("adaptiveEdits = (%v, %v), want a blocker", blockers, err)
			}
		})
	}
}

func TestAdaptivePeerCreateNamesTheEBGPDirectionNothingStates(t *testing.T) {
	const bare = "protocol device {}\nfilter a_in { accept; }\ntemplate bgp verizon {\n  local as 65547;\n%s  ipv4 {\n%s  };\n}\n"
	cases := []struct {
		name    string
		config  string
		form    url.Values
		refused []string
	}{
		{name: "both missing", config: fmt.Sprintf(bare, "", ""), form: url.Values{"channel": {"ipv4"}}, refused: []string{"ipv4 import", "ipv4 export"}},
		{name: "one typed", config: fmt.Sprintf(bare, "", ""), form: url.Values{"ipv4_import": {"filter a_in"}}, refused: []string{"ipv4 export"}},
		{name: "family the template lacks", config: fmt.Sprintf(bare, "", "    import all;\n    export none;\n"), form: url.Values{"channel": {"ipv6"}}, refused: []string{"ipv6 import", "ipv6 export"}},
		{name: "both typed", config: fmt.Sprintf(bare, "", ""), form: url.Values{"ipv4_import": {"filter a_in"}, "ipv4_export": {"none"}}},
		{name: "opposite direction inherited", config: fmt.Sprintf(bare, "", "    export none;\n"), form: url.Values{"ipv4_import": {"all"}}},
		{name: "opposite direction inherited inline", config: fmt.Sprintf(bare, "", "    export filter { reject; };\n"), form: url.Values{"ipv4_import": {"all"}}},
		{name: "ibgp keeps its defaults", config: fmt.Sprintf(bare, "", ""), form: url.Values{"channel": {"ipv4"}, "remoteAS": {"65547"}}},
		{name: "local as is an expression", config: "define my_as = 65547;\n" + strings.Replace(fmt.Sprintf(bare, "", ""), "65547", "my_as", 1), form: url.Values{"channel": {"ipv4"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := localPeerEnv(t)
			writeAdaptiveFile(t, peerFile(env), tc.config)
			adoptValidAdaptiveConfig(t, env)

			rec := postNewPeerFilters(t, env, tc.form)

			if len(tc.refused) == 0 {
				assertSeeOther(t, rec, "create")
				if tc.name != "local as is an expression" {
					assertAdaptiveCandidateFile(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf", "protocol bgp AS64500_LAB from verizon")
				}
				return
			}
			page := rec.Body.String()
			if rec.Code != 200 || strings.Count(page, "rejects an eBGP channel without an explicit policy") != len(tc.refused) {
				t.Errorf("code=%d, want one blocker per missing direction %v", rec.Code, tc.refused)
			}
			for _, field := range tc.refused {
				if !strings.Contains(page, "AS64500_LAB "+field+":") {
					t.Errorf("the refusal does not name %q", field)
				}
			}
			assertNoPeerDraft(t, env, "an eBGP channel without a policy")
		})
	}
}

func TestBird3RejectsAnEBGPChannelWithoutAPolicy(t *testing.T) {
	bin := os.Getenv("BIRDY_TEST_BIRD_BINARY")
	if bin == "" {
		t.Skip("BIRDY_TEST_BIRD_BINARY names no checker")
	}
	path := filepath.Join(t.TempDir(), "bird.conf")
	config := "router id 10.99.0.1;\ntemplate bgp verizon { local as 65547; }\n" +
		"protocol bgp p from verizon { neighbor 10.77.9.2 as 64500; ipv4; }\n"
	writeAdaptiveFile(t, path, config)
	out, err := exec.Command(bin, "-p", "-c", path).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "EBGP requires explicit import policy") {
		t.Errorf("bird -p = (%v, %s), want the missing import policy refused", err, out)
	}
}

// The form follows the template select without a round trip, so the classification of
// each direction has to be right: a named or plain inline filter is overridable, a
// commented one is locked, and a family the template does not have must not look locked.
func TestAdaptivePeerCreateClassifiesWhatEachTemplateSupplies(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), newPeerFilterTemplate("    import filter a_in;\n    export filter { reject; };\n"))
	adoptValidAdaptiveConfig(t, env)

	states := env.srv.adaptivePeerNewForm().TemplateStates
	want := map[string]adaptiveNewPeerTemplateState{
		"verizon": {Inherit: []string{"ipv4_import", "ipv4_export"}},
	}
	if !reflect.DeepEqual(states, want) {
		t.Errorf("template states = %+v, want %+v", states, want)
	}
}

const adaptiveCreateMarkedFilters = `router id 10.99.0.1;
filter imp_v4 {
  # birdy-channel: ipv4 import
  accept;
}
filter out_v6 {
  # birdy-channel: ipv6 export
  accept;
}
include "bgp.d/*.conf";
cli "/run/birdy/bird.ctl";
`

func TestAdaptivePeerCreateOffersOnlyTheFiltersOfTheChannel(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, env.confPath, adaptiveCreateMarkedFilters)
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", "/peers/new", nil).Body.String()
	for _, want := range []struct{ input, option string }{
		{"ipv4_import", `<option value="filter imp_v4">`},
		{"ipv6_export", `<option value="filter out_v6">`},
	} {
		if options := channelFilterSelect(t, page, want.input); !strings.Contains(options, want.option) {
			t.Errorf("the %s select should offer the filter of its channel, got %s", want.input, options)
		}
	}
	for _, unwanted := range []struct{ input, filter string }{
		{"ipv4_import", "out_v6"},
		{"ipv6_export", "imp_v4"},
	} {
		if options := channelFilterSelect(t, page, unwanted.input); strings.Contains(options, unwanted.filter) {
			t.Errorf("the %s select should hide a filter of another channel, got %s", unwanted.input, options)
		}
	}
}

// A keep-filtered statement lives inside a channel, so the box that declares the family
// has to show it. The box stays family-specific: a v6-only peer must not declare ipv4.
func TestAdaptivePeerCreateKeepFilteredDeclaresItsChannel(t *testing.T) {
	env := localPeerEnv(t)

	rec := postNewPeerFilters(t, env, url.Values{"neighbor": {"10.77.9"}, "ipv6_keep_filtered": {"1"}})

	page := rec.Body.String()
	if !strings.Contains(page, `<input type="checkbox" name="channel" value="ipv6" checked>`) {
		t.Error("keep filtered should declare the ipv6 channel")
	}
	if strings.Contains(page, `<input type="checkbox" name="channel" value="ipv4" checked>`) {
		t.Error("declaring ipv6 must leave ipv4 undeclared")
	}
}

// An import limit lives inside its channel, so typing one selects the family and the
// block states the number.
func TestAdaptivePeerCreateStagesAnImportLimit(t *testing.T) {
	env := localPeerEnv(t)

	rec := postNewPeerFilters(t, env, url.Values{"ipv4_import_limit": {"5000"}})
	assertSeeOther(t, rec, "create")

	channel := onlyPeerChange(t, storedDraft(t, env)).Channels
	if len(channel) != 1 || channel[0].Family != "ipv4" || channel[0].ImportLimit == nil || *channel[0].ImportLimit != 5000 {
		t.Errorf("channels = %+v, want the ipv4 import limit only", channel)
	}
	assertAdaptiveCandidateFile(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf", newPeerFilterBlock+`  ipv4 {
    import limit 5000;
  };
}`)
}

// A template limit can be overridden: an action the operator picks decides, and an empty
// one keeps the action the template states, because BIRD would otherwise apply its
// default, disable, to the plain number.
func TestAdaptivePeerCreateCarriesTheTemplateLimitAction(t *testing.T) {
	cases := []struct {
		name   string
		form   url.Values
		want   string
		action string
	}{
		{name: "no action chosen", form: url.Values{"ipv4_import_limit": {"6000"}}, want: "    import limit 6000 action warn;\n"},
		{name: "an action chosen", form: url.Values{"ipv4_import_limit": {"6000"}, "ipv4_import_limit_action": {"block"}},
			want: "    import limit 6000 action block;\n", action: "block"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			env := localPeerEnv(t)
			writeAdaptiveFile(t, peerFile(env), newPeerFilterTemplate("    import filter a_in;\n    export none;\n    import limit 5000 action warn;\n"))
			adoptValidAdaptiveConfig(t, env)

			assertSeeOther(t, postNewPeerFilters(t, env, test.form), "create")
			draft := storedDraft(t, env)
			channel := onlyPeerChange(t, draft).Channels
			if len(channel) != 1 || channel[0].ImportLimit == nil || *channel[0].ImportLimit != 6000 {
				t.Fatalf("channels = %+v, want the ipv4 import limit of 6000", channel)
			}
			if test.action == "" && channel[0].ImportLimitAction != nil {
				t.Errorf("draft action = %q, want none so the template's action stays", *channel[0].ImportLimitAction)
			}
			if test.action != "" && (channel[0].ImportLimitAction == nil || *channel[0].ImportLimitAction != test.action) {
				t.Errorf("draft action = %v, want %q", channel[0].ImportLimitAction, test.action)
			}
			assertAdaptiveCandidateFile(t, env, draft.Changes, "bgp.d/verizon.conf", newPeerFilterBlock+`  ipv4 {
`+test.want+`  };
}`)
		})
	}
}

// A channel option declares its family even unticked, because it can only live inside a
// channel: the create stages next hop self, an explicit keep filtered off and the three
// route limits with their actions.
func TestAdaptivePeerCreateStagesChannelOptionsAndLimits(t *testing.T) {
	env := localPeerEnv(t)
	page := env.do(t, "GET", "/peers/new", nil).Body.String()
	for _, want := range []string{
		`<select id="ipv4_next_hop_self" name="ipv4_next_hop_self" class="mono" data-channel-option>`,
		`<select id="ipv4_keep_filtered" name="ipv4_keep_filtered" class="mono" data-channel-option>`,
		`<input type="text" id="ipv4_receive_limit" name="ipv4_receive_limit" class="mono" value="" autocomplete="off" placeholder="routes, or off" data-channel-limit>`,
		`<select id="ipv6_export_limit_action" name="ipv6_export_limit_action" data-channel-action>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the create form should contain %q", want)
		}
	}

	form := url.Values{
		"name": {"AS64500_LAB"}, "template": {"verizon"}, "neighbor": {"10.77.9.2"}, "remoteAS": {"64500"},
		"ipv4_next_hop_self": {"ebgp"}, "ipv4_keep_filtered": {"off"},
		"ipv4_import_limit": {"1000"}, "ipv4_import_limit_action": {"warn"},
		"ipv4_receive_limit": {"2000"}, "ipv4_receive_limit_action": {"block"},
		"ipv4_export_limit": {"off"},
	}
	const channel = `  ipv4 {
    import limit 1000 action warn;
    receive limit 2000 action block;
    export limit off;
    next hop self ebgp;
    import keep filtered off;
  };
}`
	preview := postNewPeerPreview(t, env, form)
	if preview.Err != "" || preview.File != "bgp.d/verizon.conf" || !strings.Contains(preview.Preview, channel) {
		t.Fatalf("preview = %+v, want the new block with:\n%s", preview, channel)
	}
	assertNoPeerDraft(t, env, "the preview of a block with channel options")

	assertSeeOther(t, postNewPeerFilters(t, env, form), "create")
	draft := storedDraft(t, env)
	channelDraft := onlyPeerChange(t, draft).Channels
	if len(channelDraft) != 1 || channelDraft[0].Family != "ipv4" {
		t.Fatalf("channels = %+v, want the ipv4 channel only", channelDraft)
	}
	staged := channelDraft[0]
	if staged.NextHopSelf == nil || *staged.NextHopSelf != "ebgp" {
		t.Errorf("next hop self = %v, want ebgp", staged.NextHopSelf)
	}
	if staged.SetImportKeepFiltered == nil || *staged.SetImportKeepFiltered {
		t.Errorf("keep filtered = %v, want an explicit off", staged.SetImportKeepFiltered)
	}
	if limit := staged.LimitDraft("receive"); limit.Value == nil || *limit.Value != 2000 || limit.Action == nil || *limit.Action != "block" {
		t.Errorf("receive limit = %+v, want 2000 with the action block", limit)
	}
	if !staged.ExportLimitOff {
		t.Error("export limit = off, want the explicit off")
	}
	assertAdaptiveCandidateFile(t, env, draft.Changes, "bgp.d/verizon.conf", newPeerFilterBlock+channel)
}
