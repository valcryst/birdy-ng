package web

import (
	"net/url"
	"strings"
	"testing"
)

const adaptivePeerConfRSClient = `template bgp edge {
  local as 64496;
  rs client;
  ipv4 {
    import all;
    export none;
  };
}

protocol bgp AS64497_V4 from edge {
  neighbor 192.0.2.2 as 64497;
  ipv4 {
    next hop self on;
  };
}
`

func TestAdaptivePeerRSClientIsReadOnlyAndSurvivesOtherEdits(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfRSClient)
	adoptValidAdaptiveConfig(t, env)
	const shown = `<input type="text" id="rs_client" value="On" disabled>`

	page := env.do(t, "GET", "/peers/AS64497_V4/edit", nil).Body.String()
	if !strings.Contains(page, shown) || !strings.Contains(page, "Comes from template edge.") {
		t.Error("the form should show the inherited rs client read-only")
	}

	assertSeeOther(t, postAdaptiveForm(t, env, "/peers/AS64497_V4/edit", url.Values{
		"neighbor": {"192.0.2.2"}, "ipv4_next_hop_self": {"ebgp"}, "rs_client": {"off"},
	}), "stage next hop self ebgp")
	content := writtenCandidateContent(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf")
	want := strings.Replace(adaptivePeerConfRSClient, "next hop self on;", "next hop self ebgp;", 1)
	if content != want {
		t.Fatalf("candidate = %s\nwant %s", content, want)
	}

	if reopened := env.do(t, "GET", "/peers/AS64497_V4/edit", nil).Body.String(); !strings.Contains(reopened, shown) {
		t.Error("the reopened form should still show rs client on")
	}
}
