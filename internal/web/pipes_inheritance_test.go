package web

import (
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

const inheritedPipeFixture = `ipv4 table t_spare;
template pipe BASE_TABLE {
  table master4;
  peer table t_spare;
}
template pipe BASE_PEER from BASE_TABLE {
  peer table t_edge;
}
protocol pipe P_EDGE from BASE_PEER {
  import in 192.0.2.0/24 all;
  export none;
  description "Edge";
}
`

func TestInheritedPipeShowsEffectiveTablesAndKeepsImportPrefilter(t *testing.T) {
	env, path, file := pipeBuilderEnv(t, inheritedPipeFixture)

	list := env.do(t, http.MethodGet, "/policies/pipes", nil).Body.String()
	for _, want := range []string{"master4 &lt;=&gt; t_edge", "Inherited: table from BASE_TABLE, peer table from BASE_PEER"} {
		if !strings.Contains(list, want) {
			t.Errorf("pipe list lacks %q", want)
		}
	}
	page := env.do(t, http.MethodGet, path, nil).Body.String()
	for _, want := range []string{
		"Inherited: master4 (from BASE_TABLE)", "Inherited: t_edge (from BASE_PEER)",
		"Export: master4 → t_edge. Import: t_edge → master4.", `value="keep" selected`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("edit page lacks %q", want)
		}
	}
	form := url.Values{
		"mode": {"fields"}, "action": {"save"}, "importMode": {"keep"}, "exportMode": {"none"},
		"pipe_description": {"Edge routes"},
	}
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "stage description edit")
	want := strings.Replace(inheritedPipeFixture, `"Edge"`, `"Edge routes"`, 1)
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, filepath.Base(file), want)
}

const includedPipeFixture = `ipv4 table t_spare;
template pipe BASE_TABLE {
  include "base_tables.inc";
}
template pipe BASE_PEER from BASE_TABLE {
  peer table t_spare;
}
protocol pipe P_EDGE from BASE_PEER {
  peer table t_spare;
  include "edge_peer.inc";
  include "absent*.inc";
  export none;
  description "Edge";
}
`

func TestIncludedPipeTablesFollowReadOrder(t *testing.T) {
	env, path, file := pipeBuilderEnv(t, "ipv4 table t_spare;\nprotocol pipe P_EDGE {\n  table master4;\n  peer table t_spare;\n}\n")
	dir := filepath.Dir(file)
	writeAdaptiveFile(t, filepath.Join(dir, "base_tables.inc"), "table master4;\npeer table t_spare;\n")
	writeAdaptiveFile(t, filepath.Join(dir, "edge_peer.inc"), "peer table t_edge;\n")
	writeAdaptiveFile(t, file, includedPipeFixture)
	assertBirdParses(t, env.confPath)

	list := env.do(t, http.MethodGet, "/policies/pipes", nil).Body.String()
	path = regexp.MustCompile(`/policies/pipes/config/[a-f0-9]+`).FindString(tableRowNaming(t, list, "P_EDGE"))
	for _, want := range []string{"master4 &lt;=&gt; t_edge", "table from BASE_TABLE via base_tables.inc, peer table from edge_peer.inc"} {
		if !strings.Contains(list, want) {
			t.Errorf("pipe list lacks %q", want)
		}
	}
	page := env.do(t, http.MethodGet, path, nil).Body.String()
	for _, want := range []string{
		"Inherited: master4 (from BASE_TABLE via base_tables.inc)", "Inherited: t_edge (from edge_peer.inc)",
		"Export: master4 → t_edge. Import: t_edge → master4. edge_peer.inc overrides the local statement with t_edge.",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("edit page lacks %q", want)
		}
	}
	changed := url.Values{"mode": {"fields"}, "action": {"save"}, "peerTable": {"master4"}, "exportMode": {"none"}}
	refused := postAdaptiveForm(t, env, path, changed).Body.String()
	if want := "The include edge_peer.inc sets this table"; !strings.Contains(refused, want) {
		t.Errorf("changing a shadowed table: page lacks %q", want)
	}
	form := url.Values{
		"mode": {"fields"}, "action": {"save"}, "peerTable": {"t_spare"}, "exportMode": {"none"},
		"pipe_description": {"Edge routes"},
	}
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "stage description edit")
	want := strings.Replace(includedPipeFixture, `"Edge"`, `"Edge routes"`, 1)
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, filepath.Base(file), want)
}

func TestNewPipeIgnoresTheBlockAtOffsetZero(t *testing.T) {
	env, _, _ := pipeBuilderEnv(t, inheritedPipeFixture)
	page := pipePage{Adaptive: true}
	env.srv.loadPipeConfig(&page)
	file, diagnostics := birdcfg.ParseFile(env.confPath, "protocol pipe P_FIRST {\n  table master4;\n  peer table t_edge;\n}\n")
	if len(diagnostics) != 0 {
		t.Fatalf("parse fixture: %v", diagnostics)
	}
	page.New, page.Config = true, &pipeConfigRow{}
	page.loadPipeBuilder(&birdcfg.ParsedConfig{Files: []*birdcfg.File{file}, Root: file}, 0)
	if page.Edit.tables != (pipeTableResolution{}) {
		t.Errorf("new pipe tables = %+v, want none", page.Edit.tables)
	}
}
