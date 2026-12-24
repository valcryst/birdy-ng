package web

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdaptiveRPKIHostEditKeepsAStandalonePort(t *testing.T) {
	conf := strings.Replace(adaptiveRPKIConf, "remote 192.0.2.10 port 3323;", "remote 192.0.2.10;\n  port 3323;", 1)
	env := rpkiEnv(t, conf)
	row := tableRowNaming(t, env.do(t, "GET", "/rpki", nil).Body.String(), "unnamed")
	if !strings.Contains(row, "192.0.2.10:3323") {
		t.Errorf("the row should show the standalone port: %s", row)
	}
	form := env.do(t, "GET", "/rpki/unnamed/edit", nil).Body.String()
	assertRPKIInputsReadOnly(t, form, map[string]bool{"host": false, "port": true})
	if line := rpkiInputLine(t, form, "port"); !strings.Contains(line, `value="3323"`) {
		t.Errorf("port field = %s", line)
	}

	assertSeeOther(t, postAdaptiveForm(t, env, "/rpki/unnamed/edit", url.Values{"host": {"192.0.2.11"}}), "host edit")

	candidate := writtenCandidateContent(t, env, storedDraft(t, env).Changes, "bird.conf")
	want := strings.Replace(conf, "remote 192.0.2.10;", "remote 192.0.2.11;", 1)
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
