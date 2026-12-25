package configmap_test

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestUntypedFunctionsAreCallableWhenAReturnIsABool(t *testing.T) {
	const head = `define LOCAL = [ 192.0.2.0/24+ ];
function typed() -> bool { return true; }
function untyped() { return net ~ LOCAL; }
function number() { return 5; }
`
	for name, tc := range map[string]struct {
		signature, body string
		want            bool
	}{
		"literal":              {"()", "return false;", true},
		"comparison":           {"()", "return net.len > 24;", true},
		"match in a group":     {"()", "return (net ~ LOCAL);", true},
		"negation":             {"()", "return !untyped();", true},
		"defined":              {"()", "return defined(bgp_med);", true},
		"in a branch":          {"()", "if net.len > 24 then return true; accept;", true},
		"in an else":           {"()", "if net.len > 24 then reject; else return true;", true},
		"in a case":            {"()", "case net.type { NET_IP4: return net.len > 24; else: return false; }", true},
		"typed function":       {"()", "return typed();", true},
		"untyped function":     {"()", "return untyped();", true},
		"number":               {"()", "return 5;", false},
		"function of a number": {"()", "return number();", false},
		"unknown variable":     {"()", "bool x; x = true; return x;", false},
		"no return":            {"()", "bgp_med = 10;", false},
		"declared number":      {"() -> int", "return 5;", false},
		"parameter":            {"(int limit)", "return net.len > limit;", false},
	} {
		t.Run(name, func(t *testing.T) {
			parsed, _ := parseConfigFiles(t, birdConf(head+"function probe"+tc.signature+" { "+tc.body+" }\n"))
			functions := configmap.ProjectConfig(parsed).Functions
			if got := functions[len(functions)-1].CallableBool(); got != tc.want {
				t.Errorf("callable = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestApplyDraftPeerChannelCallsAnUntypedFunction(t *testing.T) {
	const config = `function too_long() { return net.len > 24; }

protocol bgp P {
  local as 64496;
  neighbor 192.0.2.1 as 64497;
  ipv4 {
    import none;
    export none;
  };
}
`
	runWriteCases(t, []writeCase{{
		name: "a function without a declared result", files: birdConf(config),
		draft: chainDraftFor("P", "import", "if (too_long()) then reject;\naccept;", "too_long"),
		want:  birdConf(with(config, "    import none;", "    import filter {\n      if (too_long()) then reject;\n      accept;\n    };")),
	}})
}
