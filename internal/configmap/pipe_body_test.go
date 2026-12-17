package configmap_test

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

// The comment behind the anonymous block's brace and the second pipe must stay where
// they are when the first one is edited.
const pipeConfig = `protocol pipe {
  table master4;
  peer table t_edge;
  import all;
} # anonymous on purpose

protocol pipe P_EDGE from pipe_base {
  table master6;
  export none;
}
`

func TestPipesProjectAnonymousAndNamedBlocks(t *testing.T) {
	parsed, _ := parseConfigFiles(t, birdConf(pipeConfig))

	pipes := configmap.Pipes(parsed)

	if len(pipes) != 2 {
		t.Fatalf("Pipes = %+v, want 2 blocks", pipes)
	}
	anonymous, named := pipes[0], pipes[1]
	if anonymous.Name != "" || anonymous.Offset != 0 ||
		anonymous.Table != "master4" || anonymous.PeerTable != "t_edge" ||
		anonymous.Body != "  table master4;\n  peer table t_edge;\n  import all;" {
		t.Errorf("anonymous pipe = %+v", anonymous)
	}
	if named.Name != "P_EDGE" || named.Template != "pipe_base" || named.Table != "master6" || named.PeerTable != "" {
		t.Errorf("named pipe = %+v", named)
	}
}

func TestParsePipeBlock(t *testing.T) {
	parsed, _ := parseConfigFiles(t, birdConf(pipeConfig))
	for _, pipe := range configmap.Pipes(parsed) {
		block := pipe.BlockText()
		got, ok := configmap.ParsePipeBlock(block)
		if !ok || got.Name != pipe.Name || got.Template != pipe.Template || got.Body != pipe.Body {
			t.Errorf("round trip of %q returned %+v, %v", block, got, ok)
		}
	}
	for _, text := range []string{
		"protocol pipe { import filter { accept; };",
		"protocol pipe P from T extra {}",
		"protocol pipe P;",
		"template pipe P {}",
		"protocol pipe {}\nprotocol pipe {}",
		"protocol pipe {}\ninclude \"other.conf\";",
	} {
		if _, ok := configmap.ParsePipeBlock(text); ok {
			t.Errorf("accepted %q", text)
		}
	}
}

func pipeDraftAt(pipe configmap.Pipe, body string) configmap.PipeDraft {
	return configmap.PipeDraft{File: pipe.File, FileHash: pipe.FileHash, Offset: pipe.Offset, Body: body}
}

func TestApplyDraftReplacesAPipeBody(t *testing.T) {
	parsed, root := parseConfigFiles(t, birdConf(pipeConfig))
	anonymous := configmap.Pipes(parsed)[0]

	candidate := applyDraft(t, parsed, root, configmap.Draft{Pipes: []configmap.PipeDraft{
		pipeDraftAt(anonymous, "  table master4;\n  peer table t_edge;\n  import none;\n  export all;"),
	}})

	want := with(pipeConfig, "  import all;\n", "  import none;\n  export all;\n")
	if got := candidate["bird.conf"]; got != want {
		t.Errorf("bird.conf after the draft:\n%s\nwant:\n%s", got, want)
	}
}

func TestApplyDraftKeepsAnUnchangedPipeBody(t *testing.T) {
	parsed, root := parseConfigFiles(t, birdConf(pipeConfig))
	named := configmap.Pipes(parsed)[1]

	candidate := applyDraft(t, parsed, root, configmap.Draft{Pipes: []configmap.PipeDraft{pipeDraftAt(named, named.Body)}})

	if got := candidate["bird.conf"]; got != pipeConfig {
		t.Errorf("bird.conf after the draft:\n%s\nwant the file unchanged", got)
	}
}

func TestApplyDraftRefusesPipeBodyChanges(t *testing.T) {
	parsed, _ := parseConfigFiles(t, birdConf(pipeConfig))
	anonymous := configmap.Pipes(parsed)[0]
	cases := []struct {
		name   string
		drafts []configmap.PipeDraft
		reason string
	}{
		{
			name:   "body that closes the block and opens another",
			drafts: []configmap.PipeDraft{pipeDraftAt(anonymous, "  import all;\n}\nprotocol device {\n  scan time 10;")},
			reason: "the body closes the block and writes outside it",
		},
		{
			name:   "body that leaves a block open",
			drafts: []configmap.PipeDraft{pipeDraftAt(anonymous, "  import filter {\n    accept;")},
			reason: "the body does not parse as statements inside the block",
		},
		{
			name:   "offset inside no block",
			drafts: []configmap.PipeDraft{{File: anonymous.File, FileHash: anonymous.FileHash, Offset: anonymous.Offset + 1, Body: "  import all;"}},
			reason: "the config no longer matches the pipe block at this file and offset",
		},
		{
			name:   "source changed",
			drafts: []configmap.PipeDraft{{File: anonymous.File, FileHash: "old", Offset: anonymous.Offset, Body: "  import all;"}},
			reason: "the config no longer matches the pipe block at this file and offset",
		},
		{
			name:   "draft without a file",
			drafts: []configmap.PipeDraft{{Body: "  import all;"}},
			reason: "a pipe draft needs the file, its digest and the byte offset of the block",
		},
		{
			name:   "two drafts for one block",
			drafts: []configmap.PipeDraft{pipeDraftAt(anonymous, "  import all;"), pipeDraftAt(anonymous, "  import none;")},
			reason: "the draft changes the same object twice",
		},
		{
			name:   "name on an update",
			drafts: []configmap.PipeDraft{{File: anonymous.File, FileHash: anonymous.FileHash, Offset: anonymous.Offset, Name: "P_NEW", Body: "  import all;"}},
			reason: "only a create states a name; an update or a delete finds the block by file and offset",
		},
		{
			name:   "body on a delete",
			drafts: []configmap.PipeDraft{{Kind: configmap.ChangeDelete, File: anonymous.File, FileHash: anonymous.FileHash, Offset: anonymous.Offset, Body: "  import all;"}},
			reason: "a delete carries no body",
		},
		{
			name:   "delete at an offset inside no block",
			drafts: []configmap.PipeDraft{{Kind: configmap.ChangeDelete, File: anonymous.File, FileHash: anonymous.FileHash, Offset: anonymous.Offset + 1}},
			reason: "the config no longer matches the pipe block at this file and offset",
		},
		{
			name:   "create without a name",
			drafts: []configmap.PipeDraft{{Kind: configmap.ChangeCreate, File: anonymous.File, Body: "  table master4;"}},
			reason: "the value is not a single word",
		},
		{
			name:   "create with a name the config uses",
			drafts: []configmap.PipeDraft{{Kind: configmap.ChangeCreate, File: anonymous.File, Name: "P_EDGE", Body: "  table master4;"}},
			reason: "the config already declares this name",
		},
		{
			name:   "create with a file the config did not parse",
			drafts: []configmap.PipeDraft{{Kind: configmap.ChangeCreate, File: "/elsewhere.conf", Name: "P_NEW", Body: "  table master4;"}},
			reason: "a create needs the path of a file the config parsed",
		},
		{
			name:   "create whose body closes the block",
			drafts: []configmap.PipeDraft{{Kind: configmap.ChangeCreate, File: anonymous.File, Name: "P_NEW", Body: "  import all;\n}\nprotocol device {\n  scan time 10;"}},
			reason: "the body closes the block and writes outside it",
		},
		{
			name:   "masked secret without a literal to restore",
			drafts: []configmap.PipeDraft{pipeDraftAt(anonymous, "  password \"********\";")},
			reason: "enter a new value for any masked secret",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			assertRefused(t, parsed, configmap.Draft{Pipes: test.drafts}, test.reason)
		})
	}
}

func TestApplyDraftCreatesAPipe(t *testing.T) {
	parsed, root := parseConfigFiles(t, birdConf(pipeConfig))
	file := configmap.Pipes(parsed)[0].File

	candidate := applyDraft(t, parsed, root, configmap.Draft{Pipes: []configmap.PipeDraft{
		{Kind: configmap.ChangeCreate, File: file, Name: "P_NEW", Body: "  table master4;\n  peer table t_new;"},
	}})

	want := pipeConfig + "\nprotocol pipe P_NEW {\n  table master4;\n  peer table t_new;\n}\n"
	if got := candidate["bird.conf"]; got != want {
		t.Errorf("bird.conf after the draft:\n%s\nwant:\n%s", got, want)
	}
}

func TestApplyDraftDeletesOnlyThePipeBlock(t *testing.T) {
	parsed, root := parseConfigFiles(t, birdConf(pipeConfig))
	named := configmap.Pipes(parsed)[1]

	candidate := applyDraft(t, parsed, root, configmap.Draft{Pipes: []configmap.PipeDraft{
		{Kind: configmap.ChangeDelete, File: named.File, FileHash: named.FileHash, Offset: named.Offset},
	}})

	want := with(pipeConfig, "protocol pipe P_EDGE from pipe_base {\n  table master6;\n  export none;\n}\n", "")
	if got := candidate["bird.conf"]; got != want {
		t.Errorf("bird.conf after the draft:\n%s\nwant:\n%s", got, want)
	}
}
