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
		!strings.Contains(edit.Body.String(), "<h1>pipe1</h1>") || strings.Contains(edit.Body.String(), pipeFile) ||
		strings.Contains(edit.Body.String(), "Export goes from") {
		t.Fatalf("editor did not show the full block without source metadata: %s", edit.Body.String())
	}

	for _, tc := range []struct{ block, message string }{
		{testPipeBlock, "The pipe did not change."},
		{strings.Replace(testPipeBlock, "protocol pipe {", "protocol pipe renamed {", 1), "Keep the pipe name and from clause unchanged."},
		{testPipeBlock + "\nprotocol device {}", "Enter exactly one complete protocol pipe block."},
	} {
		rec := postAdaptiveForm(t, env, editPath, url.Values{"action": {"save"}, "block": {tc.block}})
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.message) {
			t.Errorf("submitted %q: status %d, want refusal %q", tc.block, rec.Code, tc.message)
		}
	}
	block := strings.Replace(testPipeBlock, "export none;", "export all;", 1)
	rec := postAdaptiveForm(t, env, editPath, url.Values{"action": {"save"}, "block": {strings.ReplaceAll(block, "\n", "\r\n")}})
	assertSeeOther(t, rec, "stage pipe edit")
	draft := storedDraft(t, env).Changes
	if len(draft.Pipes) != 1 || draft.Pipes[0].Kind != configmap.ChangeUpdate || draft.Pipes[0].File != path || draft.Pipes[0].Name != "" {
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
