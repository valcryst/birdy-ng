package web

import (
	"net/url"
	"strings"
	"testing"
)

const operandConf = `define OWNAS = 65550;
define SINK = 192.0.2.66;
define SINK6 = 2001:db8::66;
define PREF_LOW = 50;
define PRIVATE_ASNS = [ 64512..65534, 4200000000..4294967294 ];
define ALL_MARKS = [ (OWNAS, *, *) ];
define PAIR_MARKS = [ (64500, 1..9), (64500, 20) ];
define TARGETS = [ (rt, OWNAS, *) ];
define NETS = [ 192.0.2.0/24+ ];
function mark(int site; pair tag) { bgp_community.add(tag); }
function tidy() { bgp_med = 0; }
protocol bgp EDGE {
  local as OWNAS;
  neighbor 192.0.2.1 as 65551;
  ipv4 {
    import filter { mark(1, (64500, 1)); bgp_local_pref = PREF_LOW; accept; };
    export none;
  };
}
define LATE = 7;
function late() { bgp_med = 1; }
`

func TestRuleOperandsNameWhatAnActionCanUse(t *testing.T) {
	reader := chainRulesReaderForFixture(t, operandConf)
	got := map[string]string{}
	for _, operand := range reader.catalog.Operands {
		got[operand.Name] = strings.TrimSpace(operand.Kind + " " + operand.Attribute + " " + operand.Detail)
	}
	for name, want := range map[string]string{
		"SINK":         "address  192.0.2.66",
		"SINK6":        "address  2001:db8::66",
		"PREF_LOW":     "number  50",
		"PRIVATE_ASNS": "as-set  [64512..65534, 4200000000..4294967294]",
		"ALL_MARKS":    "community-set bgp_large_community [(OWNAS, *, *)]",
		"PAIR_MARKS":   "community-set bgp_community [(64500, 1..9), (64500, 20)]",
		"TARGETS":      "community-set bgp_ext_community [(rt, OWNAS, *)]",
		"NETS":         "",
		"mark":         "function  int site; pair tag",
		"tidy":         "function",
	} {
		if got[name] != want {
			t.Errorf("%s = %q, want %q", name, got[name], want)
		}
	}
}

func TestPeerRulesOfferOnlyWhatBIRDHasRead(t *testing.T) {
	env, _ := newAdaptiveEnv(t)
	writeAdaptiveFile(t, env.confPath, operandConf)
	page := env.do(t, "GET", "/peers/EDGE/edit", nil).Body.String()
	_, list, _ := strings.Cut(page, "data-rule-operands>")
	list, _, _ = strings.Cut(list, "</datalist>")
	for name, want := range map[string]bool{"SINK": true, "mark": true, "tidy": true, "ALL_MARKS": true, "LATE": false, "late": false} {
		if got := strings.Contains(list, `<option value="`+name+`"`); got != want {
			t.Errorf("%s offered is %v, want %v", name, got, want)
		}
	}
	if !strings.Contains(page, `name="ipv4_import_default_act_1_number"`) || !strings.Contains(page, `value="PREF_LOW"`) {
		t.Error("a local preference from a define is not shown as an action")
	}
}

func TestAttributeFromADefineIsStaged(t *testing.T) {
	env, _ := newAdaptiveEnv(t)
	writeAdaptiveFile(t, env.confPath, operandConf)
	rec := postAdaptiveForm(t, env, "/peers/EDGE/edit", url.Values{
		"neighbor": {"192.0.2.1"}, "ipv4_import": {"chain"},
		"ipv4_import_default_action":       {"accept"},
		"ipv4_import_default_act_0_kind":   {"med"},
		"ipv4_import_default_act_0_number": {"PREF_LOW"},
	})
	assertSeeOther(t, rec, "a MED from a define")
	channels := onlyPeerChange(t, storedDraft(t, env)).Channels
	if len(channels) != 1 || channels[0].ImportChain == nil || !strings.Contains(channels[0].ImportChain.Body, "bgp_med = PREF_LOW;") {
		t.Errorf("staged %+v", channels)
	}
}
