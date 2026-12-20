package configmap

import (
	"reflect"
	"strings"
	"testing"
)

const pipeFieldsBody = `  table master4;
  peer table t_edge; # secondary
  import filter { accept; };
  export none;
  import limit 100 action warn;
  max generation 20;
  # trailing note`

func TestParsePipeFieldsReadsDirectivesAndKeepsInlineFilters(t *testing.T) {
	got, err := ParsePipeFields(pipeFieldsBody)
	if err != nil {
		t.Fatal(err)
	}
	want := PipeFields{
		Table:     "master4",
		PeerTable: "t_edge",
		Import:    PipeFilter{Kind: PipeFilterKeep, Written: "import filter { accept; }"},
		Export:    PipeFilter{Kind: PipeFilterNone},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("fields = %+v, want %+v", got, want)
	}
}

func TestParsePipeFieldsRefusesAmbiguousBodies(t *testing.T) {
	for name, body := range map[string]string{
		"duplicate table":  "  table a;\n  table b;",
		"table with extra": "  table a extra;",
		"unparsable":       "  table a",
		"escapes block":    "  table a;\n}\nprotocol device {",
	} {
		if _, err := ParsePipeFields(body); err == nil {
			t.Errorf("%s: body was accepted", name)
		}
	}
}

func TestApplyPipeFieldsChangesOnlyTheFourDirectives(t *testing.T) {
	fields, err := ParsePipeFields(pipeFieldsBody)
	if err != nil {
		t.Fatal(err)
	}
	fields.PeerTable = "t_core"
	fields.Export = PipeFilter{Kind: PipeFilterNamed, Name: "EXPORT_EDGE"}
	got, err := ApplyPipeFields(pipeFieldsBody, fields)
	if err != nil {
		t.Fatal(err)
	}
	want := `  table master4;
  peer table t_core; # secondary
  import filter { accept; };
  export filter EXPORT_EDGE;
  import limit 100 action warn;
  max generation 20;
  # trailing note`
	if got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
}

func TestApplyPipeFieldsLeavesAnUntouchedBodyByteForByte(t *testing.T) {
	const body = "  table   master4 ;\n  peer table t_edge;\n  export where net ~ [ 10.0.0.0/8+ ];"
	fields, err := ParsePipeFields(body)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ApplyPipeFields(body, fields); err != nil || got != body {
		t.Errorf("body = %q, %v, want it unchanged", got, err)
	}
}

func TestApplyPipeFieldsRemovesAndAppendsStatements(t *testing.T) {
	const body = "  table master4;\n  peer table t_edge;\n  export none;\n  import limit 5;"
	fields := PipeFields{Table: "master4", PeerTable: "t_edge", Import: PipeFilter{Kind: PipeFilterAll}}
	got, err := ApplyPipeFields(body, fields)
	if err != nil {
		t.Fatal(err)
	}
	if want := "  table master4;\n  peer table t_edge;\n  import limit 5;\n  import all;"; got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
}

func TestApplyPipeFieldsBuildsAnEmptyBody(t *testing.T) {
	fields := PipeFields{Table: "master4", PeerTable: "t_edge", Export: PipeFilter{Kind: PipeFilterNone}}
	got, err := ApplyPipeFields("", fields)
	if err != nil {
		t.Fatal(err)
	}
	if want := "  table master4;\n  peer table t_edge;\n  export none;"; got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
}

func TestApplyPipeFieldsRefusesStaleOrUnsafeFields(t *testing.T) {
	for name, fields := range map[string]PipeFields{
		"keep without statement": {Import: PipeFilter{Kind: PipeFilterKeep}},
		"table injection":        {Table: "a; protocol device"},
		"filter injection":       {Export: PipeFilter{Kind: PipeFilterNamed, Name: "x; y"}},
	} {
		if _, err := ApplyPipeFields("  table a;", fields); err == nil {
			t.Errorf("%s: fields were accepted", name)
		}
	}
}

func TestApplyPipeFieldsClearsAdjacentDirectives(t *testing.T) {
	body := "  table master4;\n  peer table t_edge;\n  import all;\n  export none;"
	for _, tc := range []struct {
		table, want string
	}{
		{"", ""},
		{"master4", "  table master4;"},
	} {
		if got, err := ApplyPipeFields(body, PipeFields{Table: tc.table}); err != nil || got != tc.want {
			t.Errorf("keeping table %q: body = %q, error = %v, want %q", tc.table, got, err, tc.want)
		}
	}
}

func TestApplyPipeFieldsKeepsTheWrapperNewlineWhenRemovingTheLastStatement(t *testing.T) {
	for name, tc := range map[string]struct{ body, want string }{
		"only directive": {"  export none;", ""},
		"last directive": {"  table master4;\n  export none;", "  table master4;"},
		"last of two":    {"  table master4;\n  peer table t_edge;", "  table master4;"},
	} {
		fields, err := ParsePipeFields(tc.body)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(tc.body, "export") {
			fields.Export = PipeFilter{}
		} else {
			fields.PeerTable = ""
		}
		got, err := ApplyPipeFields(tc.body, fields)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got != tc.want {
			t.Errorf("%s: body = %q, want %q", name, got, tc.want)
		}
	}
}
