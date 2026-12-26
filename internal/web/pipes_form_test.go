package web

import (
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const pipeFormMain = adaptiveBirdConf + "ipv4 table t_edge;\nfilter ACCEPT_OUT { accept; }\n"

const pipeFormBody = `protocol pipe P_EDGE {
  table master4;
  peer table t_edge;
  import filter { accept; };
  import limit 10 action warn;
  export none; # keep this note
  max generation 20;
}
`

func pipeFormEnv(t *testing.T, pipe string) (env *testEnv, editPath, pipeFile string) {
	t.Helper()
	env, _ = newAdaptiveEnv(t)
	const name = "edge-pipe.conf"
	writeAdaptiveFile(t, env.confPath, pipeFormMain+"include \""+name+"\";\n")
	pipeFile = filepath.Join(filepath.Dir(env.confPath), name)
	writeAdaptiveFile(t, pipeFile, pipe)
	page := env.do(t, http.MethodGet, pipesPath, nil).Body.String()
	link := regexp.MustCompile(`href="(/policies/pipes/config/[a-f0-9]+)"`).FindStringSubmatch(tableRowNaming(t, page, "P_EDGE"))
	if link == nil {
		t.Fatalf("pipe list has no edit link: %s", page)
	}
	return env, link[1], pipeFile
}

func pipeFieldsForm(overrides url.Values) url.Values {
	form := url.Values{
		"action": {"save"}, "mode": {"fields"}, "name": {"P_NEW"},
		"table": {"master4"}, "peerTable": {"t_edge"},
		"importMode": {"chain"}, "exportMode": {"none"},
		"pipe_import_default_action": {"accept"},
	}
	for key, values := range overrides {
		form[key] = values
	}
	return form
}

func TestPipeEditorOffersFieldsAndBirdBlock(t *testing.T) {
	env, editPath, _ := pipeFormEnv(t, pipeFormBody)
	page := env.do(t, http.MethodGet, editPath, nil).Body.String()
	for _, want := range []string{
		`name="mode" value="fields" data-mode-radio checked`,
		`name="mode" value="source" data-mode-radio>`,
		`<option value="master4" selected>`,
		`<option value="t_edge" selected>`,
		`<option value="chain" selected>Numbered chain</option>`,
		`name="pipe_import_default_action"`,
		`Generated BIRD code`,
		`edge-pipe.conf`,
		`name="pipe_max_generation" class="mono control-number" inputmode="numeric" value="20"`,
		`import filter { accept; }`,
		`<option value="none" selected>`,
		`<option value="ACCEPT_OUT">`,
		`name="block"`,
		`/static/pipe-builder.js`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("pipe editor lacks %q", want)
		}
	}
}

func TestPipeEditStagesFieldChangesAndKeepsEveryOtherStatement(t *testing.T) {
	env, editPath, pipeFile := pipeFormEnv(t, pipeFormBody)
	form := pipeFieldsForm(url.Values{"name": {"P_EDGE"}, "exportMode": {"filter"}, "exportFilter": {"ACCEPT_OUT"}})
	assertSeeOther(t, postAdaptiveForm(t, env, editPath, form), "stage pipe field edit")
	draft := storedDraft(t, env).Changes
	if len(draft.Pipes) != 1 || draft.Pipes[0].Kind != configmap.ChangeUpdate || draft.Pipes[0].Name != "" {
		t.Fatalf("unexpected pipe draft: %+v", draft.Pipes)
	}
	want := strings.Replace(pipeFormBody, "export none;", "export filter ACCEPT_OUT;", 1)
	assertAdaptiveCandidateExact(t, env, draft, filepath.Base(pipeFile), want)
	if got := readAdaptiveFile(t, pipeFile); got != pipeFormBody {
		t.Errorf("staging changed the config file to %q", got)
	}
}

func TestPipeEditFieldsCanClearAndSetDirectives(t *testing.T) {
	env, editPath, pipeFile := pipeFormEnv(t, pipeFormBody)
	form := pipeFieldsForm(url.Values{"name": {"P_EDGE"}, "importMode": {"all"}, "exportMode": {""}})
	assertSeeOther(t, postAdaptiveForm(t, env, editPath, form), "stage pipe field edit")
	want := strings.NewReplacer("  import filter { accept; };\n", "  import all;\n", "  export none; # keep this note\n", "   # keep this note\n").Replace(pipeFormBody)
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, filepath.Base(pipeFile), want)
}

func TestPipeBuilderNormalizesACrlfStoredBody(t *testing.T) {
	const body = "  table master4;\r\n  peer table t_edge;\r\n  export none;"
	for _, tc := range []struct{ mode, body string }{
		{"none", strings.ReplaceAll(body, "\r\n", "\n")},
		{"", "  table master4;\n  peer table t_edge;"},
	} {
		page := pipePage{
			Config: &pipeConfigRow{Pipe: configmap.Pipe{Name: "P_EDGE", Body: body}},
			Form:   pipeFormFromBody(strings.ReplaceAll(body, "\r\n", "\n")),
			Edit:   &pipeEditBuilder{Export: pipeDirectionView{pipeFilterView: pipeFilterView{Direction: "export", Filter: configmap.PipeFilter{Kind: configmap.PipeFilterNone}}}},
			Tables: []string{"master4", "t_edge"},
		}
		r := &http.Request{PostForm: url.Values{"table": {"master4"}, "peerTable": {"t_edge"}, "exportMode": {tc.mode}}}
		want := "protocol pipe P_EDGE {\n" + tc.body + "\n}"
		if got, err := page.postPipeBuilder(r, false); err != nil || got != want {
			t.Errorf("built %q, want %q (err %v)", got, want, err)
		}
	}
}

func TestNewPipeStagesFromFields(t *testing.T) {
	env, _ := newAdaptiveEnv(t)
	writeAdaptiveFile(t, env.confPath, pipeFormMain)
	form := pipeFieldsForm(url.Values{"importMode": {"all"}})
	assertSeeOther(t, postAdaptiveForm(t, env, pipesPath+"/new", form), "stage new pipe from fields")
	block := "protocol pipe P_NEW {\n  table master4;\n  peer table t_edge;\n  import all;\n  export none;\n}"
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bird.conf", pipeFormMain+"\n"+block+"\n")
}

func TestPipeFieldsRefuseInputTheFormCannotStage(t *testing.T) {
	env, editPath, _ := pipeFormEnv(t, pipeFormBody)
	for _, tc := range []struct {
		name, path string
		form       url.Values
		message    string
	}{
		{"new without name", pipesPath + "/new", pipeFieldsForm(url.Values{"name": {"bad name"}}), "Give the new pipe a name"},
		{"new without peer table", pipesPath + "/new", pipeFieldsForm(url.Values{"peerTable": {""}}), "Choose the table and the peer table"},
		{"same table twice", pipesPath + "/new", pipeFieldsForm(url.Values{"peerTable": {"master4"}, "importMode": {"all"}}), "two different tables"},
		{"undeclared table", pipesPath + "/new", pipeFieldsForm(url.Values{"peerTable": {"t_missing"}}), "Choose a peer table the config declares."},
		{"undeclared filter", pipesPath + "/new", pipeFieldsForm(url.Values{"exportMode": {"filter"}, "exportFilter": {"NOPE"}, "importMode": {""}}), "Export filter: choose a filter declared before this pipe."},
		{"keep without statement", pipesPath + "/new", pipeFieldsForm(url.Values{"importMode": {"keep"}}), "Import filter: there is no unstructured policy to keep."},
		{"unknown mode", editPath, pipeFieldsForm(url.Values{"exportMode": {"maybe"}}), "Export filter: choose a policy mode."},
		{"unchanged", editPath, pipeFieldsForm(url.Values{"name": {"P_EDGE"}}), "The pipe did not change."},
	} {
		rec := postAdaptiveForm(t, env, tc.path, tc.form)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.message) {
			t.Errorf("%s: status %d, want refusal %q", tc.name, rec.Code, tc.message)
		}
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Errorf("refused posts left a draft: ok=%v err=%v", ok, err)
	}
}

func TestPipeWithDuplicateDirectivesOpensInBirdBlockOnly(t *testing.T) {
	const body = "protocol pipe P_EDGE {\n  table master4;\n  table master6;\n  peer table t_edge;\n}\n"
	env, editPath, _ := pipeFormEnv(t, body)
	page := env.do(t, http.MethodGet, editPath, nil).Body.String()
	if !strings.Contains(page, "Edit it as BIRD block") || !strings.Contains(page, `value="source" data-mode-radio checked`) ||
		!strings.Contains(page, `value="fields" data-mode-radio disabled`) {
		t.Fatalf("editor did not fall back to BIRD block: %s", page)
	}
	rec := postAdaptiveForm(t, env, editPath, pipeFieldsForm(nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "The fields cannot edit this pipe") {
		t.Fatalf("fields post for an unrepresentable pipe: status %d", rec.Code)
	}
	source := strings.Replace(body, "table master6;", "table master6; # kept", 1)
	assertSeeOther(t, postAdaptiveForm(t, env, editPath, url.Values{"action": {"save"}, "mode": {"source"}, "block": {strings.TrimSpace(source)}}), "stage BIRD block edit")
}
