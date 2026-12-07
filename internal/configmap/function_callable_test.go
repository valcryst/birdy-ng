package configmap_test

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestFunctionCallableBoolNeedsNoParametersAndABoolResult(t *testing.T) {
	tests := []struct {
		signature string
		params    int
		returns   string
		callable  bool
	}{
		{"() -> bool", 0, "bool", true},
		{"()", 0, "", false},
		{"() -> int", 0, "int", false},
		{"(int asn) -> bool", 1, "bool", false},
		{"(int asn; prefix net) -> bool", 2, "bool", false},
		{"() -> bool int old_style;", 0, "bool", true},
	}
	for _, test := range tests {
		function := configmap.Function{Name: "f", Signature: test.signature}
		got, ok := function.ParsedSignature()
		if !ok || got.Params != test.params || got.ReturnType != test.returns {
			t.Errorf("%q parsed as %+v (ok=%v), want %d parameters returning %q", test.signature, got, ok, test.params, test.returns)
		}
		if function.CallableBool() != test.callable {
			t.Errorf("%q callable = %v, want %v", test.signature, function.CallableBool(), test.callable)
		}
	}
}

func TestFunctionChannelMarkerReadsOnlyTheFirstLineOfText(t *testing.T) {
	marked := configmap.Function{Text: "\n  # birdy-channel: ipv6 export\n  return true;"}
	if got := marked.ChannelMarker(); got.Family != "ipv6" || got.Direction != "export" {
		t.Errorf("marker = %+v, want ipv6 export", got)
	}
	late := configmap.Function{Text: "  return true;\n  # birdy-channel: ipv6 export"}
	if got := late.ChannelMarker(); got.Stated {
		t.Errorf("a marker below the first statement stated %+v, want none", got)
	}
}
