package web

import (
	"bytes"
	"strings"
	"testing"

	birdconf "github.com/valcryst/birdy-ng/internal/render"
	"github.com/valcryst/birdy-ng/internal/store"
)

func TestChangesCandidateChecks(t *testing.T) {
	for _, mode := range []string{store.ConfigModeNative, store.ConfigModeAdaptive} {
		t.Run(mode, func(t *testing.T) {
			v := changesView{
				Active: "changes/candidate", ConfigMode: mode, Ownership: "owned",
				InSync: true, Check: birdconf.CheckResult{OK: true, Output: "Configuration OK"},
			}
			var buf bytes.Buffer
			if err := tmpl.ExecuteTemplate(&buf, "changes.html", v); err != nil {
				t.Fatal(err)
			}
			page := buf.String()
			for _, want := range []string{`<small>In sync</small>`, `class="changes-checks"`, "Candidate and running config", "Syntax check"} {
				if !strings.Contains(page, want) {
					t.Errorf("in-sync candidate missing %q", want)
				}
			}
			for _, unwanted := range []string{"Nothing to apply.", "Ready to apply", "Review before you apply this"} {
				if strings.Contains(page, unwanted) {
					t.Errorf("in-sync candidate contains %q", unwanted)
				}
			}

			v.Check = birdconf.CheckResult{Output: "syntax error in candidate"}
			v.Warnings = []birdconf.Warning{{Message: "Check the export policy"}}
			buf.Reset()
			if err := tmpl.ExecuteTemplate(&buf, "changes.html", v); err != nil {
				t.Fatal(err)
			}
			page = buf.String()
			for _, want := range []string{`<strong>Apply</strong><small>Blocked</small>`, "Fix the syntax error before applying", "syntax error in candidate", "Review before you apply this", "Check the export policy"} {
				if !strings.Contains(page, want) {
					t.Errorf("candidate with problems missing %q", want)
				}
			}
		})
	}
}
