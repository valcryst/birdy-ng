package web

import (
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
)

const adaptiveFilterLocalsDeclaration = "filter export_local\nint hop_count; # per route\nbgppath walked;\n{\n"

const adaptiveFilterLocalsConf = "router id 192.0.2.1;\n" +
	adaptiveFilterLocalsDeclaration +
	"  hop_count = 1;\n  if hop_count = 1 then accept;\n  reject;\n}\n" +
	"protocol device {}\n" +
	"protocol bgp edge {\n  local 192.0.2.1 as 64496;\n  neighbor 192.0.2.2 as 64497;\n" +
	"  ipv4 { import none; export filter export_local; };\n}\n"

func filterLocalsEnv(t *testing.T) *testEnv {
	t.Helper()
	return filterConfigEnv(t, adaptiveFilterLocalsConf)
}

func filterConfigEnv(t *testing.T, conf string) *testEnv {
	t.Helper()
	env := localPeerEnv(t)
	writeAdaptiveFile(t, env.confPath, conf)
	adoptValidAdaptiveConfig(t, env)
	if bin := os.Getenv("BIRDY_TEST_BIRD_BINARY"); bin != "" {
		env.srv.birdBinary = bin
	}
	return env
}

func TestAdaptiveFilterWithLocalsStaysListedEditableAndReopens(t *testing.T) {
	env := filterLocalsEnv(t)
	const path = "/policies/export_local/edit"
	if list := env.do(t, http.MethodGet, "/policies", nil).Body.String(); !strings.Contains(list, `href="`+path+`"`) {
		t.Fatal("the filter list lacks export_local")
	}
	shown := adaptiveFilterLocalsDeclaration + "  hop_count = 1;\n  if hop_count = 1 then accept;\n  reject;\n}"
	if page := env.do(t, http.MethodGet, path+"?mode=code", nil).Body.String(); !strings.Contains(page, ">"+shown+"</textarea>") {
		t.Fatal("the code editor does not show the declaration with its locals")
	}
	edited := strings.Replace(shown, "hop_count = 1;", "hop_count = 2;", 1)

	rec := postAdaptiveForm(t, env, path, url.Values{"block": {strings.ReplaceAll(edited, "\n", "\r\n")}})

	assertSeeOther(t, rec, "edit a filter with locals")
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bird.conf",
		strings.Replace(adaptiveFilterLocalsConf, "hop_count = 1;", "hop_count = 2;", 1))
	if page := env.do(t, http.MethodGet, path+"?mode=code", nil).Body.String(); !strings.Contains(page, ">"+edited+"</textarea>") {
		t.Error("reopening lost the staged body or the locals")
	}
}

func TestAdaptiveFilterRefusesHeaderTriviaChanges(t *testing.T) {
	shown := adaptiveFilterLocalsDeclaration + "  hop_count = 2;\n  accept;\n}"
	tests := []struct{ name, block string }{
		{"comment before the brace", strings.Replace(shown, "\n{\n", "\n# reviewed\n{\n", 1)},
		{"comment before the declaration", "# reviewed\n" + shown},
		{"comment before the name", strings.Replace(shown, "filter ", "filter /* reviewed */ ", 1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := filterLocalsEnv(t)

			rec := postAdaptiveForm(t, env, "/policies/export_local/edit", url.Values{"block": {tt.block}})

			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Keep the declaration and outer braces") {
				t.Errorf("status %d, want the form with the declaration refusal", rec.Code)
			}
			if _, stored, err := localDrafts(t, env).CurrentDraft(); err != nil || stored {
				t.Errorf("CurrentDraft stored = %v, err = %v, want no draft", stored, err)
			}
		})
	}
}

func TestAdaptiveFilterHeaderCommentsMustStayAsWritten(t *testing.T) {
	heads := []struct{ name, head, comment string }{
		{"before the brace", "filter export_local # per route\n{\n", "# per route"},
		{"before the name", "filter /* per route */ export_local {\n", "/* per route */ "},
	}
	for _, tt := range heads {
		conf := "router id 192.0.2.1;\n" + tt.head + "  accept;\n}\nprotocol device {}\n"
		block := tt.head + "  reject;\n}"

		t.Run(tt.name+" unchanged", func(t *testing.T) {
			env := filterConfigEnv(t, conf)

			rec := postAdaptiveForm(t, env, "/policies/export_local/edit", url.Values{"block": {block}})

			assertSeeOther(t, rec, "edit the body below a header comment")
			assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bird.conf",
				strings.Replace(conf, "accept;", "reject;", 1))
		})
		refused := map[string]string{
			"edited":  strings.Replace(block, "per route", "per peer", 1),
			"removed": strings.Replace(block, tt.comment, "", 1),
		}
		for change, posted := range refused {
			t.Run(tt.name+" "+change, func(t *testing.T) {
				env := filterConfigEnv(t, conf)

				rec := postAdaptiveForm(t, env, "/policies/export_local/edit", url.Values{"block": {posted}})

				if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Keep the declaration and outer braces") {
					t.Errorf("status %d, want the form with the declaration refusal", rec.Code)
				}
			})
		}
	}
}

func TestAdaptiveFilterCloneCarriesLocals(t *testing.T) {
	env := filterLocalsEnv(t)
	const path = "/policies/new?clone=export_local"
	body := "  hop_count = 3;\n  accept;"

	rec := env.do(t, http.MethodPost, "/policies/new", url.Values{
		"name": {"export_copy"}, "clone": {"export_local"}, "body": {body},
		"draftView": {shownDraftView(t, env, path)},
	})

	assertSeeOther(t, rec, "clone a filter with locals")
	got := writtenCandidateContent(t, env, storedDraft(t, env).Changes, "bird.conf")
	if want := "filter export_copy\nint hop_count; # per route\nbgppath walked;\n{\n" + body + "\n}\n"; !strings.Contains(got, want) {
		t.Errorf("candidate lacks the cloned declaration:\n%s", got)
	}
}
