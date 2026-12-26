package web

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const newPipePath = pipesPath + "/new"

func newPipeBuilderEnv(t *testing.T) (*testEnv, string, string) {
	t.Helper()
	env, _ := newAdaptiveEnv(t)
	included := filepath.Join(filepath.Dir(env.confPath), "symbols.conf")
	writeAdaptiveFile(t, included, `ipv4 table t_edge;
ipv6 table t_edge6;
define EDGE4 = [192.0.2.0/24];
define EDGE6 = [2001:db8::/32+];
function is_edge() -> bool { return net.len = 24; }
protocol pipe EARLY { table master4; peer table t_edge; export none; }
`)
	main := adaptiveBirdConf + `include "symbols.conf";
define PIPE_LIMIT = 25;
filter ENTRY_TAIL { accept; }
`
	writeAdaptiveFile(t, env.confPath, main)
	if bin := os.Getenv("BIRDY_TEST_BIRD_BINARY"); bin != "" {
		env.srv.birdBinary = bin
	}
	assertBirdParses(t, env.confPath)
	return env, main, included
}

func newPipePreview(t *testing.T, env *testEnv, form url.Values) previewResp {
	t.Helper()
	rec := env.do(t, http.MethodPost, newPipePath+"/preview", form)
	var result previewResp
	if err := json.Unmarshal(rec.Body.Bytes(), &result); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("preview status %d, response %s, parse error %v", rec.Code, rec.Body.String(), err)
	}
	return result
}

func TestNewPipeBuilderPreviewAndStage(t *testing.T) {
	env, main, included := newPipeBuilderEnv(t)
	symbols := readAdaptiveFile(t, included)
	page := env.do(t, http.MethodGet, newPipePath, nil).Body.String()
	for _, want := range []string{
		`data-preview-url="/policies/pipes/new/preview"`, `id="pipe-name"`, `bird.conf (entry file)`,
		`value="t_edge6" data-nettype="ipv6"`, `value="EDGE4" data-nettype="ipv4"`, `value="EDGE6" data-nettype="ipv6"`,
		`value="is_edge">is_edge()`, `value="ENTRY_TAIL"`, `Stage new pipe`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("new pipe page lacks %q", want)
		}
	}
	if strings.Contains(page, "Remove pipe") || strings.Contains(page, `<pre class="code-block">protocol pipe`) {
		t.Error("new pipe page showed an edit action or previewed an incomplete block")
	}
	if strings.Contains(page, "Prefix prefilter") || strings.Contains(page, "Where expression") {
		t.Fatal("new pipe page exposes raw policy fields")
	}
	form := pipeFieldsForm(url.Values{
		"exportMode": {"filter"}, "exportFilter": {"ENTRY_TAIL"},
		"pipe_import_rule_0_action": {"accept"}, "pipe_import_rule_0_cond_0_kind": {"prefix-set"},
		"pipe_import_rule_0_cond_0_text": {"EDGE4"}, "pipe_import_rule_0_act_0_kind": {"preference"},
		"pipe_import_rule_0_act_0_number": {"120"}, "pipe_import_default_action": {"reject"},
		"pipe_import_limit": {"PIPE_LIMIT"}, "pipe_import_limit_action": {"warn"}, "pipe_export_limit": {"10"},
		"pipe_max_generation": {"20"}, "pipe_rpki_reload": {"off"}, "pipe_description": {"Regional routes"},
		"block": {"protocol pipe NOT_THE_BUILDER {}"},
	})
	form.Set("draftView", shownDraftView(t, env, newPipePath))
	result := newPipePreview(t, env, form)
	want := `protocol pipe P_NEW {
  table master4;
  peer table t_edge;
  import filter {
    if (net ~ EDGE4) then {
      preference = 120;
      accept;
    }
    reject;
  };
  export filter ENTRY_TAIL;
  import limit PIPE_LIMIT action warn;
  export limit 10;
  max generation 20;
  rpki reload off;
  description "Regional routes";
}`
	if result.Err != "" || result.File != "bird.conf (entry file)" || result.Preview != want {
		t.Fatalf("unexpected preview for %q: %s\n%s", result.File, result.Err, result.Preview)
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("preview left a draft: %v, %v", ok, err)
	}
	assertSeeOther(t, env.do(t, http.MethodPost, newPipePath, form), "stage new pipe")
	draft := storedDraft(t, env).Changes
	if len(draft.Pipes) != 1 || draft.Pipes[0].Kind != configmap.ChangeCreate || draft.Pipes[0].File != "" {
		t.Fatalf("unexpected create: %+v", draft.Pipes)
	}
	assertAdaptiveCandidateExact(t, env, draft, "bird.conf", main+"\n"+result.Preview+"\n")
	if got := newPipePreview(t, env, form); got.Err != staleDraftViewRefusal || got.Preview != "" {
		t.Fatalf("stale preview: %+v", got)
	}
	if readAdaptiveFile(t, included) != symbols || readAdaptiveFile(t, env.confPath) != main {
		t.Fatal("preview or stage changed a source file")
	}
}

func TestNewPipePreviewShowsCompleteRulesWhileAnotherIsUnfinished(t *testing.T) {
	env, main, _ := newPipeBuilderEnv(t)
	form := pipeFieldsForm(url.Values{
		"pipe_import_rule_0_action": {"accept"}, "pipe_import_rule_0_cond_0_kind": {"function"},
		"pipe_import_rule_0_cond_0_text": {"is_edge"}, "pipe_import_rule_0_act_0_kind": {"med"},
		"pipe_import_rule_0_act_0_number": {"1"},
		"pipe_import_rule_1_action":       {"reject"}, "pipe_import_rule_1_cond_0_kind": {"expression"},
		"pipe_import_rule_1_cond_0_text": {""}, "pipe_import_default_action": {"reject"},
	})
	form.Set("draftView", shownDraftView(t, env, newPipePath))
	result := newPipePreview(t, env, form)
	if result.Err != "" || result.Note == "" || result.File != "bird.conf (entry file)" ||
		!strings.Contains(result.Preview, "if (is_edge()) then {\n      bgp_med = 1;\n      accept;") ||
		strings.Count(result.Preview, "if (") != 1 {
		t.Fatalf("unfinished rule hid or changed the finished rule: %+v", result)
	}
	if rec := env.do(t, http.MethodPost, newPipePath, form); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Rule 2, condition 1") {
		t.Fatalf("stage did not refuse the unfinished rule: %d", rec.Code)
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok || readAdaptiveFile(t, env.confPath) != main {
		t.Fatalf("preview or refused stage wrote a draft or config: draft %v, error %v", ok, err)
	}
	form.Set("pipe_import_rule_1_cond_0_text", "net.len = 32")
	result = newPipePreview(t, env, form)
	if result.Err != "" || result.Note != "" || !strings.Contains(result.Preview, "if (net.len = 32) then reject;") {
		t.Fatalf("completed rule did not return to live preview: %+v", result)
	}
	assertSeeOther(t, env.do(t, http.MethodPost, newPipePath, form), "stage completed rules")
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bird.conf", main+"\n"+result.Preview+"\n")
}

func TestNewPipePreviewRejectsInvalidCandidate(t *testing.T) {
	env, main, _ := newPipeBuilderEnv(t)
	form := pipeFieldsForm(url.Values{"importMode": {"all"}, "peerTable": {"t_edge6"}})
	form.Set("draftView", shownDraftView(t, env, newPipePath))
	form.Set("mode", "source")
	form.Set("block", "protocol pipe P_RAW { table master4; peer table t_edge; export none; }")
	if got := newPipePreview(t, env, form); got.Err != "" || !strings.Contains(got.Preview, "protocol pipe P_RAW {") || strings.Contains(got.Preview, "import all;") {
		t.Fatalf("BIRD block preview used builder fields: %+v", got)
	}
	form.Set("mode", "fields")
	if got := newPipePreview(t, env, form); !strings.Contains(got.Err, "same network type") || got.Preview != "" {
		t.Fatalf("mixed types preview: %+v", got)
	}
	form.Set("peerTable", "t_edge")
	form.Set("exportMode", "filter")
	form.Set("exportFilter", "MISSING_FILTER")
	if got := newPipePreview(t, env, form); !strings.Contains(got.Err, "declared before this pipe") || got.Preview != "" {
		t.Fatalf("unknown filter preview: %+v", got)
	}
	if os.Getenv("BIRDY_TEST_BIRD_BINARY") != "" {
		form.Set("mode", "source")
		form.Set("block", "protocol pipe P_NEW { table master4; peer table t_edge; export where UNKNOWN_DEFINE; }")
		if got := newPipePreview(t, env, form); !strings.Contains(got.Err, "CF_SYM_UNDEFINED") || got.Preview != "" {
			t.Fatalf("invalid block preview: %+v", got)
		}
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("refused previews left a draft: %v, %v", ok, err)
	}
	if readAdaptiveFile(t, env.confPath) != main {
		t.Fatal("refused previews changed the entry file")
	}
}

func TestNewPipeUsesPendingSymbolsAtEntryFileEnd(t *testing.T) {
	env, main, _ := newPipeBuilderEnv(t)
	body := "  accept;"
	saveTestDraft(t, env, localDrafts(t, env), configmap.Draft{Policies: []configmap.PolicyDraft{{
		Kind: configmap.ChangeCreate, Name: "PENDING_EXPORT", Body: &body,
	}}})
	page := env.do(t, http.MethodGet, newPipePath, nil).Body.String()
	if !strings.Contains(page, `value="PENDING_EXPORT"`) {
		t.Fatal("new pipe cannot see the staged filter")
	}
	form := pipeFieldsForm(url.Values{"importMode": {"all"}, "exportMode": {"filter"}, "exportFilter": {"PENDING_EXPORT"}})
	form.Set("draftView", shownDraftView(t, env, newPipePath))
	result := newPipePreview(t, env, form)
	if result.Err != "" || !strings.Contains(result.Preview, "export filter PENDING_EXPORT;") {
		t.Fatalf("preview using pending filter: %+v", result)
	}
	assertSeeOther(t, env.do(t, http.MethodPost, newPipePath, form), "stage pipe using pending filter")
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bird.conf", strings.Replace(main, "include \"bgp.d/", "filter PENDING_EXPORT {\n  accept;\n}\n\ninclude \"bgp.d/", 1)+"\n"+result.Preview+"\n")
}
