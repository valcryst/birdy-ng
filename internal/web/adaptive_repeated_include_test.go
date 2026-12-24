package web

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestAdaptiveCreateTargetsLeaveOutAReusedInclude(t *testing.T) {
	env := policyEnv(t)
	writeAdaptiveFile(t, env.confPath, adaptivePolicyConf+"include \"shared.conf\";\ninclude \"shared.conf\";\n")
	shared := filepath.Join(filepath.Dir(env.confPath), "shared.conf")
	writeAdaptiveFile(t, shared, "# shared\n")
	adoptValidAdaptiveConfig(t, env)
	form, err := env.srv.adaptiveFunctionForm("", "")
	if err != nil || !form.CanSave {
		t.Fatalf("new form not available: %+v (%v)", form, err)
	}

	scope := env.srv.newFunctionRuleScope(form)

	if slices.ContainsFunc(form.Files, func(f adaptivePolicyFile) bool { return f.Path == shared }) {
		t.Errorf("a file read twice is offered as a create target: %+v", form.Files)
	}
	if !slices.Contains(scope[env.confPath].Symbols, "lab_helper()") {
		t.Errorf("scope at the entry file = %+v", scope[env.confPath])
	}
}
