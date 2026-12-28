package web

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

const bgpTemplateBuilderFixture = `router id 192.0.2.1;
define OWNAS = 65547;
define EDGE_TAG = (64496, 7, 42);
define EDGE_STD = (64496, 7);

function ok_v4() -> bool { return true; }
function is_v4_rpki_invalid() -> bool { return false; }
function is_ownas_net4() -> bool { return false; }
function export_only_v4() -> bool {
  # birdy-channel: ipv4 export
  return true;
}
function takes_asn(int asn) -> bool { return bgp_path.last = asn; }
function terminal_v4() { reject; }

filter named_in { accept; }
filter export_only_v6 {
  # birdy-channel: ipv6 export
  accept;
}
`

func bgpTemplateBuilderCatalog(t *testing.T) (bgpTemplateCatalog, string) {
	t.Helper()
	root := t.TempDir()
	entry := filepath.Join(root, "bird.conf")
	if err := os.WriteFile(entry, []byte(bgpTemplateBuilderFixture), 0o600); err != nil {
		t.Fatal(err)
	}
	parsed := birdcfg.ParseConfigTree(root, "/bird.conf")
	if len(parsed.Diagnostics) != 0 {
		t.Fatalf("fixture does not parse: %v", parsed.Diagnostics)
	}
	return newBGPTemplateCatalog(parsed.Files), entry
}

func builderForm(pairs ...string) url.Values {
	form := url.Values{"mode": {builderModeBuilder}}
	for at := 0; at+1 < len(pairs); at += 2 {
		form.Add(pairs[at], pairs[at+1])
	}
	return form
}

func TestBGPTemplateBuilderCatalogOffersOnlyZeroArgumentBoolFunctions(t *testing.T) {
	catalog, entry := bgpTemplateBuilderCatalog(t)
	var names []string
	for _, function := range catalog.Functions {
		names = append(names, function.Name)
	}
	if got := strings.Join(names, ","); got != "ok_v4,is_v4_rpki_invalid,is_ownas_net4,export_only_v4" {
		t.Errorf("callable functions = %q, want ok_v4,is_v4_rpki_invalid,is_ownas_net4,export_only_v4 (a parameter or a missing bool return makes a function uncallable)", got)
	}
	if got := len(catalog.functionsFor("ipv4")); got != 4 {
		t.Errorf("ipv4 functions = %d, want 4: a legacy marker comment does not restrict a function", got)
	}
	if got := len(catalog.filtersFor("ipv4")); got != 2 {
		t.Errorf("ipv4 filters = %d, want 2: a legacy marker comment does not restrict a named filter", got)
	}
	body, problems := parseBGPTemplateBuilder(directionRuleForm("ipv4_import", "function", "export_only_v4")).body(catalog, entry)
	if len(problems) != 0 || !strings.Contains(body, "export_only_v4()") {
		t.Errorf("body = %q, problems = %v, want the ignored marker to leave export_only_v4 callable", body, problems)
	}
}

const bgpTemplateBuilderGolden = `  local as OWNAS;
  local role customer;
  require roles on;
  multihop 2;
  passive off;
  enforce first as on;
  hold time 90;
  ipv4 {
    next hop self ebgp;
    import keep filtered on;
    import limit 1000 action restart;
    import filter {
      if (ok_v4()) then reject;
      if (is_v4_rpki_invalid()) then reject;
      if !(takes_asn(65001)) && (net ~ [ 10.0.0.0/8+ ]) then reject;
      preference = 100;
      bgp_large_community.empty;
      bgp_large_community.add(EDGE_TAG);
      bgp_community.add((65000, 120));
      bgp_large_community.add((65000, 20, 1));
      bgp_community.delete((65000, 300));
      bgp_large_community.delete(EDGE_TAG);
      bgp_local_pref = 1000;
      bgp_community.empty;
      accept;
    };
    export filter {
      if (ok_v4()) || (takes_asn(1)) then {
        bgp_community.add(EDGE_STD);
        bgp_community.add((65000, 999));
        bgp_path.prepend(OWNAS);
        bgp_path.prepend(OWNAS);
        bgp_med = 1;
        bgp_large_community.delete((65000, 7, 42));
        accept;
      }
      reject;
    };
  };
  ipv6 {
    import filter named_in;
    export none;
  };`

func TestAdaptiveBGPTemplateRulesRenderAndParse(t *testing.T) {
	catalog, entry := bgpTemplateBuilderCatalog(t)
	form := builderForm(
		"localAS", "OWNAS", "role", "customer", "requireRoles", "on", "multihop", "2", "passive", "off",
		"enforceFirstAS", "on", "holdTime", "90",
		"ipv4_next_hop_self", "ebgp", "ipv4_keep_filtered", "on",
		"ipv4_import_limit", "1000", "ipv4_import_limit_action", "restart",
		"ipv4_import_mode", "chain",
		"ipv4_import_rule_0_action", "reject", "ipv4_import_rule_0_match", "all",
		"ipv4_import_rule_0_cond_0_kind", "function", "ipv4_import_rule_0_cond_0_text", "ok_v4",
		"ipv4_import_rule_1_action", "reject", "ipv4_import_rule_1_match", "all",
		"ipv4_import_rule_1_cond_0_kind", "function", "ipv4_import_rule_1_cond_0_text", "is_v4_rpki_invalid",
		"ipv4_import_rule_2_action", "reject", "ipv4_import_rule_2_match", "all",
		"ipv4_import_rule_2_cond_0_kind", "expression", "ipv4_import_rule_2_cond_0_text", "takes_asn(65001)",
		"ipv4_import_rule_2_cond_0_not", "1",
		"ipv4_import_rule_2_cond_1_kind", "expression", "ipv4_import_rule_2_cond_1_text", "net ~ [ 10.0.0.0/8+ ]",
		"ipv4_import_default_action", "accept",
		"ipv4_import_default_act_0_kind", "preference", "ipv4_import_default_act_0_number", "100",
		"ipv4_import_default_act_1_kind", "empty-large-community",
		"ipv4_import_default_act_2_kind", "add-large-community", "ipv4_import_default_act_2_text", "EDGE_TAG",
		"ipv4_import_default_act_3_kind", "add-standard-community", "ipv4_import_default_act_3_text", "65000:120",
		"ipv4_import_default_act_4_kind", "add-large-community", "ipv4_import_default_act_4_text", "(65000, 20, 1)",
		"ipv4_import_default_act_5_kind", "delete-standard-community", "ipv4_import_default_act_5_text", "65000:300",
		"ipv4_import_default_act_6_kind", "delete-large-community", "ipv4_import_default_act_6_text", "EDGE_TAG",
		"ipv4_import_default_act_7_kind", "local-pref", "ipv4_import_default_act_7_number", "1000",
		"ipv4_import_default_act_8_kind", "empty-standard-community",
		"ipv4_export_mode", "chain",
		"ipv4_export_rule_0_action", "accept", "ipv4_export_rule_0_match", "any",
		"ipv4_export_rule_0_cond_0_kind", "function", "ipv4_export_rule_0_cond_0_text", "ok_v4",
		"ipv4_export_rule_0_cond_1_kind", "expression", "ipv4_export_rule_0_cond_1_text", "takes_asn(1)",
		"ipv4_export_rule_0_act_0_kind", "add-standard-community", "ipv4_export_rule_0_act_0_text", "EDGE_STD",
		"ipv4_export_rule_0_act_1_kind", "add-standard-community", "ipv4_export_rule_0_act_1_text", "(65000, 999)",
		"ipv4_export_rule_0_act_2_kind", "prepend", "ipv4_export_rule_0_act_2_text", "OWNAS",
		"ipv4_export_rule_0_act_2_number", "2",
		"ipv4_export_rule_0_act_3_kind", "med", "ipv4_export_rule_0_act_3_number", "1",
		"ipv4_export_rule_0_act_4_kind", "delete-large-community", "ipv4_export_rule_0_act_4_text", "65000:7:42",
		"ipv4_export_default_action", "reject",
		"ipv6_import_mode", "filter", "ipv6_import_filter", "named_in", "ipv6_export_mode", "none",
	)
	body, problems := parseBGPTemplateBuilder(form).body(catalog, entry)
	if len(problems) != 0 {
		t.Fatalf("problems = %v, want none", problems)
	}
	if body != bgpTemplateBuilderGolden {
		t.Fatalf("body =\n%s\nwant\n%s", body, bgpTemplateBuilderGolden)
	}
	assertBirdParsesTemplate(t, entry, body)
}

func assertBirdParsesTemplate(t *testing.T, entry, body string) {
	t.Helper()
	assertBirdParsesTemplateWith(t, entry, body,
		"protocol bgp probe from generated { local as 65000; neighbor 192.0.2.2 as 65001; }\n", "")
}

func assertBirdParsesTemplateWith(t *testing.T, entry, body, probe, declarations string) {
	t.Helper()
	bin := os.Getenv("BIRDY_TEST_BIRD_BINARY")
	if bin == "" {
		return
	}
	config := declarations + bgpTemplateBuilderFixture + "protocol device {}\ntemplate bgp generated {\n" + body +
		"\n}\n" + probe
	path := filepath.Join(filepath.Dir(entry), "probe.conf")
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(bin, "-p", "-c", path).CombinedOutput(); err != nil {
		t.Fatalf("bird -p rejected the generated template: %v\n%s", err, out)
	}
}

func TestBGPTemplateBuilderOffersOnlyGenericOptionsOnNeighborsAndMpls(t *testing.T) {
	catalog, entry := bgpTemplateBuilderCatalog(t)
	body, problems := parseBGPTemplateBuilder(builderForm(
		"neighbors_channel", "1", "neighbors_keep_filtered", "on", "neighbors_import_mode", "none",
		"mpls_channel", "1", "mpls_export_mode", "none",
	)).body(catalog, entry)
	if len(problems) != 0 {
		t.Fatalf("problems = %v", problems)
	}
	want := "  mpls {\n    export none;\n  };\n  neighbors {\n    import keep filtered on;\n    import none;\n  };"
	if body != want {
		t.Errorf("body = %q, want %q", body, want)
	}
	assertBirdParsesTemplateWith(t, entry, body,
		"protocol bgp probe from generated { local as 65000; neighbor range 192.0.2.0/24 external; dynamic name \"probe_\"; }\n",
		"neighbor table peers;\nmpls table mtab;\n")

	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConf+"\nmpls table mtab;\nneighbor table peers;\ntemplate bgp labels {\n  mpls;\n  neighbors;\n}\n")
	adoptValidAdaptiveConfig(t, env)
	if page := env.do(t, "GET", "/peers/templates/new", nil).Body.String(); strings.Contains(page, `data-channel-card="mpls"`) {
		t.Error("a new template offers a channel type besides IPv4 and IPv6")
	}
	page := env.do(t, "GET", "/peers/templates/labels/edit", nil).Body.String()
	for _, want := range []string{`href="#channel-mpls"`, `name="neighbors_keep_filtered"`, `name="mpls_table"`, `name="ipv4_next_hop_self"`} {
		if !strings.Contains(page, want) {
			t.Errorf("template page lacks %q", want)
		}
	}
	for _, unwanted := range []string{`name="neighbors_next_hop_self"`, `name="neighbors_next_hop_address"`, `name="mpls_next_hop_self"`, `name="mpls_next_hop_address"`} {
		if strings.Contains(page, unwanted) {
			t.Errorf("template page offers %q, which BIRD would reject on that channel", unwanted)
		}
	}
}

func TestBGPTemplateBuilderWritesNothingForUnselectedOptions(t *testing.T) {
	catalog, entry := bgpTemplateBuilderCatalog(t)
	body, problems := parseBGPTemplateBuilder(builderForm("ipv4_channel", "1", "multihop", "3")).body(catalog, entry)
	if len(problems) != 0 {
		t.Fatalf("problems = %v", problems)
	}
	if want := "  multihop 3;\n  ipv4;"; body != want {
		t.Errorf("body = %q, want %q: a ticked channel with no options declares the bare channel and states no policy", body, want)
	}
}

// chainForm states each field once, so a case names the field it refuses without the
// first value of a repeated key winning.
func chainForm(pairs ...string) url.Values {
	form := url.Values{}
	for at := 0; at+1 < len(pairs); at += 2 {
		form.Set(pairs[at], pairs[at+1])
	}
	form.Set("mode", builderModeBuilder)
	return form
}

func directionRuleForm(prefix, kind, text string) url.Values {
	return chainForm(
		prefix+"_mode", "chain", prefix+"_default_action", "accept",
		prefix+"_rule_0_action", "accept", prefix+"_rule_0_cond_0_kind", kind,
		prefix+"_rule_0_cond_0_text", text,
	)
}

func directionActionForm(prefix, kind, text string) url.Values {
	form := directionRuleForm(prefix, "expression", "true")
	form.Set(prefix+"_rule_0_act_0_kind", kind)
	form.Set(prefix+"_rule_0_act_0_text", text)
	return form
}

func directionPrependForm(prefix, text, number string) url.Values {
	form := directionActionForm(prefix, "prepend", text)
	form.Set(prefix+"_rule_0_act_0_number", number)
	return form
}

func TestBGPTemplateBuilderRefusesWhatBIRDWouldMisread(t *testing.T) {
	catalog, entry := bgpTemplateBuilderCatalog(t)
	clearTwice := directionActionForm("ipv4_import", "empty-standard-community", "")
	clearTwice.Set("ipv4_import_rule_0_act_1_kind", "empty-standard-community")
	cases := []struct {
		name  string
		form  url.Values
		field string
		want  string
	}{
		{"require roles without a role", builderForm("requireRoles", "on"), "requireRoles", "needs a BGP role"},
		{"multihop out of range", builderForm("multihop", "256"), "multihop", "between 1 and 255"},
		{"unknown role", builderForm("role", "boss"), "role", "one of the offered values"},
		{"limit without action", builderForm("ipv4_import_limit", "10"), "ipv4_import_limit_action", "what happens"},
		{"rules without a mode", builderForm("ipv4_import_rule_0_action", "accept"), "ipv4_import_mode", "Choose how this direction filters"},
		{"rules under a named filter", builderForm("ipv4_import_mode", "filter", "ipv4_import_filter", "named_in", "ipv4_import_rule_0_action", "accept"), "ipv4_import_mode", "Rules belong to a chain"},
		{"rules with a mode that states none", builderForm("ipv4_import_mode", "none", "ipv4_import_rule_0_action", "accept"), "ipv4_import_mode", "only apply to a chain"},
		{"a rule without a condition", chainForm("ipv4_import_mode", "chain", "ipv4_import_default_action", "accept", "ipv4_import_rule_0_action", "accept"), "ipv4_import_chain_box", "needs at least one condition"},
		{"a reject default with actions", chainForm("ipv4_import_mode", "chain", "ipv4_import_default_action", "reject", "ipv4_import_default_act_0_kind", "empty-standard-community"), "ipv4_import_chain_box", "a reject default takes no actions"},
		{"a function with a parameter", directionRuleForm("ipv4_import", "function", "takes_asn"), "ipv4_import_chain_box", "no parameters and a bool result"},
		{"a function without a bool result", directionRuleForm("ipv4_import", "function", "terminal_v4"), "ipv4_import_chain_box", "no parameters and a bool result"},
		{"an expression with a statement", directionRuleForm("ipv4_import", "expression", "true; accept"), "ipv4_import_chain_box", "one condition"},
		{"an expression closing the condition", directionRuleForm("ipv4_import", "expression", "true) then accept; if (true"), "ipv4_import_chain_box", "parentheses"},
		{"an expression with a comment", directionRuleForm("ipv4_import", "expression", "true # )"), "ipv4_import_chain_box", "comment"},
		{"an expression with an open parenthesis", directionRuleForm("ipv4_import", "expression", "(true"), "ipv4_import_chain_box", "parentheses"},
		{"an unknown community", directionActionForm("ipv4_import", "add-standard-community", "NOT_DEFINED"), "ipv4_import_chain_box", "not a named community"},
		{"a standard community field that is too large", directionActionForm("ipv4_import", "add-standard-community", "70000:1"), "ipv4_import_chain_box", "numbers from 0 to 65535"},
		{"a standard community tuple that is too large", directionActionForm("ipv4_import", "add-standard-community", "(65000, 70000)"), "ipv4_import_chain_box", "numbers from 0 to 65535"},
		{"a tuple of one part", directionActionForm("ipv4_import", "add-standard-community", "(65000)"), "ipv4_import_chain_box", "a community like 64500:100"},
		{"a clear stated twice", clearTwice, "ipv4_import_chain_box", "stands at most once"},
		{"a copy count without a number", directionPrependForm("ipv4_export", "OWNAS", ""), "ipv4_export_chain_box", "how many copies"},
		{"a copy count that is not a number", directionPrependForm("ipv4_export", "OWNAS", "many"), "ipv4_export_chain_box", "enter a whole number"},
		{"a copy count past the size limit", directionPrependForm("ipv4_export", "OWNAS", "4294967295"), "ipv4_export_chain_box", "size limit"},
		{"next hop self on neighbors", builderForm("neighbors_channel", "1", "neighbors_next_hop_self", "on"), "neighbors_next_hop_self", "does not accept next hop self on the neighbors channel"},
		{"next hop address on mpls", builderForm("mpls_channel", "1", "mpls_next_hop_address", "192.0.2.1"), "mpls_next_hop_address", "does not accept next hop address on the mpls channel"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, problems := parseBGPTemplateBuilder(test.form).body(catalog, entry)
			message, found := problems.byField()[test.field]
			if !found || !strings.Contains(message, test.want) {
				t.Errorf("problems = %v, want %q under %s", problems, test.want, test.field)
			}
		})
	}
}
