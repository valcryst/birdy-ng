package web

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestChangesOpensDiffOfChangedFiles(t *testing.T) {
	env, drafts := newAdaptiveEnv(t)
	saveTestDraft(t, env, drafts, configmap.Draft{PrefixSets: []configmap.SetDraft{{
		Name: "zz_test_prefixes", Kind: configmap.ChangeCreate, Entries: []string{"192.0.2.0/24"},
	}}})

	page := env.do(t, http.MethodGet, "/changes", nil).Body.String()

	if !regexp.MustCompile(`class="file-entry file-[a-z]+" open>`).MatchString(page) {
		t.Error("a changed file's diff should be open in the adaptive page")
	}
	if !strings.Contains(page, `href="?tab=diff#changes-diff"`) {
		t.Error("the page should link to the per-file diff")
	}
}
