package web

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdaptiveRPKIShowsTheASPABindingReadOnlyAcrossAnEdit(t *testing.T) {
	conf := strings.Replace(adaptiveRPKIConf, "roa4 table r4;", "aspa table providers_local;\nroa4 table r4;", 1)
	conf = strings.Replace(conf, "  remote 192.0.2.10", "  aspa { table providers_local; };\n  remote 192.0.2.10", 1)
	env := rpkiEnv(t, conf)

	row := tableRowNaming(t, env.do(t, "GET", "/rpki", nil).Body.String(), "unnamed")
	if !strings.Contains(row, "roa4, roa6, aspa (providers_local)") {
		t.Errorf("the row should name the ASPA table: %s", row)
	}
	form := env.do(t, "GET", "/rpki/unnamed/edit", nil).Body.String()
	for _, want := range []string{"aspa channel", `providers_local <span class="badge">read-only</span>`} {
		if !strings.Contains(form, want) {
			t.Errorf("the form should contain %q", want)
		}
	}
	if strings.Contains(form, `name="aspa"`) {
		t.Error("the form offers an ASPA input")
	}

	assertSeeOther(t, postAdaptiveForm(t, env, "/rpki/unnamed/edit", url.Values{"refresh": {"600"}}), "refresh edit")

	candidate := writtenCandidateContent(t, env, storedDraft(t, env).Changes, "bird.conf")
	want := strings.Replace(conf, "refresh keep 900;", "refresh keep 600;", 1)
	if candidate != want {
		t.Errorf("candidate:\n%s\nwant:\n%s", candidate, want)
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "bgp.d"), 0o700); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, "bird.conf")
	writeAdaptiveFile(t, entry, candidate)
	assertBirdParses(t, entry)
}
