package web

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeBgpq4 installs a bgpq4 that answers every query with output and returns the
// file it writes its arguments to.
func fakeBgpq4(t *testing.T, env *testEnv, output string) (argsFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args")
	script := "#!/bin/sh\necho \"$@\" >> '" + argsFile + "'\ncat <<'EOF'\n" + output + "\nEOF\n"
	bin := filepath.Join(dir, "bgpq4")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	env.srv.bgpq4Bin = bin
	return argsFile
}

func irrEnv(t *testing.T) *testEnv {
	t.Helper()
	return newTestEnv(t, false, func(c *Config) { c.Bgpq4Bin = "definitely-not-bgpq4" })
}

func TestEmptyPrefixExpansionIsAnError(t *testing.T) {
	env := irrEnv(t)
	fakeBgpq4(t, env, `{"data": []}`)
	body := env.do(t, "GET", "/api/irr/prefixes?source=AS-EXAMPLE&family=ipv6", nil).Body.String()
	if !strings.Contains(body, "no IPv6 prefixes for AS-EXAMPLE") || strings.Contains(body, `"entries"`) {
		t.Errorf("an empty expansion must not reach the list: %s", body)
	}
}

func TestIRRSwitchStopsEveryQuery(t *testing.T) {
	env := irrEnv(t)
	args := fakeBgpq4(t, env, `{"data": [64500]}`)
	autoRefreshASSet(t, env)

	assertSeeOther(t, env.do(t, "POST", "/settings/lookups", url.Values{"irr": {"off"}}), "switch IRR off")
	if event := newestEvent(t, env); event.Message != "updated lookups: IRR expansion off" {
		t.Errorf("event = %q", event.Message)
	}
	for _, path := range []string{"/api/irr/asns?source=AS-EXAMPLE", "/api/irr/prefixes?source=AS-EXAMPLE"} {
		if body := env.do(t, "GET", path, nil).Body.String(); !strings.Contains(body, "switched off") {
			t.Errorf("%s answered %s", path, body)
		}
	}
	if env.srv.irrEnabled() {
		t.Error("the scheduled refresh would still run")
	}
	if strings.Contains(env.do(t, "GET", "/library/as-sets/new", nil).Body.String(), "irr-refresh") {
		t.Error("the native form still offers the expansion")
	}
	env.do(t, "POST", "/library/as-sets/AS_CUSTOMER/refresh", nil)
	if ran, err := os.ReadFile(args); err == nil {
		t.Fatalf("bgpq4 ran while switched off: %s", ran)
	}

	assertSeeOther(t, env.do(t, "POST", "/settings/lookups", url.Values{"irr": {"on"}}), "switch IRR on")
	if body := env.do(t, "GET", "/api/irr/asns?source=AS-EXAMPLE", nil).Body.String(); !strings.Contains(body, `"count":1`) {
		t.Errorf("after switching on: %s", body)
	}
	if rec := env.do(t, "POST", "/settings/lookups", url.Values{"irr": {"maybe"}}); rec.Code != http.StatusBadRequest || !env.srv.irrEnabled() {
		t.Errorf("an unknown choice got HTTP %d, enabled = %v", rec.Code, env.srv.irrEnabled())
	}
}

func TestAdaptiveSetFormsOfferTheIRRImport(t *testing.T) {
	env := prefixSetEnv(t)
	const marker, install = "data-irr-import", "to fill this list from an AS-SET"
	if body := env.do(t, "GET", "/library/prefix-sets/new", nil).Body.String(); strings.Contains(body, marker) || strings.Contains(body, install) {
		t.Error("offered although the server flag turns it off")
	}
	env.srv.bgpq4Bin = "definitely-not-bgpq4"
	if body := env.do(t, "GET", "/library/prefix-sets/new", nil).Body.String(); strings.Contains(body, marker) || !strings.Contains(body, install) {
		t.Error("a missing bgpq4 should be named in place of the field")
	}
	fakeBgpq4(t, env, `{"data": []}`)
	for path, want := range map[string]struct {
		endpoint string
		families bool
	}{
		"/library/prefix-sets/new":              {"/api/irr/prefixes", true},
		"/library/prefix-sets/ANNOUNCE_V4/edit": {"/api/irr/prefixes", true},
		"/library/as-sets/new":                  {"/api/irr/asns", false},
	} {
		body := env.do(t, "GET", path, nil).Body.String()
		if !strings.Contains(body, `data-endpoint="`+want.endpoint+`"`) || !strings.Contains(body, "irr-import.js") {
			t.Errorf("%s does not offer the import", path)
		}
		if got := strings.Contains(body, "data-irr-family"); got != want.families {
			t.Errorf("%s offers families = %v, want %v", path, got, want.families)
		}
	}
	assertSeeOther(t, env.do(t, "POST", "/settings/lookups", url.Values{"irr": {"off"}}), "switch IRR off")
	if strings.Contains(env.do(t, "GET", "/library/as-sets/new", nil).Body.String(), marker) {
		t.Error("offered while switched off")
	}
}

func TestLookupsTabNamesWhyIRRIsUnavailable(t *testing.T) {
	env := newTestEnv(t, false, func(c *Config) { c.PeeringDB = true })
	tab := func() string {
		page := env.do(t, "GET", "/settings?tab=lookups", nil).Body.String()
		_, page, _ = strings.Cut(page, `action="/settings/lookups"`)
		page, _, _ = strings.Cut(page, "</form>")
		return page
	}
	if got := tab(); !strings.Contains(got, "server flag --bgpq4") || strings.Count(got, " disabled") != 2 {
		t.Errorf("the flag should lock both choices: %s", got)
	}
	env.srv.bgpq4Bin = "definitely-not-bgpq4"
	if got := tab(); !strings.Contains(got, "not installed on this router") || strings.Contains(got, " disabled") {
		t.Errorf("a missing bgpq4 should be named and leave the switch usable: %s", got)
	}
}
