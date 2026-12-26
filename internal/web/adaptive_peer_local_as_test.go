package web

import (
	"net/url"
	"strings"
	"testing"
)

// The updater refuses a local AS on an update, so the form only reads the statement,
// but the operator still has to see which AS the session uses.
func TestAdaptivePeerEditShowsTheLocalASItInherits(t *testing.T) {
	env := localPeerEnv(t)

	page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
	if want := `data-inherited-local-as>65547</div>`; !strings.Contains(page, want) {
		t.Errorf("the form should show the local AS read-only: %s", want)
	}
	if !strings.Contains(page, "Comes from template verizon.") {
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

	if page := env.do(t, "GET", path, nil).Body.String(); !strings.Contains(page, ">EDGE_AS (64496)</div>") {
		t.Error("the form should show the number behind the define")
	}
	form := url.Values{"neighbor": {"192.0.2.2"}, "template": {"core"}}
	rec := postAdaptiveForm(t, env, path, form)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Enforce first AS is valid on an eBGP session only") {
		t.Fatalf("save = %d, want the check to use the local AS of the new template", rec.Code)
	}
	if page := rec.Body.String(); !strings.Contains(page, ">64500</div>") || !strings.Contains(page, "Comes from template core.") {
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
