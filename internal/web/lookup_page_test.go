package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// fakeServices stands in for PeeringDB and IRR Explorer and lists the paths asked for.
func fakeServices(t *testing.T, env *testEnv) *[]string {
	t.Helper()
	asked := &[]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*asked = append(*asked, r.URL.Path)
		switch r.URL.Path {
		case "/net":
			w.Write([]byte(`{"data":[{"asn":64500,"name":"Example <b>Networks</b>","website":"javascript:alert(1)","irr_as_set":"RIPE::AS-EXAMPLE AS-OTHER","info_prefixes4":10}]}`))
		case "/netixlan":
			w.Write([]byte(`{"data":[{"name":"Test-IX","ipaddr4":"192.0.2.9","ipaddr6":"2001:DB8::9","speed":10000,"is_rs_peer":false,"operational":true},
				{"name":"Another-IX","ipaddr4":"10.77.3.1","speed":100000,"is_rs_peer":true,"operational":true}]}`))
		case "/api/sets/expand/AS-EXAMPLE":
			w.Write([]byte(`[{"name":"AS-EXAMPLE","source":"RIPE","depth":1,"members":["AS64500","AS-OTHER"]}]`))
		case "/api/sets/expand/AS-NONE":
			w.Write([]byte(`[]`))
		case "/api/sets/member-of/as-set/AS-EXAMPLE":
			w.Write([]byte(`{"setsPerIrr":{"RADB":["AS-PARENT"]}}`))
		case "/api/metadata/":
			w.Write([]byte(`{"last_update":{"irr":{}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	env.srv.peeringDB, env.srv.peeringDBURL = true, srv.URL
	assertSeeOther(t, env.do(t, "POST", "/settings/lookups", url.Values{"irrexplorer": {"on"}, "irrexplorerUrl": {srv.URL + "/"}}), "switch IRR Explorer on")
	return asked
}

func TestLookupPageOffersOnlyWhatIsSwitchedOn(t *testing.T) {
	env := localPeerEnv(t)
	asked := fakeServices(t, env)
	body := env.do(t, "GET", "/lookup?q=as64500", nil).Body.String()
	for _, want := range []string{`data-lookup-src="/lookup/peeringdb?q=AS64500"`, `data-lookup-src="/lookup/irr?q=AS64500"`, "Switched off: Registration and contacts"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
	if strings.Contains(body, "/lookup/registration") {
		t.Error("a switched off service has a panel")
	}
	if len(*asked) != 0 {
		t.Errorf("the page itself asked %v", *asked)
	}
	if body := env.do(t, "GET", "/lookup/registration?q=AS64500", nil).Body.String(); !strings.Contains(body, "switched off") {
		t.Errorf("registration while off: %s", body)
	}
	if body := env.do(t, "GET", "/lookup?q=nonsense", nil).Body.String(); !strings.Contains(body, "Enter an AS number") || strings.Contains(body, "data-lookup-src") {
		t.Error("an unreadable query should be refused before anything is asked")
	}
	if rec := env.do(t, "GET", "/lookup/peeringdb?q=AS-EXAMPLE", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("an AS-SET at PeeringDB got HTTP %d", rec.Code)
	}
}

func TestLookupPeeringDBPanel(t *testing.T) {
	env := localPeerEnv(t)
	asked := fakeServices(t, env)
	body := env.do(t, "GET", "/lookup/peeringdb?q=AS64500", nil).Body.String()
	for _, want := range []string{
		"Example &lt;b&gt;Networks", `href="/lookup?q=RIPE%3a%3aAS-EXAMPLE"`, `href="/lookup?q=AS-OTHER"`, "10 Gbit/s", "bilateral only",
		`href="/peers/new?remoteAS=64500&amp;neighbor=2001%3adb8%3a%3a9"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the panel lacks %s:\n%s", want, body)
		}
	}
	if strings.Contains(body, `href="javascript:`) {
		t.Error("the website of a stranger became a script link")
	}
	if strings.Index(body, "Another-IX") > strings.Index(body, "Test-IX") {
		t.Error("the exchanges are not sorted by name")
	}
	env.do(t, "GET", "/lookup/peeringdb?q=64500", nil)
	if len(*asked) != 2 {
		t.Errorf("a repeated lookup asked again: %v", *asked)
	}
}

func TestLookupMarksTheNeighborAPeerAlreadyHas(t *testing.T) {
	env := localPeerEnv(t)
	fakeServices(t, env)
	source, err := env.srv.readAdaptiveConfig()
	if err != nil {
		t.Fatal(err)
	}
	names := env.srv.neighborNames()
	if len(names) == 0 {
		t.Fatalf("no neighbor was read from %v", source.parsed.Files)
	}
	for addr, name := range names {
		rows := markConfiguredPeers([]lookupExchange{{}}, names)
		if len(rows[0].Addresses) != 0 {
			t.Errorf("an exchange without addresses shows %+v", rows[0].Addresses)
		}
		exchange := lookupExchange{}
		exchange.IPv4 = addr.String()
		if got := markConfiguredPeers([]lookupExchange{exchange}, names)[0].Addresses; len(got) != 1 || got[0].Peer != name {
			t.Errorf("%s shows %+v, want peer %s", addr, got, name)
		}
	}
}

func TestLookupASSet(t *testing.T) {
	env := localPeerEnv(t)
	fakeServices(t, env)
	body := env.do(t, "GET", "/lookup/irr?q=RIPE::AS-EXAMPLE", nil).Body.String()
	for _, want := range []string{`href="/lookup?q=AS64500"`, `href="/lookup?q=AS-PARENT"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the panel lacks %s:\n%s", want, body)
		}
	}
	if body := env.do(t, "GET", "/lookup/irr?q=AS-NONE", nil).Body.String(); !strings.Contains(body, "no registry has an AS-SET named AS-NONE") {
		t.Errorf("an unknown set: %s", body)
	}
}

func TestLookupLinksPrefillTheForms(t *testing.T) {
	env := prefixSetEnv(t)
	env.srv.bgpq4Bin = "sh"
	for path, want := range map[string]string{
		"/library/prefix-sets/new?irr=RIPE::AS-EXAMPLE":      `value="RIPE::AS-EXAMPLE"`,
		"/library/as-sets/new?irr=AS64500":                   `value="AS64500"`,
		"/library/as-sets/new?irr=nonsense":                  `id="irr-source" class="mono" value=""`,
		"/peers/new?remoteAS=64500&neighbor=2001:db8::9":     `name="neighbor" class="mono" value="2001:db8::9"`,
		"/peers/new?remoteAS=64500":                          `name="remoteAS" class="mono" value="64500"`,
		"/peers/new?remoteAS=64500%3Bx&neighbor=nonsense%22": `name="neighbor" class="mono" value=""`,
	} {
		if body := env.do(t, "GET", path, nil).Body.String(); !strings.Contains(body, want) {
			t.Errorf("%s lacks %s", path, want)
		}
	}
}

func TestLookupSettingsRefuseABadAddress(t *testing.T) {
	env := newTestEnv(t, false)
	for _, address := range []string{"file:///etc/passwd", "irrexplorer.example.net", "https://user:secret@example.net", "https://example.net/?q=1"} {
		body := env.do(t, "POST", "/settings/lookups", url.Values{"rdap": {"on"}, "irrexplorerUrl": {address}}).Body.String()
		if !strings.Contains(body, "Enter an address such as") {
			t.Errorf("%s was accepted", address)
		}
	}
	if saved, err := env.store.GetLookupSettings(); err != nil || saved.RDAP || saved.IRRExplorerURL != "" {
		t.Errorf("a refused form saved %+v, %v", saved, err)
	}
}
