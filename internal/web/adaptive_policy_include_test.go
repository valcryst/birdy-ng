package web

import "testing"

func TestFunctionRuleBuilderRefusesABodyWithAnInclude(t *testing.T) {
	_, err := projectFunctionRules("  if true then return true;\n  include \"rest.conf\";\n  return false;")

	if err == nil || err.Error() != "function body with an include" {
		t.Errorf("projectFunctionRules error = %v, want the include refusal", err)
	}
}

func TestFunctionRuleBuilderAcceptsIncludeAsAName(t *testing.T) {
	if _, err := projectFunctionRules("  int include;\n  include = 1;\n  accept;"); err != nil {
		t.Errorf("projectFunctionRules error = %v", err)
	}
}
