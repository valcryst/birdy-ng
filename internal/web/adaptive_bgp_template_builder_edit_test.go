package web

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const templateEditFixture = `define LOCAL_AS = 65547;
ipv4 table transit4;
flow4 table flows4;

` + adaptivePeerConf + `
filter late_v4 { accept; }

template bgp inherited from verizon {
  local as LOCAL_AS;
  graceful restart; # RFC 4724
  deterministic med yes;
  med metric on;
  igp metric off;
  multihop;
  description "Transit";
  authentication md5;
  password "template-test-secret";
  ipv4 {
    table transit4;
    import filter { if net ~ [ 192.0.2.0/24+ ] then reject; else accept; };
    export    filter late_v4;
    next hop address 192.0.2.1;
    import limit 100;
    rpki reload off;
  };
  flow4 { table flows4; validate off; import none; export none; };
  ipv6;
}
`

func TestBGPTemplateBuilderEditRoundTrip(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), templateEditFixture)
	adoptValidAdaptiveConfig(t, env)
	const path = "/peers/templates/inherited/edit"
	page := env.do(t, "GET", path, nil).Body.String()
	for _, want := range []string{
		`value="LOCAL_AS"`, `name="deterministicMed"`, `value="64"`, `value="transit4"`, `value="192.0.2.1"`,
		`value="chain" selected`, `value="disable" selected`,
		`data-channel-card="flow4"`, `template bgp inherited from verizon {`,
		`id="name" name="name" class="mono" value="inherited"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("edit page lacks %q", want)
		}
	}
	if strings.Contains(page, `<span class="hint">Config file</span>`) {
		t.Error("the edit page still shows the redundant config file field")
	}
	if strings.Contains(page, "template-test-secret") {
		t.Fatal("an existing password reached the edit page")
	}
	if strings.Contains(page, `value="late_v4" data-visible-in=","`) {
		t.Fatal("edit picker ignored the template's actual location")
	}

	form := builderForm(
		"localAS", "LOCAL_AS", "gracefulRestart", "on", "deterministicMed", "on", "multihop", "64",
		"ipv4_channel", "1", "ipv4_table", "transit4", "ipv4_import_mode", "chain",
		"ipv4_import_rule_0_action", "reject", "ipv4_import_default_action", "accept",
		"ipv4_import_rule_0_cond_0_kind", "expression", "ipv4_import_rule_0_cond_0_text", "net ~ [ 192.0.2.0/24+ ]",
		"ipv4_export_mode", "filter", "ipv4_export_filter", "late_v4", "ipv4_next_hop_address", "192.0.2.1",
		"ipv4_import_limit", "100", "ipv4_import_limit_action", "disable",
		"flow4_channel", "1", "flow4_table", "flows4", "flow4_import_mode", "none", "flow4_export_mode", "none",
		"ipv6_channel", "1",
	)
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "no change")
	if _, present, err := localDrafts(t, env).CurrentDraft(); err != nil || present {
		t.Fatalf("no-op left a draft: present=%v err=%v", present, err)
	}

	form.Set("deterministicMed", "off")
	form.Set("ipv4_import_rule_0_action", "accept")
	form.Set("ipv4_import_default_action", "reject")
	form.Set("draftView", shownDraftView(t, env, path))
	var preview bgpTemplatePreviewResp
	if err := json.Unmarshal(env.do(t, "POST", path+"/preview", form).Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.Err != "" || len(preview.Fields) > 0 || !strings.Contains(preview.Preview, "deterministic med off;") ||
		preview.Block == nil || !strings.HasPrefix(*preview.Block, "template bgp inherited from verizon {") ||
		strings.Contains(*preview.Block, "template-test-secret") ||
		preview.File != "bgp.d/verizon.conf" {
		t.Fatalf("edit preview = %+v", preview)
	}
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "stage")
	changes := storedDraft(t, env).Changes
	if strings.Contains(changes.BGPTemplates[0].Body, "template-test-secret") {
		t.Fatal("an unchanged password reached the draft")
	}
	want := strings.Replace(templateEditFixture, "deterministic med yes;", "deterministic med off;", 1)
	want = strings.Replace(want, "import filter { if net ~ [ 192.0.2.0/24+ ] then reject; else accept; };", `import filter {
      if (net ~ [ 192.0.2.0/24+ ]) then accept;
      reject;
    };`, 1)
	assertAdaptiveCandidateExact(t, env, changes, "bgp.d/verizon.conf", want)
	if page := env.do(t, "GET", path, nil).Body.String(); !strings.Contains(page, `name="ipv4_import_rule_0_action"`) {
		t.Fatal("edit page did not reload the staged filter")
	}

	form.Set("deterministicMed", "on")
	form.Set("flow4_remove", "1")
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "stage again")
	want = strings.Replace(want, "deterministic med off;", "deterministic med on;", 1)
	want = strings.Replace(want, "flow4 { table flows4; validate off; import none; export none; };", "", 1)
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf", want)
}

func optionTag(options, value string) (string, bool) {
	at := strings.Index(options, `<option value="`+value+`"`)
	if at < 0 {
		return "", false
	}
	end := strings.Index(options[at:], ">")
	if end < 0 {
		return "", false
	}
	return options[at : at+end+1], true
}

func filterOptionOffered(options, filterName string) bool {
	tag, ok := optionTag(options, "filter "+filterName)
	return ok && !strings.Contains(tag, "hidden") && !strings.Contains(tag, "disabled")
}

func filterOptionSelected(options, filterName string) bool {
	tag, ok := optionTag(options, "filter "+filterName)
	return ok && strings.Contains(tag, " selected")
}

func TestBGPTemplateBuilderEditAssignsMarkedFiltersInBothDirections(t *testing.T) {
	cases := []struct{ name, filterName, body string }{
		{"no marker", "plain_filter", "  accept;"},
		{"import-like name", "import_example", "  accept;"},
		{"export-like name", "export_example", "  accept;"},
		{"legacy import marker", "marked_import", "  # birdy-channel: ipv4 import\n  accept;"},
		{"legacy export marker", "marked_export", "  # birdy-channel: ipv6 export\n  accept;"},
		{"invalid legacy marker", "broken_marker", "  # birdy-channel: ipv9 sideways\n  accept;"},
	}
	const path = "/peers/templates/edge/edit"
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := localPeerEnv(t)
			entry := "router id 10.99.0.1;\nfilter " + tc.filterName + " {\n" + tc.body + "\n}\ninclude \"bgp.d/*.conf\";\ncli \"/run/birdy/bird.ctl\";\n"
			conf := "template bgp edge {\n  local as 65547;\n  ipv4 {\n    import none;\n    export none;\n  };\n}\n" +
				"protocol bgp AS702_USER {\n  local as 65547;\n  neighbor 10.77.3.4 as 702;\n  ipv4 {\n    import filter " + tc.filterName + ";\n    export none;\n  };\n}\n"
			writeAdaptiveFile(t, env.confPath, entry)
			writeAdaptiveFile(t, peerFile(env), conf)
			adoptValidAdaptiveConfig(t, env)

			page := env.do(t, "GET", path, nil).Body.String()
			for _, input := range []string{"ipv4_import_mode", "ipv4_export_mode", "ipv6_import_mode", "ipv6_export_mode"} {
				options := channelFilterSelect(t, page, input)
				if !filterOptionOffered(options, tc.filterName) {
					t.Errorf("the %s select should offer %s, got %s", input, tc.filterName, options)
				}
			}

			rec := postAdaptiveForm(t, env, path, builderForm(
				"localAS", "65547",
				"ipv4_import_mode", "filter", "ipv4_import_filter", tc.filterName,
				"ipv4_export_mode", "filter", "ipv4_export_filter", tc.filterName,
			))
			assertSeeOther(t, rec, "save the template filter in both directions")
			draft := storedDraft(t, env)
			if len(draft.Changes.BGPTemplates) != 1 {
				t.Fatalf("draft changes = %+v, want one template change", draft.Changes)
			}
			assertAdaptiveCandidateFile(t, env, draft.Changes, "bgp.d/verizon.conf",
				"    import filter "+tc.filterName+";\n    export filter "+tc.filterName+";")
			if got := readAdaptiveFile(t, env.confPath); got != entry {
				t.Errorf("the filter declaration changed:\n%s", got)
			}

			reopened := env.do(t, "GET", path, nil).Body.String()
			for _, input := range []string{"ipv4_import_mode", "ipv4_export_mode"} {
				options := channelFilterSelect(t, reopened, input)
				if !filterOptionSelected(options, tc.filterName) {
					t.Errorf("the reopened %s select should keep %s, got %s", input, tc.filterName, options)
				}
			}
		})
	}
}

func TestBGPTemplateBuilderPreservesCommentedPolicy(t *testing.T) {
	const path = "/peers/templates/commented/edit"
	const block = `template bgp commented {
  ipv4 {
    import filter {
      # keep this note
      accept;
    };
  };
}
`
	original := adaptivePeerConf + "\n" + block

	t.Run("an unrelated edit keeps the comments", func(t *testing.T) {
		env := localPeerEnv(t)
		writeAdaptiveFile(t, peerFile(env), original)
		adoptValidAdaptiveConfig(t, env)

		page := env.do(t, "GET", path, nil).Body.String()
		if !strings.Contains(page, "Use BIRD block to edit this policy without losing its comments.") {
			t.Error("the edit page should say the commented policy is locked")
		}
		assertSeeOther(t, postAdaptiveForm(t, env, path, builderForm("deterministicMed", "on")), "stage unrelated change")
		want := strings.Replace(original, "    };\n  };\n}\n", "    };\n  };\n  deterministic med on;\n}\n", 1)
		assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf", want)
	})

	t.Run("changing the policy is refused", func(t *testing.T) {
		env := localPeerEnv(t)
		writeAdaptiveFile(t, peerFile(env), original)
		adoptValidAdaptiveConfig(t, env)

		rec := postAdaptiveForm(t, env, path, builderForm(
			"ipv4_import_mode", "chain",
			"ipv4_import_default_action", "reject",
		))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Use BIRD block to edit a policy that contains comments.") {
			t.Fatalf("code=%d, want the commented policy refused", rec.Code)
		}
		if _, present, err := localDrafts(t, env).CurrentDraft(); err != nil || present {
			t.Fatalf("a refused policy edit left a draft: present=%v err=%v", present, err)
		}
	})
}

func TestBGPTemplateEditRenamesTemplateAndItsPeers(t *testing.T) {
	env := localPeerEnv(t)
	const path = "/peers/templates/verizon/edit"
	page := env.do(t, "GET", path, nil).Body.String()
	if !strings.Contains(page, `id="name" name="name" class="mono" value="verizon"`) {
		t.Fatal("the edit page does not offer the template name for editing")
	}
	if strings.Contains(page, `<span class="hint">Config file</span>`) {
		t.Fatal("the edit page still shows the redundant config file field")
	}

	form := url.Values{
		"mode":  {builderModeSource},
		"block": {"template bgp upstream {\n  local as 65547;\n  multihop 2;\n  ipv4 {\n    import filter verizon_in;\n    export none;\n  };\n}"},
	}
	form.Set("draftView", shownDraftView(t, env, path))
	preview := decodePreview[bgpTemplatePreviewResp](t, env.do(t, "POST", path+"/preview", form).Body.String())
	if preview.Err != "" || preview.File != "bgp.d/verizon.conf" ||
		!strings.Contains(preview.Preview, "template bgp upstream {") ||
		preview.Block == nil || !strings.HasPrefix(*preview.Block, "template bgp upstream {") {
		t.Fatalf("rename preview = %+v", preview)
	}
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "stage rename")
	changes := storedDraft(t, env).Changes
	if len(changes.BGPTemplates) != 1 || changes.BGPTemplates[0].SetName == nil || *changes.BGPTemplates[0].SetName != "upstream" {
		t.Fatalf("staged rename = %+v", changes.BGPTemplates)
	}
	want := strings.Replace(strings.Replace(adaptivePeerConf, "template bgp verizon {", "template bgp upstream {", 1), "from verizon {", "from upstream {", 1)
	assertAdaptiveCandidateExact(t, env, changes, "bgp.d/verizon.conf", want)
}

func TestBGPTemplateBuilderKeepsExistingChannelsUnlessTurnedOff(t *testing.T) {
	env := localPeerEnv(t)
	const path = "/peers/templates/keepchannels/edit"
	const block = `template bgp keepchannels {
  ipv4 {
    import filter { accept; };
    import limit 100 action warn;
    rpki reload off;
  };
  ipv6;
}`
	original := adaptivePeerConf + "\n" + block + "\n"
	writeAdaptiveFile(t, peerFile(env), original)
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", path, nil).Body.String()
	for _, want := range []string{
		`name="ipv4_channel" value="1" checked data-channel-toggle`,
		`name="ipv6_channel" value="1" checked data-channel-toggle`,
		`name="ipv4_existing"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("edit page lacks %q", want)
		}
	}

	form := builderForm(
		"deterministicMed", "on",
		"ipv4_import_mode", "chain", "ipv4_import_default_action", "accept",
		"ipv4_import_limit", "100", "ipv4_import_limit_action", "warn",
	)
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "stage without removing channels")
	want := strings.Replace(original, "  ipv6;\n}", "  ipv6;\n  deterministic med on;\n}", 1)
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf", want)

	remove := builderForm("deterministicMed", "on", "ipv4_existing", "1", "ipv6_existing", "1", "ipv6_channel", "1", "ipv4_import_limit", "100")
	assertSeeOther(t, postAdaptiveForm(t, env, path, remove), "stage channel removal")
	want = strings.Replace(want, "  ipv4 {\n    import filter { accept; };\n    import limit 100 action warn;\n    rpki reload off;\n  };\n", "  \n", 1)
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf", want)
}

func TestBGPTemplateBuilderReadsLimitOff(t *testing.T) {
	env := localPeerEnv(t)
	const path = "/peers/templates/limitoff/edit"
	const block = `template bgp limitoff {
  ipv4 {
    import limit off;
  };
}`
	original := adaptivePeerConf + "\n" + block + "\n"
	writeAdaptiveFile(t, peerFile(env), original)
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", path, nil).Body.String()
	if !strings.Contains(page, `id="ipv4_import_limit" name="ipv4_import_limit" class="mono control-number" value="off"`) {
		t.Error("edit page does not show the off limit")
	}
	if strings.Contains(page, "An existing option cannot be changed in Builder. Use BIRD block.") {
		t.Error("limit off is shadowed in Builder")
	}
	assertSeeOther(t, postAdaptiveForm(t, env, path, builderForm("deterministicMed", "on", "ipv4_import_limit", "off")), "stage unrelated change")
	want := strings.Replace(original, "    import limit off;\n  };\n}", "    import limit off;\n  };\n  deterministic med on;\n}", 1)
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf", want)
}

func TestBGPTemplateBlockEditChangesTheParent(t *testing.T) {
	env := localPeerEnv(t)
	original := adaptivePeerConf + "\ntemplate bgp child from verizon {\n  multihop 3;\n}\n"
	writeAdaptiveFile(t, peerFile(env), original)
	adoptValidAdaptiveConfig(t, env)
	const path = "/peers/templates/child/edit"

	block := "# standalone\ntemplate bgp child {\n  multihop 3;\n}"
	assertSeeOther(t, postAdaptiveForm(t, env, path, url.Values{"mode": {builderModeSource}, "block": {block}}), "detach the parent")
	want := strings.Replace(original, "template bgp child from verizon {", "# standalone\ntemplate bgp child {", 1)
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf", want)

	if page := env.do(t, "GET", path, nil).Body.String(); !strings.Contains(page, ">"+block+"</textarea>") {
		t.Error("reopening lost the declaration as typed")
	}
	assertSeeOther(t, postAdaptiveForm(t, env, path, builderForm("name", "child", "multihop", "4")), "edit the options in Builder")
	want = strings.Replace(want, "multihop 3;", "multihop 4;", 1)
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf", want)
}

func TestBGPTemplateBuilderKeepsPendingPassword(t *testing.T) {
	for _, existing := range []bool{false, true} {
		name := "add"
		if existing {
			name = "replace"
		}
		t.Run(name, func(t *testing.T) {
			env := localPeerEnv(t)
			const path = "/peers/templates/credential_test/edit"
			const head = "template bgp credential_test {\n  authentication md5;\n"
			const first = `  password "saved-password";` + "\n"
			const next = `  password "staged-password";` + "\n"
			base := head
			if existing {
				base += first
			}
			writeAdaptiveFile(t, peerFile(env), adaptivePeerConf+"\n"+base+"}\n")
			adoptValidAdaptiveConfig(t, env)
			assertSeeOther(t, postAdaptiveForm(t, env, path, url.Values{
				"mode": {builderModeSource}, "block": {head + next + "}"},
			}), "stage password")
			edit := builderForm("deterministicMed", "on", "draftView", shownDraftView(t, env, path))
			rec := env.do(t, "POST", path+"/preview", edit)
			if body := rec.Body.String(); strings.Contains(body, "staged-password") || !strings.Contains(body, "********") || !strings.Contains(body, "deterministic med on;") {
				t.Fatal("preview did not mask the pending password and retain the new option")
			}
			assertSeeOther(t, postAdaptiveForm(t, env, path, edit), "stage independent edit")
			assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf",
				adaptivePeerConf+"\n"+head+next+"  deterministic med on;\n}\n")
		})
	}
}

func TestBGPTemplateBuilderKeepsUnchangedDirectionFormatting(t *testing.T) {
	env := localPeerEnv(t)
	const path = "/peers/templates/formatting/edit"
	const block = "template bgp formatting {\n  ipv4 {\n    import filter {\n      accept;\n    };\n    export   none;\n  };\n}"
	original := adaptivePeerConf + "\n" + block + "\n"
	writeAdaptiveFile(t, peerFile(env), original)
	adoptValidAdaptiveConfig(t, env)
	assertSeeOther(t, postAdaptiveForm(t, env, path, builderForm(
		"ipv4_channel", "1", "ipv4_import_mode", "chain", "ipv4_import_default_action", "accept", "ipv4_export_mode", "none", "deterministicMed", "on",
	)), "stage builder edit")
	want := strings.Replace(original, "    export   none;\n  };\n}", "    export   none;\n  };\n  deterministic med on;\n}", 1)
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf", want)
}

func TestBGPTemplateBuilderNamesWhatTheParentSupplies(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConf+"\ntemplate bgp child from verizon {\n  passive;\n}\n")
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", "/peers/templates/child/edit", nil).Body.String()
	for _, want := range []string{"Template verizon sets 2.", "Template verizon sets filter verizon_in.", `data-channel-card="ipv4" data-inherited`, `placeholder="65547"`} {
		if !strings.Contains(page, want) {
			t.Errorf("edit page lacks %q", want)
		}
	}
}

func TestBGPTemplateBuilderReadsTheMultihopChoice(t *testing.T) {
	cases := []struct {
		name, mode, hops, body, problem string
	}{
		{name: "hop count", mode: "on", hops: "3", body: "  multihop 3;"},
		{name: "direct", mode: "direct", hops: "3", body: "  direct;"},
		{name: "default drops the number left behind", hops: "3"},
		{name: "on without a number", mode: "on", problem: "Enter the hop count."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body, problems := parseBGPTemplateBuilder(builderForm("mode", "builder", "multihopMode", tc.mode, "multihop", tc.hops)).body(bgpTemplateCatalog{}, "")
			if body != tc.body || problems.byField()["multihop"] != tc.problem {
				t.Errorf("body = %q, problems = %v, want %q and %q", body, problems, tc.body, tc.problem)
			}
		})
	}
}
