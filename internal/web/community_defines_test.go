package web

import (
	"strings"
	"testing"
)

func TestCommunitiesBuiltFromDefinesAreOffered(t *testing.T) {
	const config = `define OWNAS = 65550;
define SITE = 0;
define TAG_SITE = (OWNAS, 1, SITE);
define TAG_PAIR = (SITE, 100);
define TAG_PLAIN = (65550, 2, 3);
define EXTENDED = (rt, OWNAS, 1);
define UNKNOWN = (MISSING, 1, 2);
define TWICE = (OWNAS, 1, 1);
define TWICE = (OWNAS, 1, 2);
`
	reader := chainRulesReaderForFixture(t, config)
	got := map[string]string{}
	for _, community := range reader.catalog.Communities {
		got[community.Name] = community.Attribute + " " + community.Value
	}
	for name, want := range map[string]string{
		"TAG_SITE":  "bgp_large_community (OWNAS, 1, SITE)",
		"TAG_PAIR":  "bgp_community (SITE, 100)",
		"TAG_PLAIN": "bgp_large_community (65550, 2, 3)",
		"EXTENDED":  "bgp_ext_community (rt, OWNAS, 1)",
		"UNKNOWN":   "", "TWICE": "",
	} {
		if got[name] != want {
			t.Errorf("%s = %q, want %q", name, got[name], want)
		}
	}
}

func TestInlineFilterWithACommunityBuiltFromDefinesIsEditable(t *testing.T) {
	env, _ := newAdaptiveEnv(t)
	writeAdaptiveFile(t, env.confPath, `define OWNAS = 65550;
define TAG_SITE = (OWNAS, 1, 4);
protocol bgp EDGE {
  local as OWNAS;
  neighbor 192.0.2.1 as 65551;
  ipv4 {
    import filter { if TAG_SITE ~ bgp_large_community then reject; bgp_large_community.add(TAG_SITE); accept; };
    export none;
  };
}
`)
	page := env.do(t, "GET", "/peers/EDGE/edit", nil).Body.String()
	for _, want := range []string{
		`<option value="chain" selected>Numbered chain</option>`,
		`name="ipv4_import_rule_0_cond_0_text"`,
		`<option value="TAG_SITE" label="(OWNAS, 1, 4)" data-attribute="bgp_large_community"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the form lacks %q", want)
		}
	}
}
