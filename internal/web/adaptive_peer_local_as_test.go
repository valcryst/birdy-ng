package web

import (
	"net/url"
	"strings"
	"testing"
)

func TestAdaptivePeerEditShowsTheLocalASItInherits(t *testing.T) {
	env := localPeerEnv(t)

	page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
	if want := `name="localAS" class="mono" value="" placeholder="65547"`; !strings.Contains(page, want) {
		t.Errorf("the form should offer the local AS with the inherited one as placeholder: %s", want)
	}
	if !strings.Contains(page, "Leave it empty to use 65547 from template verizon.") {
		t.Error("the local AS should name the template it comes from")
	}
}

func TestAdaptivePeerLocalASFollowsTheChosenTemplate(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), `define EDGE_AS = 64496;
template bgp edge { local as EDGE_AS; }
template bgp core { local as 64500; }
protocol bgp a from edge {
  neighbor 192.0.2.2 as 64500;
  enforce first as on;
}
`)
	adoptValidAdaptiveConfig(t, env)
	const path = "/peers/a/edit"

	if page := env.do(t, "GET", path, nil).Body.String(); !strings.Contains(page, `placeholder="EDGE_AS (64496)"`) {
		t.Error("the form should show the number behind the define")
	}
	form := url.Values{"neighbor": {"192.0.2.2"}, "template": {"core"}}
	rec := postAdaptiveForm(t, env, path, form)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Enforce first AS is valid on an eBGP session only") {
		t.Fatalf("save = %d, want the check to use the local AS of the new template", rec.Code)
	}
	if page := rec.Body.String(); !strings.Contains(page, `placeholder="64500"`) || !strings.Contains(page, "64500 from template core.") {
		t.Error("the refused form should show the local AS of the new template")
	}
	form.Set("enforceFirstAS", "")
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "save without the eBGP option")
}

func TestAdaptivePeerChannelsFollowTheChosenTemplate(t *testing.T) {
	env := localPeerEnv(t)
	conf := `template bgp v4 { local as 64496; ipv4 { import all; export none; }; }
template bgp v6 { local as 64496; ipv6 { import all; export none; }; }
protocol bgp a from v4 {
  neighbor 192.0.2.2 as 64496;
}
`
	writeAdaptiveFile(t, peerFile(env), conf)
	adoptValidAdaptiveConfig(t, env)

	// ipv6 comes with the new template, so its option is a change; ipv4 leaves with the old
	// one, so its posted option is not.
	assertSeeOther(t, postAdaptiveForm(t, env, "/peers/a/edit", url.Values{
		"neighbor": {"192.0.2.2"}, "template": {"v6"}, "ipv6_next_hop_self": {"on"},
		"channel_ipv4": {"off"}, "ipv4_next_hop_self": {"on"},
	}), "switch the template")
	want := strings.Replace(conf, "protocol bgp a from v4 {\n  neighbor 192.0.2.2 as 64496;\n", "protocol bgp a from v6 {\n  neighbor 192.0.2.2 as 64496;\n  ipv6 {\n    next hop self on;\n  };\n", 1)
	if got := writtenCandidateContent(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf"); got != want {
		t.Errorf("candidate = %s, want %s", got, want)
	}
}

func TestAdaptivePeerTakesALocalASWhenTheTemplateGoes(t *testing.T) {
	env := localPeerEnv(t)
	const conf = `define EDGE_AS = 64496;
template bgp edge { local as EDGE_AS; }
protocol bgp a from edge {
  neighbor 192.0.2.2 as 64500;
}
`
	writeAdaptiveFile(t, peerFile(env), conf)
	adoptValidAdaptiveConfig(t, env)
	const path = "/peers/a/edit"
	form := url.Values{"neighbor": {"192.0.2.2"}, "template": {""}, "localAS": {""}}

	for value, problem := range map[string]string{
		"":     "A peer without a template needs a local AS.",
		"0":    "between 1 and 4294967295",
		"a b;": "Enter an AS number or the name of a define.",
	} {
		form.Set("localAS", value)
		if rec := postAdaptiveForm(t, env, path, form); rec.Code != 200 || !strings.Contains(rec.Body.String(), problem) {
			t.Errorf("local AS %q = %d, want %q", value, rec.Code, problem)
		}
	}

	form.Set("localAS", "EDGE_AS")
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "remove the template and state the local AS")
	want := strings.Replace(conf, "a from edge {\n  neighbor 192.0.2.2 as 64500;\n", "a {\n  neighbor 192.0.2.2 as 64500;\n  local as EDGE_AS;\n", 1)
	if got := writtenCandidateContent(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf"); got != want {
		t.Fatalf("candidate = %s, want %s", got, want)
	}
	if page := env.do(t, "GET", path, nil).Body.String(); !strings.Contains(page, `name="localAS" class="mono" value="EDGE_AS"`) {
		t.Error("the form should show the staged local AS")
	}

	// Back on the template, the emptied field has to take the staged statement along.
	form.Set("template", "edge")
	form.Set("localAS", "")
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "return to the template")
	if got := writtenCandidateContent(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf"); got != conf {
		t.Errorf("candidate = %s, want the original", got)
	}
}

func TestAdaptivePeerCreateTakesADefineAsLocalAS(t *testing.T) {
	env := localPeerEnv(t)
	const conf = "define EDGE_AS = 64496;\n" + adaptivePeerConf
	writeAdaptiveFile(t, peerFile(env), conf)
	adoptValidAdaptiveConfig(t, env)
	form := url.Values{
		"name": {"EDGE_V4"}, "template": {"verizon"}, "localAS": {"EDGE_AS"}, "neighbor": {"192.0.2.2"}, "remoteAS": {"64496"},
		"enforceFirstAS": {"on"},
	}

	rec := postAdaptiveForm(t, env, "/peers/new", form)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Enforce first AS is valid on an eBGP session only") {
		t.Fatalf("save = %d, want the check to read the number behind the define", rec.Code)
	}
	form.Del("enforceFirstAS")
	assertSeeOther(t, postAdaptiveForm(t, env, "/peers/new", form), "create with a define")
	want := conf + "\nprotocol bgp EDGE_V4 from verizon {\n  neighbor 192.0.2.2 as 64496;\n  local as EDGE_AS;\n}\n"
	if got := writtenCandidateContent(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf"); got != want {
		t.Errorf("candidate = %s, want %s", got, want)
	}
}
