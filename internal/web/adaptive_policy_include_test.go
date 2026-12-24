package web

import "testing"

func TestPolicyRuleBuilderRefusesABodyWithAnInclude(t *testing.T) {
	_, err := projectFilterRules("  if true then accept;\n  include \"rest.conf\";\n  reject;")

	if err == nil || err.Error() != "policy body with an include" {
		t.Errorf("projectFilterRules error = %v, want the include refusal", err)
	}
}

func TestPolicyRuleBuilderAcceptsIncludeAsAName(t *testing.T) {
	if _, err := projectFilterRules("  int include;\n  include = 1;\n  accept;"); err != nil {
		t.Errorf("projectFilterRules error = %v", err)
	}
}
