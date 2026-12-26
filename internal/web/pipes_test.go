package web

import (
	"html"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

const testPipeBlock = `protocol pipe {
  table master4;
  peer table t_edge;
  import filter { accept; };
  export none;
}`

const testNamedPipeBlock = `protocol pipe P_EDGE {
  table master4;
  peer table t_edge;
  export none;
}
`

func adaptivePipeListEnv(t *testing.T) (*testEnv, string) {
	t.Helper()
	env, _ := newAdaptiveEnv(t)
	const pipeFile = "edge-pipe.conf"
	writeAdaptiveFile(t, env.confPath, adaptiveBirdConf+"ipv4 table t_edge;\ninclude \""+pipeFile+"\";\n")
	path := filepath.Join(filepath.Dir(env.confPath), pipeFile)
	writeAdaptiveFile(t, path, testNamedPipeBlock)
	return env, path
}

func TestPipeRowsMatchOnlyUnambiguousAnonymousPipes(t *testing.T) {
	anonymous := pipeConfigRow{Pipe: configmap.Pipe{Table: "master4", PeerTable: "t_edge"}}
	named := pipeConfigRow{Pipe: configmap.Pipe{Name: "pipe2", Table: "master4", PeerTable: "t_edge"}}
	pipe1 := protoRow{Name: "pipe1", Info: "master4 <=> t_edge"}
	pipe2 := protoRow{Name: "pipe2", Info: pipe1.Info}
	for _, tc := range []struct {
		name   string
		live   []protoRow
		config []pipeConfigRow
		merged int
	}{
		{"unique", []protoRow{pipe1}, []pipeConfigRow{anonymous}, 1},
		{"named first", []protoRow{pipe1, pipe2}, []pipeConfigRow{anonymous, named}, 2},
		{"multiple live candidates", []protoRow{pipe1, pipe2}, []pipeConfigRow{anonymous}, 0},
		{"multiple declarations", []protoRow{pipe1}, []pipeConfigRow{anonymous, anonymous}, 0},
		{"reversed tables", []protoRow{{Name: "pipe1", Info: "t_edge <=> master4"}}, []pipeConfigRow{anonymous}, 0},
		{"not an auto name", []protoRow{{Name: "edge", Info: pipe1.Info}}, []pipeConfigRow{anonymous}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := pipeRows(tc.live, tc.config)
			merged := 0
			for _, row := range rows {
				if row.Live != nil && row.Config != nil {
					merged++
					if row.Config.Name != "" && row.Config.Name != row.Live.Name {
						t.Errorf("matched named config %s to %s", row.Config.Name, row.Live.Name)
					}
				}
			}
			if want := len(tc.live) + len(tc.config) - tc.merged; len(rows) != want || merged != tc.merged {
				t.Errorf("got %d rows with %d merged, want %d with %d merged", len(rows), merged, want, tc.merged)
			}
		})
	}
}

func TestAnonymousPipeLinksLiveStateAndFullBlockEditor(t *testing.T) {
	env, _ := newAdaptiveEnv(t)
	const pipeFile = "edge-pipe.conf"
	writeAdaptiveFile(t, env.confPath, adaptiveBirdConf+"ipv4 table t_edge;\ninclude \""+pipeFile+"\";\n")
	original := testPipeBlock + " # keep this comment\n"
	path := filepath.Join(filepath.Dir(env.confPath), pipeFile)
	writeAdaptiveFile(t, path, original)
	summary := birdc.ProtocolSummary{Name: "pipe1", Proto: "Pipe", State: "up", Since: "15:29:44", Info: "master4 <=> t_edge"}
	env.fc.protocols = append(env.fc.protocols, summary)
	env.fc.details[summary.Name] = birdc.ProtocolDetail{Summary: summary}
	env.srv.poller.Run(cancelledCtx())

	list := env.do(t, http.MethodGet, pipesPath, nil)
	if body := list.Body.String(); list.Code != http.StatusOK || strings.Count(body, "<table>") != 1 ||
		!strings.Contains(body, `href="/policies/pipes/live/pipe1">pipe1</a>`) ||
		!strings.Contains(body, `class="badge badge-success"><span class="dot"></span>up`) || strings.Contains(body, "Anonymous pipe") || strings.Contains(body, pipeFile) {
		t.Fatalf("pipe list did not show a single live row: %s", body)
	}
	detail := env.do(t, http.MethodGet, pipesPath+"/live/pipe1", nil)
	link := regexp.MustCompile(`href="(/policies/pipes/config/[a-f0-9]+)"`).FindStringSubmatch(detail.Body.String())
	if detail.Code != http.StatusOK || link == nil || strings.Contains(detail.Body.String(), pipeFile) {
		t.Fatalf("pipe detail did not link to the matching config: %s", detail.Body.String())
	}
	editPath := link[1]
	edit := env.do(t, http.MethodGet, editPath, nil)
	field := regexp.MustCompile(`(?s)<textarea[^>]*name="block"[^>]*>(.*?)</textarea>`).FindStringSubmatch(edit.Body.String())
	if edit.Code != http.StatusOK || field == nil || html.UnescapeString(field[1]) != testPipeBlock ||
		!strings.Contains(edit.Body.String(), "<h1>Edit pipe1</h1>") || !strings.Contains(edit.Body.String(), `class="file-path mono">`+pipeFile+`</span>`) ||
		strings.Contains(edit.Body.String(), path) {
		t.Fatalf("editor did not show the full block and relative source file: %s", edit.Body.String())
	}

	for _, tc := range []struct{ block, message string }{
		{testPipeBlock, "The pipe did not change."},
		{testPipeBlock + "\nprotocol device {}", "Enter exactly one complete protocol pipe block."},
	} {
		rec := postAdaptiveForm(t, env, editPath, url.Values{"action": {"save"}, "block": {tc.block}})
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.message) {
			t.Errorf("submitted %q: status %d, want refusal %q", tc.block, rec.Code, tc.message)
		}
	}
	block := strings.Replace(testPipeBlock, "protocol pipe {", "protocol pipe renamed {", 1)
	rec := postAdaptiveForm(t, env, editPath, url.Values{"action": {"save"}, "block": {strings.ReplaceAll(block, "\n", "\r\n")}})
	assertSeeOther(t, rec, "stage pipe edit")
	draft := storedDraft(t, env).Changes
	if len(draft.Pipes) != 1 || draft.Pipes[0].Kind != configmap.ChangeUpdate || draft.Pipes[0].File != path || draft.Pipes[0].SetName == nil || *draft.Pipes[0].SetName != "renamed" {
		t.Fatalf("unexpected pipe draft: %+v", draft.Pipes)
	}
	assertAdaptiveCandidateExact(t, env, draft, pipeFile, block+" # keep this comment\n")
	if got := readAdaptiveFile(t, path); got != original {
		t.Errorf("staging changed the config file to %q", got)
	}
}

func TestNewPipeStagesFromFullBlock(t *testing.T) {
	env, _ := newAdaptiveEnv(t)
	main := adaptiveBirdConf + "ipv4 table t_edge;\n"
	writeAdaptiveFile(t, env.confPath, main)
	block := strings.Replace(testPipeBlock, "protocol pipe {", "protocol pipe P_EDGE {", 1)
	rec := postAdaptiveForm(t, env, pipesPath+"/new", url.Values{"action": {"save"}, "block": {block}})
	assertSeeOther(t, rec, "stage new pipe")
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bird.conf", main+"\n"+block+"\n")
}

func TestPipeListOffersEditAndStagesRemovalOfConfiguredPipes(t *testing.T) {
	env, _ := newAdaptiveEnv(t)
	const pipeFile = "edge-pipes.conf"
	writeAdaptiveFile(t, env.confPath,
		adaptiveBirdConf+"ipv4 table t_edge;\ninclude \""+pipeFile+"\";\n")
	original := testPipeBlock + "\n\n" + testNamedPipeBlock
	path := filepath.Join(filepath.Dir(env.confPath), pipeFile)
	writeAdaptiveFile(t, path, original)
	pipe1 := birdc.ProtocolSummary{Name: "pipe1", Proto: "Pipe", State: "up", Since: "15:29:44", Info: "master4 <=> t_edge"}
	liveOnly := birdc.ProtocolSummary{Name: "pipe9", Proto: "Pipe", State: "up", Since: "15:29:45", Info: "master6 <=> t_other"}
	env.fc.protocols = append(env.fc.protocols, pipe1, liveOnly)
	env.fc.details[pipe1.Name] = birdc.ProtocolDetail{Summary: pipe1}
	env.fc.details[liveOnly.Name] = birdc.ProtocolDetail{Summary: liveOnly}
	env.srv.poller.Run(cancelledCtx())

	list := env.do(t, http.MethodGet, pipesPath, nil)
	page := list.Body.String()
	if list.Code != http.StatusOK {
		t.Fatalf("pipe list: code=%d body=%s", list.Code, page)
	}
	row := tableRowNaming(t, page, "pipe1")
	edit := regexp.MustCompile(`href="(/policies/pipes/config/[a-f0-9]+)"`).FindStringSubmatch(row)
	deleteAction := regexp.MustCompile(`action="(/policies/pipes/config/[a-f0-9]+/delete)"`).FindStringSubmatch(row)
	if edit == nil || deleteAction == nil ||
		edit[1]+"/delete" != deleteAction[1] ||
		!strings.Contains(row, `aria-label="Edit pipe1"`) ||
		!strings.Contains(row, `title="Stage the removal of pipe1"`) ||
		!strings.Contains(row, `name="draftView"`) || strings.Contains(row, pipeFile) {
		t.Fatalf("live configured pipe row lacks edit/delete actions: %s", row)
	}
	if liveRow := tableRowNaming(t, page, "pipe9"); strings.Contains(liveRow, "/policies/pipes/config/") ||
		strings.Contains(liveRow, "/delete") {
		t.Fatalf("live-only pipe row offers config actions: %s", liveRow)
	}
	if namedRow := tableRowNaming(t, page, "P_EDGE"); !regexp.MustCompile(`action="/policies/pipes/config/[a-f0-9]+/delete"`).MatchString(namedRow) {
		t.Fatalf("configured named pipe row lacks its own removal action: %s", namedRow)
	}
	if editPage := env.do(t, http.MethodGet, edit[1], nil); editPage.Code != http.StatusOK ||
		!strings.Contains(editPage.Body.String(), "<h1>Edit pipe1</h1>") {
		t.Fatalf("edit action does not open the pipe editor: code=%d body=%s", editPage.Code, editPage.Body.String())
	}

	view := draftViewField.FindStringSubmatch(page)
	if view == nil {
		t.Fatal("pipe list renders no draft view field")
	}
	rec := env.do(t, http.MethodPost, deleteAction[1], url.Values{"draftView": {view[1]}})
	assertSeeOther(t, rec, "stage pipe removal from the list")
	if flash := flashOf(rec); flash != "Pipe removal staged." {
		t.Errorf("flash = %q, want the staged removal", flash)
	}
	draft := storedDraft(t, env)
	if len(draft.Changes.Pipes) != 1 {
		t.Fatalf("staged pipe changes = %+v, want one removal", draft.Changes.Pipes)
	}
	change := draft.Changes.Pipes[0]
	if change.Kind != configmap.ChangeDelete || change.File != path || change.Offset != 0 ||
		change.Name != "" || change.Body != "" {
		t.Fatalf("staged change = %+v, want the anonymous pipe removal", change)
	}
	if got := readAdaptiveFile(t, path); got != original {
		t.Errorf("staging a removal changed the config file to %q", got)
	}
	assertAdaptiveCandidateExact(t, env, draft.Changes, pipeFile, testNamedPipeBlock)

	after := env.do(t, http.MethodGet, pipesPath, nil).Body.String()
	removedRow := tableRowNaming(t, after, "pipe1")
	if !strings.Contains(removedRow, "pending removal") || strings.Contains(removedRow, "/delete") ||
		strings.Contains(removedRow, `aria-label="Edit pipe1"`) {
		t.Fatalf("pending removal row still offers edit/delete actions: %s", removedRow)
	}
	if keptRow := tableRowNaming(t, after, "P_EDGE"); !strings.Contains(keptRow, "/delete") {
		t.Fatalf("untouched configured pipe lost its removal action: %s", keptRow)
	}
}

func TestPipeListActionsRespectReadOnlyMode(t *testing.T) {
	env, path := adaptivePipeListEnv(t)
	env.srv.readOnly = true
	list := env.do(t, http.MethodGet, pipesPath, nil)
	page := list.Body.String()
	row := tableRowNaming(t, page, "P_EDGE")
	link := regexp.MustCompile(`href="(/policies/pipes/config/[a-f0-9]+)"`).FindStringSubmatch(row)
	if list.Code != http.StatusOK || link == nil || !strings.Contains(row, ">read-only</a>") ||
		strings.Contains(row, "/delete") || strings.Contains(row, `aria-label="Edit P_EDGE"`) {
		t.Fatalf("read-only pipe row offers edit/delete actions: %s", row)
	}
	view := shownDraftView(t, env, link[1])
	rec := env.do(t, http.MethodPost, link[1]+"/delete", url.Values{"draftView": {view}})
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "read-only") {
		t.Fatalf("read-only removal: code=%d body=%s, want 403", rec.Code, rec.Body.String())
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("read-only removal left a draft: ok=%v err=%v", ok, err)
	}
	if got := readAdaptiveFile(t, path); got != testNamedPipeBlock {
		t.Errorf("read-only removal changed the config file to %q", got)
	}
}

func TestPipeRemovalRefusesAFormPinnedToARemoteTarget(t *testing.T) {
	env, path := adaptivePipeListEnv(t)
	page := env.do(t, http.MethodGet, pipesPath, nil).Body.String()
	row := tableRowNaming(t, page, "P_EDGE")
	deleteAction := regexp.MustCompile(`action="(/policies/pipes/config/[a-f0-9]+/delete)"`).FindStringSubmatch(row)
	view := draftViewField.FindStringSubmatch(page)
	if deleteAction == nil || view == nil {
		t.Fatalf("pipe list lacks its removal form: %s", row)
	}
	rec := env.do(t, http.MethodPost, deleteAction[1], url.Values{"draftView": {view[1]}, "instance": {"3"}})
	assertSeeOther(t, rec, "remote-pinned pipe removal")
	if flash := flashOf(rec); !strings.Contains(flash, "selected router changed") {
		t.Errorf("flash = %q, want the remote-pin refusal", flash)
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("remote-pinned removal left a local draft: ok=%v err=%v", ok, err)
	}
	if got := readAdaptiveFile(t, path); got != testNamedPipeBlock {
		t.Errorf("remote-pinned removal changed the config file to %q", got)
	}
}

func TestPipeBlockEditWritesTheHeadAsTyped(t *testing.T) {
	env, path := adaptivePipeListEnv(t)
	original := "template pipe BASE {\n  table master4;\n  peer table t_edge;\n  export none;\n}\n" + testNamedPipeBlock
	writeAdaptiveFile(t, path, original)
	editPath := regexp.MustCompile(`/policies/pipes/config/[a-f0-9]+`).FindString(env.do(t, http.MethodGet, pipesPath, nil).Body.String())
	block := "# edge\n" + strings.Replace(strings.TrimSpace(testNamedPipeBlock), "protocol pipe P_EDGE {", "protocol pipe P_CORE from BASE {", 1)
	for _, posted := range []string{block, strings.Replace(block, "export none", "export all", 1)} {
		assertSeeOther(t, postAdaptiveForm(t, env, editPath, url.Values{"action": {"save"}, "mode": {"source"}, "block": {posted}}), "stage a pipe head")
		assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, filepath.Base(path),
			strings.Replace(original, strings.TrimSpace(testNamedPipeBlock), posted, 1))
		if page := env.do(t, http.MethodGet, editPath, nil).Body.String(); !strings.Contains(html.UnescapeString(page), ">"+posted+"</textarea>") {
			t.Fatal("reopening lost the pipe as typed")
		}
	}
}
