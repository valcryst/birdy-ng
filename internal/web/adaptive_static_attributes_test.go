package web

import (
	"html"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

const staticAttributeClause = `recursive 2001:db8:ffff::1 {
    # keep the order
    bgp_path.prepend(64497);
    bgp_community.add((64496, 100));
    bgp_large_community.add((64496, 1, 2));
  }`

const staticAttributeBlock = `protocol static tagged6 {
  ipv6;
  route 2001:db8:10::/48 ` + staticAttributeClause + `;
  route 2001:db8:20::/48 recursive 2001:db8:ffff::1 # trailing note
  ;
  route 2001:db8:30::/48 blackhole;
}
`

const staticCommentClause = "recursive 2001:db8:ffff::1 # trailing note"

func staticAttributeEnv(t *testing.T, source string) (*testEnv, string) {
	t.Helper()
	env := localPeerEnv(t)
	writeAdaptiveFile(t, env.confPath, "router id 192.0.2.1;\ninclude \"tagged.conf\";\n")
	writeAdaptiveFile(t, filepath.Join(filepath.Dir(env.confPath), "tagged.conf"), source)
	adoptValidAdaptiveConfig(t, env)
	return env, staticBlockPath(t, env, "tagged6")
}

func staticAttributeForm() url.Values {
	// Browsers submit textarea line breaks as CRLF.
	crlf := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
	return url.Values{
		"mode": {"fields"}, "name": {"tagged6"}, "family": {"ipv6"},
		"prefix":     {"2001:db8:10::/48", "2001:db8:20::/48", "2001:db8:30::/48"},
		"routeKind":  {"custom", "custom", "blackhole"},
		"routeValue": {crlf(staticAttributeClause), staticCommentClause, ""},
	}
}

func TestAdaptiveStaticAttributeRoutesUseTextareaAndShowOrigin(t *testing.T) {
	env, path := staticAttributeEnv(t, staticAttributeBlock)
	page := html.UnescapeString(env.do(t, "GET", path, nil).Body.String())
	for _, want := range []string{
		"spellcheck=\"false\">" + staticAttributeClause + "</textarea>",
		"spellcheck=\"false\">" + staticCommentClause + "</textarea>",
		"Route clauses in source (read-only)",
		"tagged.conf, line 3",
		"<pre class=\"code-block\">" + staticAttributeClause + "</pre>",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("edit page missing %q", want)
		}
	}
	if strings.Contains(page, `value="2001:db8:ffff::1`) {
		t.Error("a multi-line or commented recursive clause reached a text input")
	}
}

func TestAdaptiveStaticAttributeRoutesSurviveUnchangedAndNearbyEdits(t *testing.T) {
	env, path := staticAttributeEnv(t, staticAttributeBlock)
	form := staticAttributeForm()
	if rec := postAdaptiveForm(t, env, path, form); rec.Code != http.StatusSeeOther || !strings.Contains(flashOf(rec), "did not change") {
		t.Fatalf("unchanged save: %d %s", rec.Code, rec.Body.String())
	}
	assertNoStaticDraft(t, env)
	form["prefix"][0] = "2001:db8:11::/48"
	form["routeKind"][2] = "unreachable"
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "nearby edit")
	want := strings.Replace(staticAttributeBlock, "2001:db8:10::/48", "2001:db8:11::/48", 1)
	want = strings.Replace(want, "blackhole;", "unreachable;", 1)
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "tagged.conf", want)
}
