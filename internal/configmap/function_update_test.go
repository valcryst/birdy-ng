package configmap_test

import (
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const functionWriteConfig = `router id 10.0.0.1;

# keep this note
function pick(int a; prefix p) -> bool
int seen;
{
  seen = a;
  return true;
}

function unused() { }

filter lab_in {
  if pick(1, net) then accept;
  reject;
}

protocol bgp peer1 {
  neighbor 192.0.2.1 as 65001;
}
`

func TestProjectConfigReportsFunctionsWithTheirSignatureAndBody(t *testing.T) {
	parsed, _ := parseConfigFiles(t, birdConf(functionWriteConfig))

	projection := configmap.ProjectConfig(parsed)

	if len(projection.Functions) != 2 {
		t.Fatalf("functions = %+v, want two", projection.Functions)
	}
	pick := projection.Functions[0]
	if pick.Name != "pick" || pick.Signature != "(int a; prefix p) -> bool\nint seen;" ||
		pick.Text != "  seen = a;\n  return true;" {
		t.Errorf("pick = %+v, want the parameters, the local variable and the body as written", pick)
	}
	for _, entry := range projection.Unsupported {
		if entry.Keyword == "function" {
			t.Errorf("a function is reported unsupported: %+v", entry)
		}
	}
}

func TestApplyDraftWritesFunctionCreateUpdateAndDelete(t *testing.T) {
	runWriteCases(t, []writeCase{
		{
			name:  "create writes the signature as given in front of the first session",
			files: birdConf(functionWriteConfig),
			draft: configmap.Draft{Functions: []configmap.FunctionDraft{{
				Name: "fresh", Kind: configmap.ChangeCreate,
				Signature: pointer("(int a; bool b) -> int"), Body: pointer("  return a;"),
			}}},
			want: birdConf(with(functionWriteConfig, "protocol bgp peer1 {",
				"function fresh(int a; bool b) -> int {\n  return a;\n}\n\nprotocol bgp peer1 {")),
		},
		{
			name:  "update replaces the body and keeps parameters, local variables and bytes around",
			files: birdConf(functionWriteConfig),
			draft: configmap.Draft{Functions: []configmap.FunctionDraft{{
				Name: "pick", Kind: configmap.ChangeUpdate, Body: pointer("  seen = 2;\n  return false;"),
			}}},
			want: birdConf(with(functionWriteConfig, "  seen = a;\n  return true;", "  seen = 2;\n  return false;")),
		},
		{
			name:  "create accepts comments in the signature, braces included",
			files: birdConf(functionWriteConfig),
			draft: configmap.Draft{Functions: []configmap.FunctionDraft{{
				Name: "fresh", Kind: configmap.ChangeCreate, Signature: pointer("(int a) /* { } */ -> int"), Body: pointer("  return a;"),
			}}},
			want: birdConf(with(functionWriteConfig, "protocol bgp peer1 {",
				"function fresh(int a) /* { } */ -> int {\n  return a;\n}\n\nprotocol bgp peer1 {")),
		},
		{
			name:  "delete goes through when the same draft rewrites the only caller",
			files: birdConf(functionWriteConfig),
			draft: configmap.Draft{
				Functions: []configmap.FunctionDraft{{Name: "pick", Kind: configmap.ChangeDelete}},
				Policies:  []configmap.PolicyDraft{{Name: "lab_in", Kind: configmap.ChangeUpdate, Body: pointer("  reject;")}},
			},
			want: birdConf(with(with(functionWriteConfig, "  if pick(1, net) then accept;\n  reject;", "  reject;"),
				"function pick(int a; prefix p) -> bool\nint seen;\n{\n  seen = a;\n  return true;\n}\n", "")),
		},
		{
			name:  "delete removes an uncalled function",
			files: birdConf(functionWriteConfig),
			draft: configmap.Draft{Functions: []configmap.FunctionDraft{{Name: "unused", Kind: configmap.ChangeDelete}}},
			want:  birdConf(with(functionWriteConfig, "function unused() { }\n\n", "")),
		},
	})
}

func TestApplyDraftRefusesUnsafeFunctionChanges(t *testing.T) {
	runRefusalCases(t, []refusalCase{
		{
			name:   "delete of a function a filter calls",
			files:  birdConf(functionWriteConfig),
			draft:  configmap.Draft{Functions: []configmap.FunctionDraft{{Name: "pick", Kind: configmap.ChangeDelete}}},
			reason: "another statement of the config still names this function",
		},
		{
			name:  "delete of a function the same draft makes a new filter call",
			files: birdConf(functionWriteConfig),
			draft: configmap.Draft{
				Functions: []configmap.FunctionDraft{{Name: "unused", Kind: configmap.ChangeDelete}},
				Policies:  []configmap.PolicyDraft{{Name: "lab_in", Kind: configmap.ChangeUpdate, Body: pointer("  if unused() then accept;")}},
			},
			reason: "another statement of the config still names this function",
		},
		{
			name:  "create whose signature ends in a line comment",
			files: birdConf(functionWriteConfig),
			draft: configmap.Draft{Functions: []configmap.FunctionDraft{{
				Name: "fresh", Kind: configmap.ChangeCreate, Signature: pointer("() # note"), Body: pointer("return;"),
			}}},
			reason: "the signature ends the function head early: a brace outside a comment, or a line comment that runs into the opening brace",
		},
		{
			name:  "update body that closes the block",
			files: birdConf(functionWriteConfig),
			draft: configmap.Draft{Functions: []configmap.FunctionDraft{{
				Name: "unused", Kind: configmap.ChangeUpdate, Body: pointer("}\nfilter evil { accept; }\nfunction tail() {"),
			}}},
			reason: "the body closes the function block and writes outside it",
		},
		{
			name:  "update that tries to change the signature",
			files: birdConf(functionWriteConfig),
			draft: configmap.Draft{Functions: []configmap.FunctionDraft{{
				Name: "unused", Kind: configmap.ChangeUpdate, Signature: pointer("(int a)"), Body: pointer("return;"),
			}}},
			reason: "an update cannot carry a field only a create writes",
		},
		{
			name:  "create whose signature opens the body early",
			files: birdConf(functionWriteConfig),
			draft: configmap.Draft{Functions: []configmap.FunctionDraft{{
				Name: "fresh", Kind: configmap.ChangeCreate, Signature: pointer("() { accept; } filter evil"), Body: pointer("accept;"),
			}}},
			reason: "the signature ends the function head early: a brace outside a comment, or a line comment that runs into the opening brace",
		},
		{
			name:  "create with a name the config already uses",
			files: birdConf(functionWriteConfig),
			draft: configmap.Draft{Functions: []configmap.FunctionDraft{{
				Name: "lab_in", Kind: configmap.ChangeCreate, Signature: pointer("()"), Body: pointer("return;"),
			}}},
			reason: "the config already declares this name",
		},
	})
}

// functionOrderConfig is functionWriteConfig with the session BIRD needs to accept it.
var functionOrderConfig = with(functionWriteConfig,
	"  neighbor 192.0.2.1 as 65001;", "  local as 65000;\n  neighbor 192.0.2.1 as 65001;\n  ipv4 { import all; export none; };")

func TestApplyDraftPlacesANewFunctionBeforeTheFiltersThatCallIt(t *testing.T) {
	fresh := configmap.FunctionDraft{
		Name: "fresh", Kind: configmap.ChangeCreate, Signature: pointer("() -> bool"), Body: pointer("  return true;"),
	}
	freshBlock := "function fresh() -> bool {\n  return true;\n}\n"
	cases := []struct {
		name  string
		draft configmap.Draft
		want  string
	}{
		{
			name: "a new filter at the start of the file",
			draft: configmap.Draft{
				Functions: []configmap.FunctionDraft{fresh},
				Policies: []configmap.PolicyDraft{{
					Name: "caller", Kind: configmap.ChangeCreate, Body: pointer("  if fresh() then accept;\n  reject;"),
				}},
			},
			want: freshBlock + "\nfilter caller {\n  if fresh() then accept;\n  reject;\n}\n\nrouter id 10.0.0.1;\n",
		},
		{
			name: "an existing filter that stands ahead of the first session",
			draft: configmap.Draft{
				Functions: []configmap.FunctionDraft{fresh},
				Policies: []configmap.PolicyDraft{{
					Name: "lab_in", Kind: configmap.ChangeUpdate, Body: pointer("  if fresh() then accept;\n  reject;"),
				}},
			},
			want: freshBlock + "\nfilter lab_in {\n  if fresh() then accept;\n  reject;\n}",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			parsed, root := parseConfigFiles(t, birdConf(functionOrderConfig))

			got := applyDraft(t, parsed, root, test.draft)["bird.conf"]

			if !strings.Contains(got, test.want) {
				t.Errorf("candidate lacks the expected order:\n%s\nwant to contain:\n%s", got, test.want)
			}
			assertCandidateParsesInBird(t, got)
		})
	}
}

func TestApplyDraftKeepsFunctionsBeforeFiltersBeforeTemplatesAtOneAnchor(t *testing.T) {
	parsed, root := parseConfigFiles(t, birdConf(functionOrderConfig))

	got := applyDraft(t, parsed, root, configmap.Draft{
		BGPTemplates: []configmap.BGPTemplateDraft{{Name: "tpl", Kind: configmap.ChangeCreate, Body: "  local as 65000;"}},
		Policies: []configmap.PolicyDraft{{
			Name: "shaped", Kind: configmap.ChangeCreate, Structured: true, Body: pointer("  if fresh() then accept;\n  reject;"),
		}},
		Functions: []configmap.FunctionDraft{{
			Name: "fresh", Kind: configmap.ChangeCreate, Signature: pointer("() -> bool"), Body: pointer("  return true;"),
		}},
	})["bird.conf"]

	function, filter, template := strings.Index(got, "function fresh"), strings.Index(got, "filter shaped"),
		strings.Index(got, "template bgp tpl")
	if function < 0 || function >= filter || filter >= template || template >= strings.Index(got, "protocol bgp peer1") {
		t.Errorf("order at the first session is function %d, filter %d, template %d:\n%s", function, filter, template, got)
	}
	assertCandidateParsesInBird(t, got)
}
