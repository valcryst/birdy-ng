package web

import (
	"net/url"
	"strings"
	"testing"
)

const adaptivePeerConfNextHopSelf = `template bgp verizon {
  local as 65547;
  ipv4 {
    import all;
    export none;
  };
}

protocol bgp AS702_SR3_V4 from verizon {
  neighbor 10.77.3.3 as 702;
  ipv4 {
    import all;
    export none;
    next hop self on;
  };
}
`

// next hop self is one statement, so the select rewrites it in place and the removal box
// takes it out without leaving a second switch behind.
func TestAdaptivePeerEditRewritesAndRemovesNextHopSelf(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfNextHopSelf)
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
	for _, want := range []string{
		`<select id="ipv4_next_hop_self" name="ipv4_next_hop_self" class="mono" data-peer-channel="ipv4">`,
		`<option value="on" selected>On</option>`,
		`<input type="checkbox" name="ipv4_next_hop_self_remove" value="1" data-peer-channel="ipv4">`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the form should contain %q", want)
		}
	}

	assertSeeOther(t, postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
		"neighbor": {"10.77.3.3"}, "ipv4_next_hop_self": {"ebgp"},
	}), "stage next hop self ebgp")
	content := writtenCandidateContent(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf")
	if strings.Count(content, "next hop self") != 1 || !strings.Contains(content, "    next hop self ebgp;") {
		t.Fatalf("candidate must rewrite the statement to next hop self ebgp:\n%s", content)
	}

	env = localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfNextHopSelf)
	adoptValidAdaptiveConfig(t, env)
	assertSeeOther(t, postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
		"neighbor": {"10.77.3.3"}, "ipv4_next_hop_self": {"on"}, "ipv4_next_hop_self_remove": {"1"},
	}), "remove next hop self")
	content = writtenCandidateContent(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf")
	if strings.Contains(content, "next hop self") {
		t.Fatalf("candidate must drop the statement birdy cannot keep:\n%s", content)
	}
}
