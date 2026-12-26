package web

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const pipeBuilderFixture = `protocol pipe P_EDGE {
  table master4;
  peer table t_edge;
  export filter {
    if is_edge() then { preference = 120; accept; }
    else reject;
  };
  import filter {
    if (net = 0.0.0.0/0 || is_edge()) then reject;
    else accept;
  };
  import limit (20 + 1) action warn;
  export limit off;
  max generation 30;
  description "Regional routes";
  hostname "edge";
  rpki reload off;
  debug { states, routes };
  preference 100;
}
`

func pipeBuilderEnv(t *testing.T, block string) (*testEnv, string, string) {
	t.Helper()
	env, edit, file := pipeFormEnv(t, block)
	main := readAdaptiveFile(t, env.confPath)
	main = strings.Replace(main, "include", "function is_edge() -> bool { return net.len = 24; }\ninclude", 1)
	writeAdaptiveFile(t, env.confPath, main)
	if bin := os.Getenv("BIRDY_TEST_BIRD_BINARY"); bin != "" {
		env.srv.birdBinary = bin
	}
	assertBirdParses(t, env.confPath)
	return env, edit, file
}

func pipeBuilderForm() url.Values {
	return pipeFieldsForm(url.Values{
		"name": {"P_EDGE"}, "exportMode": {"chain"},
		"pipe_export_default_action": {"reject"}, "pipe_export_rule_0_action": {"accept"},
		"pipe_export_rule_0_cond_0_kind": {"function"}, "pipe_export_rule_0_cond_0_text": {"is_edge"},
		"pipe_export_rule_0_act_0_kind": {"preference"}, "pipe_export_rule_0_act_0_number": {"120"},
		"pipe_import_rule_0_action": {"reject"}, "pipe_import_rule_0_match": {"any"},
		"pipe_import_rule_0_cond_0_kind": {"prefix"}, "pipe_import_rule_0_cond_0_op": {"="}, "pipe_import_rule_0_cond_0_text": {"0.0.0.0/0"},
		"pipe_import_rule_0_cond_1_kind": {"function"}, "pipe_import_rule_0_cond_1_text": {"is_edge"},
		"pipe_import_limit": {"(20 + 1)"}, "pipe_import_limit_action": {"warn"}, "pipe_export_limit": {"off"},
		"pipe_max_generation": {"30"}, "pipe_rpki_reload": {"off"}, "pipe_debug": {"{ states, routes }"},
	})
}

func TestPipeEditProjectsBothPoliciesAndPipeOptions(t *testing.T) {
	env, path, _ := pipeBuilderEnv(t, pipeBuilderFixture)
	page := env.do(t, http.MethodGet, path, nil).Body.String()
	for _, want := range []string{
		`name="name" class="mono" value="P_EDGE"`, `name="pipe_export_rule_0_cond_0_kind"`, `name="pipe_import_rule_0_cond_1_kind"`,
		`<option value="prefix" selected>Exact prefix</option>`, `<option value="is_edge" selected>is_edge()</option>`, `<option value="preference" selected>Preference</option>`,
		`name="pipe_import_limit" class="mono control-number" value="(20 &#43; 1)"`, `<option value="warn" selected>Warn</option>`,
		`name="pipe_debug" class="mono control-choice" value="{ states, routes }"`, `name="pipe_description" class="control-text" value="Regional routes"`, `preference 100;`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("edit page lacks %q", want)
		}
	}
	if strings.Contains(page, `name="pipe_preference"`) || strings.Contains(page, `name="pipe_hostname"`) || strings.Contains(page, `Keep as written</option>`) {
		t.Error("the editor exposed the inert pipe preference or failed to project a policy")
	}
	form := pipeBuilderForm()
	unchanged := postAdaptiveForm(t, env, path, form)
	if !strings.Contains(unchanged.Body.String(), "The pipe did not change.") {
		t.Fatal("unchanged builder form would rewrite its policies")
	}
}

func TestPipeEditClearsALimitWithItsAction(t *testing.T) {
	env, path, file := pipeBuilderEnv(t, pipeBuilderFixture)
	form := pipeBuilderForm()
	form.Set("pipe_import_limit", "")
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "clear pipe import limit")
	text := writtenCandidateContent(t, env, storedDraft(t, env).Changes, filepath.Base(file))
	if strings.Contains(text, "import limit") || !strings.Contains(text, "export limit off;") {
		t.Errorf("clearing the import limit left:\n%s", text)
	}
}

func TestPipeEditPreviewAndStageUseTheSameCandidate(t *testing.T) {
	env, path, file := pipeBuilderEnv(t, pipeBuilderFixture)
	form := pipeBuilderForm()
	form.Set("name", "P_RENAMED")
	form.Set("pipe_export_rule_0_act_0_number", "110")
	form.Set("pipe_debug", "{ routes, filters }")
	form.Set("pipe_description", "Mein Peering mit OpenAI")
	form.Set("pipe_import_limit_action", "block")
	form.Set("pipe_max_generation", "31")
	page := env.do(t, http.MethodGet, path, nil).Body.String()
	form.Set("draftView", draftViewField.FindStringSubmatch(page)[1])
	var preview previewResp
	rec := env.do(t, http.MethodPost, path+"/preview", form)
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil || preview.Err != "" || preview.File != filepath.Base(file) {
		t.Fatalf("pipe preview: %+v, %v", preview, err)
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("preview left a draft: %v, %v", ok, err)
	}
	assertSeeOther(t, env.do(t, http.MethodPost, path, form), "stage pipe builder edit")
	want := strings.NewReplacer(
		"protocol pipe P_EDGE", "protocol pipe P_RENAMED", "    if is_edge() then { preference = 120; accept; }\n    else reject;", "    if (is_edge()) then {\n      preference = 110;\n      accept;\n    }\n    reject;",
		"action warn", "action block", "generation 30", "generation 31", "{ states, routes }", "{ routes, filters }",
		`description "Regional routes"`, `description "Mein Peering mit OpenAI"`,
	).Replace(pipeBuilderFixture)
	if preview.Preview+"\n" != want {
		t.Errorf("preview =\n%s\nwant:\n%s", preview.Preview, want)
	}
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, filepath.Base(file), want)
	var stale previewResp
	rec = env.do(t, http.MethodPost, path+"/preview", form)
	if err := json.Unmarshal(rec.Body.Bytes(), &stale); err != nil || stale.Err != staleDraftViewRefusal || stale.Preview != "" {
		t.Fatalf("stale pipe preview: %+v, %v", stale, err)
	}
	if got := readAdaptiveFile(t, file); got != pipeBuilderFixture {
		t.Error("stage wrote the source file")
	}
}

func TestPipeEditResolvesInheritedTablesAndKeepsCommentedPolicy(t *testing.T) {
	const block = `template pipe BASE {
  table master4;
  peer table t_edge;
}
protocol pipe P_EDGE from BASE {
  import where net.len >= 24;
  export filter { # preserve this note
    accept;
  };
}
`
	env, path, file := pipeBuilderEnv(t, block)
	page := env.do(t, http.MethodGet, path, nil).Body.String()
	for _, want := range []string{"Inherited: master4", "Inherited: t_edge", `value="chain" selected`, `value="keep" selected`, `value="prefix-length" selected`} {
		if !strings.Contains(page, want) {
			t.Errorf("edit page lacks %q", want)
		}
	}
	form := url.Values{
		"mode": {"fields"}, "action": {"save"}, "importMode": {"chain"}, "exportMode": {"keep"},
		"pipe_import_rule_0_action": {"accept"}, "pipe_import_default_action": {"reject"},
		"pipe_import_rule_0_cond_0_kind": {"prefix-length"}, "pipe_import_rule_0_cond_0_op": {">="},
		"pipe_import_rule_0_cond_0_text": {"24"},
	}
	if rec := postAdaptiveForm(t, env, path, form); !strings.Contains(rec.Body.String(), "The pipe did not change.") {
		t.Fatal("an unchanged where condition would rewrite the pipe")
	}
	form.Set("pipe_import_rule_0_cond_0_text", "25")
	form.Set("peerTable", "master6")
	if rec := postAdaptiveForm(t, env, path, form); !strings.Contains(rec.Body.String(), "must have the same network type") {
		t.Fatal("mixed inherited and local table types were not refused")
	}
	form.Del("peerTable")
	form.Set("exportMode", "invalid")
	if rec := postAdaptiveForm(t, env, path, form); !strings.Contains(rec.Body.String(), `value="keep">Keep as written`) {
		t.Fatal("failed replacement hid the original policy")
	}
	form.Set("exportMode", "keep")
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "stage inherited pipe edit")
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, filepath.Base(file), strings.Replace(block, "import where net.len >= 24;", "import filter {\n    if (net.len >= 25) then accept;\n    reject;\n  };", 1))
}
