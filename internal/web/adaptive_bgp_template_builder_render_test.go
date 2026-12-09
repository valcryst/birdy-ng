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
	catalog, _ := bgpTemplateBuilderCatalog(t)
	var names []string
	for _, function := range catalog.Functions {
		names = append(names, function.Name)
	}
	if got := strings.Join(names, ","); got != "ok_v4,export_only_v4" {
		t.Errorf("callable functions = %q, want ok_v4,export_only_v4 (a parameter or a missing bool return makes a function uncallable)", got)
	}
	if got := len(catalog.functionsFor("ipv4", "import")); got != 1 {
		t.Errorf("ipv4 import functions = %d, want 1: the channel marker keeps export_only_v4 out", got)
	}
	if got := len(catalog.filtersFor("ipv6", "import")); got != 1 {
		t.Errorf("ipv6 import filters = %d, want 1: export_only_v6 states another direction", got)
	}
}

const bgpTemplateBuilderGolden = `  local as OWNAS;
  local role customer;
  require roles on;
  multihop 2;
  passive off;
  enforce first as on;
  hold time 90;
  interpret communities off;
  ipv4 {
    next hop self ebgp;
    import keep filtered on;
    import limit 1000 action restart;
    import filter {
      # birdy-chain: ipv4 import
      if !ok_v4() then reject;
      if !(takes_asn(65001) || net ~ [ 10.0.0.0/8+ ]) then reject;
      bgp_community.empty;
      bgp_large_community.empty;
      bgp_large_community.add(EDGE_TAG);
      bgp_community.add((65000, 120));
      bgp_large_community.add((65000, 20, 1));
      accept;
    };
    export filter {
      # birdy-chain: ipv4 export
      if ok_v4() || (takes_asn(1)) then {
        bgp_path.prepend(OWNAS);
        bgp_path.prepend(OWNAS);
        bgp_community.add(EDGE_STD);
        bgp_community.add((65000, 999));
        accept;
      }
      reject;
    };
    add paths tx;
  };
  ipv6 {
    import filter named_in;
    export none;
  };`

func TestBGPTemplateBuilderWritesTheBlockBody(t *testing.T) {
	catalog, entry := bgpTemplateBuilderCatalog(t)
	form := builderForm(
		"localAS", "OWNAS", "role", "customer", "requireRoles", "on", "multihop", "2", "passive", "off",
		"enforceFirstAS", "on", "holdTime", "90", "extra", "interpret communities off;",
		"ipv4_next_hop_self", "ebgp", "ipv4_keep_filtered", "on",
		"ipv4_import_limit", "1000", "ipv4_import_limit_action", "restart",
		"ipv4_import_mode", "chain", "ipv4_import_chain", "fn:ok_v4", "ipv4_import_chain_expr", "",
		"ipv4_import_chain", "raw", "ipv4_import_chain_expr", "takes_asn(65001) || net ~ [ 10.0.0.0/8+ ]",
		"ipv4_import_tags", "EDGE_TAG\n65000:120\r\n65000:20:1",
		"ipv4_import_clear_communities", "1", "ipv4_import_clear_large_communities", "1",
		"ipv4_export_mode", "chain", "ipv4_export_chain", "fn:ok_v4", "ipv4_export_chain_expr", "",
		"ipv4_export_chain", "raw", "ipv4_export_chain_expr", "takes_asn(1)",
		"ipv4_export_prepend", "2", "ipv4_export_tags", "EDGE_STD\n(65000, 999)", "ipv4_extra", "add paths tx;",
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
	bin := os.Getenv("BIRDY_TEST_BIRD_BINARY")
	if bin == "" {
		return
	}
	config := bgpTemplateBuilderFixture + "protocol device {}\ntemplate bgp generated {\n" + body +
		"\n}\nprotocol bgp probe from generated { local as 65000; neighbor 192.0.2.2 as 65001; }\n"
	path := filepath.Join(filepath.Dir(entry), "probe.conf")
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(bin, "-p", "-c", path).CombinedOutput(); err != nil {
		t.Fatalf("bird -p rejected the generated template: %v\n%s", err, out)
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

func TestBGPTemplateBuilderRefusesWhatBIRDWouldMisread(t *testing.T) {
	catalog, entry := bgpTemplateBuilderCatalog(t)
	chain := func(extra ...string) url.Values {
		return builderForm(append([]string{"ipv4_import_mode", "chain"}, extra...)...)
	}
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
		{"action without limit", builderForm("ipv4_import_limit_action", "warn"), "ipv4_import_limit", "Enter a limit"},
		{"entries without a mode", builderForm("ipv4_import_chain", "fn:ok_v4", "ipv4_import_chain_expr", ""), "ipv4_import_mode", "Choose how this direction filters"},
		{"empty chain", chain(), "ipv4_import_chain_box", "at least one entry"},
		{"function with a parameter", chain("ipv4_import_chain", "fn:takes_asn", "ipv4_import_chain_expr", ""), "ipv4_import_chain_box", "no parameters and a bool result"},
		{"function without a bool result", chain("ipv4_import_chain", "fn:terminal_v4", "ipv4_import_chain_expr", ""), "ipv4_import_chain_box", "no parameters and a bool result"},
		{"function of another direction", chain("ipv4_import_chain", "fn:export_only_v4", "ipv4_import_chain_expr", ""), "ipv4_import_chain_box", "no parameters and a bool result"},
		{"expression with a statement", chain("ipv4_import_chain", "raw", "ipv4_import_chain_expr", "true; accept"), "ipv4_import_chain_box", "one condition"},
		{"expression closing the condition", chain("ipv4_import_chain", "raw", "ipv4_import_chain_expr", "true) then accept; if (true"), "ipv4_import_chain_box", "parentheses"},
		{"expression with a comment", chain("ipv4_import_chain", "raw", "ipv4_import_chain_expr", "true # )"), "ipv4_import_chain_box", "comment"},
		{"expression with open parenthesis", chain("ipv4_import_chain", "raw", "ipv4_import_chain_expr", "(true"), "ipv4_import_chain_box", "parentheses"},
		{"unknown tag", chain("ipv4_import_chain", "fn:ok_v4", "ipv4_import_chain_expr", "", "ipv4_import_tags", "NOT_DEFINED"), "ipv4_import_tags", "not a named community"},
		{"standard community field too large", chain("ipv4_import_chain", "fn:ok_v4", "ipv4_import_chain_expr", "", "ipv4_import_tags", "70000:1"), "ipv4_import_tags", "from 0 to 65535"},
		{"standard community tuple too large", chain("ipv4_import_chain", "fn:ok_v4", "ipv4_import_chain_expr", "", "ipv4_import_tags", "(65000, 70000)"), "ipv4_import_tags", "0..65535"},
		{"tuple of one part", chain("ipv4_import_chain", "fn:ok_v4", "ipv4_import_chain_expr", "", "ipv4_import_tags", "(65000)"), "ipv4_import_tags", "tuple like (65000, 666)"},
		{"prepend on import", chain("ipv4_import_chain", "fn:ok_v4", "ipv4_import_chain_expr", "", "ipv4_import_prepend", "1"), "ipv4_import_prepend", "what we announce"},
		{"prepend without any AS", builderForm("ipv4_export_mode", "chain", "ipv4_export_chain", "fn:ok_v4", "ipv4_export_chain_expr", "", "ipv4_export_prepend", "1"), "ipv4_export_prepend_as", "AS to prepend"},
		{"filter of another direction", builderForm("ipv6_import_mode", "filter", "ipv6_import_filter", "export_only_v6"), "ipv6_import_filter", "declares once for this channel direction"},
		{"none with entries", builderForm("ipv4_export_mode", "none", "ipv4_export_tags", "EDGE_TAG"), "ipv4_export_mode", "only apply to a chain"},
		{"clearing outside a chain", builderForm("ipv4_export_mode", "all", "ipv4_export_clear_communities", "1"), "ipv4_export_mode", "only apply to a chain"},
		{"extra closing the block", builderForm("extra", "}\nprotocol device {"), "extra", "do not read as BIRD code"},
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
