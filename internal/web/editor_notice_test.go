package web

import (
	"net/http"
	"strings"
	"testing"
)

func TestAddAndEditFormsShareTheEditorBar(t *testing.T) {
	env := policyEnv(t)
	for _, path := range []string{
		adaptiveFilterNewPath, adaptiveFilterNewPath + "?mode=code", "/policies/orphan_export/edit", "/policies/orphan_export/edit?mode=code",
		functionBuilderPath, "/policies/functions/new", "/policies/functions/lab_helper/edit", "/policies/functions/lab_helper/edit?mode=code",
		"/peers/new", "/peers/AS702_SR3_V4/edit", "/peers/templates/new", "/peers/templates/verizon/edit", "/peers/AS702_SR3_V4/clone",
		"/library/prefix-sets/new", "/library/as-sets/new", "/library/communities/new", "/library/static-routes/new",
		"/bmp/new", "/alerts/new",
	} {
		assertEditorBar(t, env, path)
	}
	pipes, editPath, _ := pipeFormEnv(t, pipeBuilderFixture)
	assertEditorBar(t, pipes, newPipePath)
	assertEditorBar(t, pipes, editPath)

	native := newTestEnv(t, false)
	for _, path := range []string{
		"/peers/new", "/peers/templates/new", "/policies/new", "/bmp/new", "/rpki/new", "/alerts/new",
		"/library/prefix-sets/new", "/library/as-sets/new", "/library/communities/new", "/library/static-routes/new",
	} {
		assertEditorBar(t, native, path)
	}
}

func assertEditorBar(t *testing.T, env *testEnv, path string) {
	t.Helper()
	rec := env.do(t, http.MethodGet, path, nil)
	if rec.Code != http.StatusOK || strings.Count(rec.Body.String(), ` data-editor`) != 2 || strings.Count(rec.Body.String(), `class="editor-bar"`) != 1 {
		t.Errorf("GET %s (HTTP %d) should have one editor bar and one form that reports to it", path, rec.Code)
	}
}
