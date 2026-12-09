package web

import (
	"net/url"
	"strings"
	"testing"
)

// The rows a channel direction offers and the statements they write are one reading:
// what the renderer writes is what the parser reads back.
func TestPeerChainRowsRenderAndReadBack(t *testing.T) {
	catalog, entry := bgpTemplateBuilderCatalog(t)
	reader := peerChainReader{catalog: catalog, localAS: "OWNAS", file: entry}
	imports := bgpTemplateDirection{
		Mode: directionModeChain,
		Entries: []bgpTemplateChainEntry{
			{Choice: chainChoiceFunction + "ok_v4"},
			{Choice: chainChoiceRaw, Expr: "bgp_path.len < 50"},
		},
		Tags:                  []string{"EDGE_TAG", "(65000, 120)"},
		ClearCommunities:      true,
		ClearLargeCommunities: true,
	}
	body, ok := reader.chainBody("ipv4", "import", imports, map[string]string{})
	if !ok {
		t.Fatal("the import rows render no chain")
	}
	wantImport := "# birdy-chain: ipv4 import\n" +
		"if !ok_v4() then reject;\n" +
		"if !(bgp_path.len < 50) then reject;\n" +
		"bgp_community.empty;\n" +
		"bgp_large_community.empty;\n" +
		"bgp_large_community.add(EDGE_TAG);\n" +
		"bgp_community.add((65000, 120));\n" +
		"accept;"
	if body != wantImport {
		t.Fatalf("import chain =\n%s\nwant\n%s", body, wantImport)
	}

	exports := bgpTemplateDirection{
		Mode: directionModeChain,
		Entries: []bgpTemplateChainEntry{
			{Choice: chainChoiceFunction + "ok_v4"},
			{Choice: chainChoiceRaw, Expr: "takes_asn(65001)"},
		},
		Tags: []string{"EDGE_STD", "(65000, 20, 1)"}, Prepend: "2", PrependAS: "OWNAS",
		ClearLargeCommunities: true,
	}
	body, ok = reader.chainBody("ipv4", "export", exports, map[string]string{})
	if !ok {
		t.Fatal("the export rows render no chain")
	}
	wantExport := "# birdy-chain: ipv4 export\n" +
		"if ok_v4() || (takes_asn(65001)) then {\n" +
		"  bgp_large_community.empty;\n" +
		"  bgp_path.prepend(OWNAS);\n" +
		"  bgp_path.prepend(OWNAS);\n" +
		"  bgp_community.add(EDGE_STD);\n" +
		"  bgp_large_community.add((65000, 20, 1));\n" +
		"  accept;\n" +
		"}\n" +
		"reject;"
	if body != wantExport {
		t.Fatalf("export chain =\n%s\nwant\n%s", body, wantExport)
	}

	for _, test := range []struct {
		direction string
		spec      bgpTemplateDirection
		body      string
		want      string
	}{
		{"import", imports, wantImport, "fn:ok_v4 raw:bgp_path.len < 50 tags:EDGE_TAG,65000:120 clear:standard clear:large"},
		{"export", exports, wantExport, "fn:ok_v4 raw:takes_asn(65001) tags:EDGE_STD,65000:20:1 clear:large prepend:2OWNAS"},
	} {
		read, ok := reader.chainSpec(test.body, "ipv4", test.direction)
		if !ok {
			t.Fatalf("%s: the rows read back no chain", test.direction)
		}
		if got := chainSpecText(read); got != test.want {
			t.Errorf("%s rows = %s, want %s", test.direction, got, test.want)
		}
	}

	// Only a body the rows write back is a chain: a statement outside that shape, another
	// order, or a missing marker keeps the statement read-only, in the BIRD block's hands.
	for _, test := range []struct {
		name string
		body string
	}{
		{"a hand-written statement", strings.Replace(wantImport, "if !ok_v4() then reject;", "if bgp_path.len > 10 then reject;", 1)},
		{"a comment of their own", strings.Replace(wantImport, "accept;", "# keep this\naccept;", 1)},
		{"another order", "# birdy-chain: ipv4 import\nbgp_large_community.add(EDGE_TAG);\nif !ok_v4() then reject;\naccept;"},
		{"no marker", strings.Replace(wantImport, "# birdy-chain: ipv4 import", "# our import", 1)},
	} {
		if read, ok := reader.chainSpec(test.body, "ipv4", "import"); ok {
			t.Errorf("%s read back as %s", test.name, chainSpecText(read))
		}
	}
}

func chainSpecText(spec bgpTemplateDirection) string {
	var entries []string
	for _, entry := range spec.Entries {
		if entry.Expr != "" {
			entries = append(entries, entry.Choice+":"+entry.Expr)
			continue
		}
		entries = append(entries, entry.Choice)
	}
	text := strings.Join(entries, " ") + " tags:" + strings.Join(spec.Tags, ",")
	if spec.ClearCommunities {
		text += " clear:standard"
	}
	if spec.ClearLargeCommunities {
		text += " clear:large"
	}
	if spec.Prepend != "" || spec.PrependAS != "" {
		text += " prepend:" + spec.Prepend + spec.PrependAS
	}
	return text
}

const adaptivePeerConfChain = `define EDGE_TAG = (64496, 7, 42);

function ok_v4() -> bool { return true; }

template bgp verizon {
  local as 65547;
  ipv4 {
    import all;
    export none;
  };
}

protocol bgp AS702_SR3_V4 from verizon {
  source address 10.77.3.1;
  neighbor 10.77.3.3 as 702;
  ipv4 {
    import filter {
      # birdy-chain: ipv4 import
      if !ok_v4() then reject;
      bgp_large_community.empty;
      bgp_large_community.add(EDGE_TAG);
      accept;
    };
    export none;
  };
}
`

// A chain the config states comes back as rows, and the rows write the statement again:
// an untouched chain stages nothing, an edited entry stages the whole body.
func TestAdaptivePeerChannelChainEditsItsRows(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfChain)
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
	for _, want := range []string{
		`<option value="chain" selected>Numbered chain</option>`,
		`name="ipv4_import_chain"`,
		`<option value="fn:ok_v4" selected>ok_v4()</option>`,
		`<textarea id="ipv4_import_tags" name="ipv4_import_tags" rows="3" class="mono" spellcheck="false"`,
		">EDGE_TAG</textarea>",
		`name="ipv4_import_clear_communities" value="1">`,
		`name="ipv4_import_clear_large_communities" value="1" checked>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the form should contain %q", want)
		}
	}

	unchanged := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
		"neighbor":                            {"10.77.3.3"},
		"ipv4_import":                         {"chain"},
		"ipv4_import_chain":                   {"fn:ok_v4"},
		"ipv4_import_tags":                    {"EDGE_TAG"},
		"ipv4_import_clear_large_communities": {"1"},
	})
	if !strings.Contains(flashOf(unchanged), "changed nothing") {
		t.Errorf("flash = %q, want the untouched chain to stage nothing", flashOf(unchanged))
	}

	rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
		"neighbor":                            {"10.77.3.3"},
		"ipv4_import":                         {"chain"},
		"ipv4_import_chain":                   {"fn:ok_v4", "raw"},
		"ipv4_import_chain_expr":              {"", "bgp_path.len > 50"},
		"ipv4_import_tags":                    {"EDGE_TAG"},
		"ipv4_import_clear_large_communities": {"1"},
	})
	assertSeeOther(t, rec, "chain edit")

	channels := onlyPeerChange(t, storedDraft(t, env)).Channels
	if len(channels) != 1 || channels[0].ImportChain == nil {
		t.Fatalf("channels = %+v, want one channel stating an import chain", channels)
	}
	if want := "# birdy-chain: ipv4 import\nif !ok_v4() then reject;\nif !(bgp_path.len > 50) then reject;\nbgp_large_community.empty;\nbgp_large_community.add(EDGE_TAG);\naccept;"; channels[0].ImportChain.Body != want {
		t.Errorf("chain body =\n%s\nwant\n%s", channels[0].ImportChain.Body, want)
	}
	if got := strings.Join(channels[0].ImportChain.Functions, ","); got != "ok_v4" {
		t.Errorf("chain functions = %q, want ok_v4", got)
	}
	assertAdaptiveCandidateFile(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf",
		"      if !ok_v4() then reject;\n      if !(bgp_path.len > 50) then reject;")

	t.Run("hand-written filter", func(t *testing.T) {
		assertHandWrittenFilterReadOnly(t, handWrittenFilterPage(t))
	})
}

// A filter body birdy did not write is never shown as rows: the option keeps the
// statement as its text and the BIRD block stays the way to change it.
func handWrittenFilterPage(t *testing.T) string {
	t.Helper()
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), strings.Replace(adaptivePeerConfChain,
		"      # birdy-chain: ipv4 import\n      if !ok_v4() then reject;",
		"      if bgp_path.len > 10 then reject;", 1))
	adoptValidAdaptiveConfig(t, env)

	return env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
}

func assertHandWrittenFilterReadOnly(t *testing.T, page string) {
	t.Helper()
	for _, want := range []string{
		`<input type="text" id="ipv4_import" name="ipv4_import" class="mono" value="import filter" disabled>`,
		`an inline filter has no equivalent in birdy`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the form should show the statement with %q", want)
		}
	}
	if got := strings.Count(page, `<div class="chain-row">`); got != 4 {
		t.Errorf("chain rows = %d, want 4: a hand-written body is offered no rows beyond the panels' blanks", got)
	}
}
