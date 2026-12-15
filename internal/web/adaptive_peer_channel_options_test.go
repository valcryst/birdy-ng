package web

import (
	"strings"
	"testing"
)

const adaptivePeerConfChannelOptions = `filter verizon_in { accept; }

template bgp verizon {
  local as 65547;
  ipv4 {
    table master4;
    import filter verizon_in;
    export none;
    import limit 100 action restart;
    next hop self;
  };
}

protocol bgp AS702_SR3_V4 from verizon {
  neighbor 10.77.3.3 as 702;
  ipv4 {
    import keep filtered;
  };
  ipv6 {
    import all;
    export none;
    import limit 5000;
    export limit 50;
  };
}
`

func TestAdaptivePeerFormShowsChannelOptionsAndKeepFilteredControl(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfChannelOptions)
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
	for _, want := range []string{
		"Comes from template verizon. Hitting it applies restart.",
		"Hitting it applies restart.",
		"Hitting it applies disable.",
		`<select id="ipv4_keep_filtered" name="ipv4_keep_filtered" data-peer-channel="ipv4">`,
		`<select id="ipv4_next_hop_self" name="ipv4_next_hop_self" class="mono" data-peer-channel="ipv4">`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the form should contain %q", want)
		}
	}
	for _, unwanted := range []string{
		"birdy rewrites only next hop self, with on, off, ibgp or ebgp; another next hop option stays as written",
		"birdy does not model import keep filtered",
		"birdy does not model a per-channel or import table",
		`<span class="mono">master4</span>`,
		"Read-only: not in birdy's model",
		`<span class="text-muted">Next hop</span>`,
		`<span class="mono">ipv6</span>`,
	} {
		if strings.Contains(page, unwanted) {
			t.Errorf("the form should not report %q", unwanted)
		}
	}
}
