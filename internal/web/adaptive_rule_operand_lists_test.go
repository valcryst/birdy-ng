package web

import (
	"html"
	"strings"
	"testing"
)

func TestStaticRouteFormSuggestsTheNamesAnActionCanUse(t *testing.T) {
	const early, late = `<option value="EARLY" label="(64496, 100)" data-attribute="bgp_community"`, `<option value="LATE" `
	env, path := staticAttributeEnv(t, "define EARLY = (64496, 100);\ndefine PREF = 200;\n"+staticAttributeBlock+"define LATE = (64496, 200);\n")

	page := html.UnescapeString(env.do(t, "GET", path, nil).Body.String())
	for _, want := range []string{early, `<option value="PREF" label="200" data-operand="number"`, "chain-condition-search.js"} {
		if !strings.Contains(page, want) {
			t.Errorf("edit page lacks %q", want)
		}
	}
	if strings.Contains(page, late) {
		t.Error("the edit page offers a define BIRD reads after the block")
	}

	// A new block goes to the end of the chosen file, below both defines.
	page = html.UnescapeString(env.do(t, "GET", adaptiveStaticRoutesPath+"/new", nil).Body.String())
	if !strings.Contains(page, early+` data-visible-in=",0,1,"`) || !strings.Contains(page, late) {
		t.Error("the page for a new block lacks a define of the config")
	}
}

func TestPeerFormCountsTheRulesOfItsTemplate(t *testing.T) {
	env := localPeerEnv(t)
	const rules = `import filter {
      if (net.len > 24) then reject;
      if (bgp_path.len > 50) then reject;
      bgp_local_pref = 200;
      accept;
    };`
	conf := strings.Replace(adaptivePeerConf, "import filter verizon_in;", rules, 1)
	if conf == adaptivePeerConf {
		t.Fatal("the fixture has no import filter to replace")
	}
	writeAdaptiveFile(t, peerFile(env), conf)
	page := html.UnescapeString(env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String())
	for _, want := range []string{`data-base="2 rules, 1 action"`, "Template verizon sets 2 rules, 1 action."} {
		if !strings.Contains(page, want) {
			t.Errorf("edit page lacks %q", want)
		}
	}
	writeAdaptiveFile(t, peerFile(env), strings.Replace(conf, rules, "import filter { case net.type { NET_IP4: accept; else: reject; } };", 1))
	if page = env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String(); !strings.Contains(page, `data-base="an inline filter"`) {
		t.Error("a filter the builder cannot read has no neutral name")
	}
}
