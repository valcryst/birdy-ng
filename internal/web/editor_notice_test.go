package web

import (
	"net/http"
	"strings"
	"testing"
)

func TestAdaptiveAddAndEditFormsUseTheHeaderSaveNotice(t *testing.T) {
	env := policyEnv(t)
	for _, path := range []string{
		adaptiveFilterNewPath, adaptiveFilterNewPath + "?mode=code", "/policies/orphan_export/edit", "/policies/orphan_export/edit?mode=code",
		functionBuilderPath, "/policies/functions/new", "/policies/functions/lab_helper/edit", "/policies/functions/lab_helper/edit?mode=code",
		"/peers/new", "/peers/AS702_SR3_V4/edit", "/peers/templates/new", "/peers/templates/verizon/edit",
	} {
		assertHeaderSaveNotice(t, env, path)
	}
	pipes, editPath, _ := pipeFormEnv(t, pipeBuilderFixture)
	assertHeaderSaveNotice(t, pipes, newPipePath)
	assertHeaderSaveNotice(t, pipes, editPath)
}

func assertHeaderSaveNotice(t *testing.T, env *testEnv, path string) {
	t.Helper()
	rec := env.do(t, http.MethodGet, path, nil)
	if rec.Code != http.StatusOK || strings.Count(rec.Body.String(), `data-editor="header"`) != 1 {
		t.Errorf("GET %s (HTTP %d) should have one form with a header save notice", path, rec.Code)
	}
}
