package web

import (
	"net/url"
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
		", action restart.",
		`<input type="radio" name="ipv4_keep_filtered" value=""`,
		`<input type="radio" name="ipv4_next_hop_self" value="ebgp"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the form should contain %q", want)
		}
	}
	for _, unwanted := range []string{
		"birdy rewrites only next hop self, with on, off, ibgp or ebgp; another next hop option stays as written",
		"birdy does not model import keep filtered",
		"birdy does not model a per-channel table",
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

func TestAdaptivePeerDefaultRemovesKeepFilteredAndUnstagesAValue(t *testing.T) {
	env := localPeerEnv(t)
	conf := func(statement string) string {
		return "protocol bgp a {\n  local as 64496;\n  neighbor 192.0.2.2 as 64496;\n  ipv4 {\n    import all;\n    export none;\n" + statement + "  };\n}\n"
	}
	writeAdaptiveFile(t, peerFile(env), conf("    import keep filtered on;\n"))
	adoptValidAdaptiveConfig(t, env)
	save := func(form url.Values) string {
		t.Helper()
		form.Set("neighbor", "192.0.2.2")
		assertSeeOther(t, postAdaptiveForm(t, env, "/peers/a/edit", form), "save")
		return writtenCandidateContent(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf")
	}

	if got := save(url.Values{"ipv4_keep_filtered": {""}}); got != conf("") {
		t.Errorf("candidate = %q, want keep filtered gone", got)
	}
	if got := save(url.Values{"ipv4_next_hop_self": {"on"}, "ipv4_export_limit": {"50"}}); !strings.Contains(got, "next hop self on;") || !strings.Contains(got, "export limit 50") {
		t.Errorf("candidate = %q, want the two staged options", got)
	}
	if got := save(url.Values{"ipv4_next_hop_self": {""}, "ipv4_export_limit": {""}}); got != conf("") {
		t.Errorf("candidate = %q, want the staged options withdrawn", got)
	}
}
