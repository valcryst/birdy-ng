package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const staticBlockConfig = `router id 192.0.2.1;
ipv4 table transport4;
include "routes.conf";
`

const staticBlockInclude = `# routes for this router
protocol static origins4 {
  ipv4 { table transport4; import all; };
  check link;
  route 192.0.2.0/24 reject;
  route 192.0.2.0/24 blackhole { preference = 150; };
  route 0.0.0.0/0 via 198.51.100.1;
}

protocol static origins6 {
  ipv6;
  route 2001:db8:20::/48 recursive 2001:db8:30::1;
}
`

func staticBlockEnv(t *testing.T) (*testEnv, string) {
	t.Helper()
	env := localPeerEnv(t)
	file := filepath.Join(filepath.Dir(env.confPath), "routes.conf")
	writeAdaptiveFile(t, env.confPath, staticBlockConfig)
	writeAdaptiveFile(t, file, staticBlockInclude)
	adoptValidAdaptiveConfig(t, env)
	return env, file
}

func staticBlockPath(t *testing.T, env *testEnv, name string) string {
	t.Helper()
	page := env.do(t, "GET", adaptiveStaticRoutesPath, nil)
	row := tableRowNaming(t, page.Body.String(), name)
	link := regexp.MustCompile(`href="(/library/static-routes/[^\"]+/edit)"`).FindStringSubmatch(row)
	if link == nil {
		t.Fatalf("no edit link for %q: %s", name, row)
	}
	return link[1]
}

func staticBlockPreviewFor(t *testing.T, env *testEnv, path string, form url.Values) previewResp {
	t.Helper()
	form.Set("draftView", shownDraftView(t, env, path))
	rec := env.do(t, "POST", path+"/preview", form)
	var preview previewResp
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("preview: status=%d err=%v body=%s", rec.Code, err, rec.Body.String())
	}
	return preview
}

func assertNoStaticDraft(t *testing.T, env *testEnv) {
	t.Helper()
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("unexpected draft: ok=%v err=%v", ok, err)
	}
}

func TestAdaptiveStaticBlockCreatePreviewsAndStagesTheSameBlock(t *testing.T) {
	env, file := staticBlockEnv(t)
	if binary := os.Getenv("BIRDY_TEST_BIRD_BINARY"); binary != "" {
		env.srv.birdBinary = binary
	}
	const path = adaptiveStaticRoutesPath + "/new"
	page := env.do(t, "GET", path, nil)
	for _, want := range []string{"New static protocol", "Generated BIRD code", "Destination file", "Routing table", "IGP lookup table", `name="family" value="ipv4" checked`, `name="family" value="ipv6"`, `name="prefix" value="" aria-label="Destination prefix" placeholder="Destination prefix"`, `data-static-target aria-label="Next hop" placeholder='Next hop or "interface"' value=""`} {
		if !strings.Contains(page.Body.String(), want) {
			t.Errorf("create form missing %q", want)
		}
	}
	form := url.Values{
		"mode": {"fields"}, "name": {"defaults4"}, "file": {file}, "family": {"ipv4"}, "table": {"transport4"},
		"igpTable": {"master4"}, "checkLink": {"on"},
		"prefix": {"0.0.0.0/0", "198.51.100.0/24", "198.51.100.0/24"}, "routeSource": {"", "", ""}, "routeKind": {"via", "via", "blackhole"},
		"routeValue":               {"192.0.2.1 weight 2 via 192.0.2.2", `"eth0"`, ""},
		"static_rule_2_act_0_kind": {"preference"}, "static_rule_2_act_0_number": {"100"},
	}
	preview := staticBlockPreviewFor(t, env, path, form)
	for _, want := range []string{"protocol static defaults4", "ipv4 { table transport4; };", "igp table master4;", "check link on;", "route 0.0.0.0/0 via 192.0.2.1 weight 2 via 192.0.2.2;", `route 198.51.100.0/24 via "eth0";`, "route 198.51.100.0/24 blackhole { preference = 100; };"} {
		if !strings.Contains(preview.Preview, want) {
			t.Errorf("preview missing %q: %+v", want, preview)
		}
	}
	if preview.Err != "" || preview.File != "routes.conf" {
		t.Fatalf("preview = %+v", preview)
	}
	assertNoStaticDraft(t, env)
	rec := postAdaptiveForm(t, env, path, form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("stage: %d %s", rec.Code, rec.Body.String())
	}
	draft := storedDraft(t, env)
	if len(draft.Changes.StaticBlocks) != 1 || draft.Changes.StaticBlocks[0].Block != preview.Preview || draft.Changes.StaticBlocks[0].File != file {
		t.Fatalf("draft = %+v", draft.Changes.StaticBlocks)
	}
	source, err := env.srv.readAdaptiveConfig()
	if err != nil {
		t.Fatal(err)
	}
	candidate, blockers, err := env.srv.adaptiveEdits(source.parsed, draft.Changes)
	if err != nil || len(blockers) != 0 {
		t.Fatalf("candidate: %v %v", blockers, err)
	}
	found := false
	for _, candidateFile := range candidate.set.Files {
		if candidateFile.Path == "routes.conf" {
			found = strings.Contains(candidateFile.Content, preview.Preview)
		}
	}
	if !found {
		t.Fatal("candidate routes.conf does not include the preview")
	}
	if readAdaptiveFile(t, file) != staticBlockInclude {
		t.Fatal("staging changed the config on disk")
	}
	if list := env.do(t, "GET", adaptiveStaticRoutesPath, nil).Body.String(); !strings.Contains(list, "Pending creation:") || !strings.Contains(list, "defaults4") {
		t.Fatal("the list does not show the pending create")
	}
}

func TestAdaptiveStaticBlockEditPreservesTheExistingBlockAndFoldsChanges(t *testing.T) {
	env, _ := staticBlockEnv(t)
	path := staticBlockPath(t, env, "origins4")
	page := env.do(t, "GET", path, nil).Body.String()
	for _, want := range []string{"Edit origins4", "Generated BIRD code", `name="prefix" value="0.0.0.0/0"`, `name="prefix" value="192.0.2.0/24"`, `<option value="preference" selected>`, `data-static-target aria-label="Next hop" placeholder='Next hop or "interface"' value="198.51.100.1"`} {
		if !strings.Contains(page, want) {
			t.Errorf("edit missing %q", want)
		}
	}
	list := env.do(t, "GET", adaptiveStaticRoutesPath, nil).Body.String()
	if strings.Contains(list, "Config file") || strings.Contains(tableRowNaming(t, list, "origins4"), "routes.conf") {
		t.Fatal("the list shows a config file column")
	}
	if strings.Contains(page, `id="static-file"`) || strings.Contains(page, `aria-label="Next hop type"`) {
		t.Fatal("the edit form duplicates the source file or via control")
	}
	row := tableRowNaming(t, list, "origins6")
	if !strings.Contains(row, "master6") {
		t.Fatalf("IPv6 block did not show its effective table: %s", row)
	}
	form := url.Values{
		"mode": {"fields"}, "name": {"origins4"}, "family": {"ipv4"}, "table": {"transport4"}, "checkLink": {"on"},
		"prefix": {"192.0.2.0/24", "192.0.2.0/24", "0.0.0.0/0"}, "routeSource": {"0", "1", "2"}, "routeKind": {"unreachable", "blackhole", "via"},
		"routeValue":               {"", "", "198.51.100.1"},
		"static_rule_1_act_0_kind": {"preference"}, "static_rule_1_act_0_number": {"150"},
	}
	if rec := postAdaptiveForm(t, env, path, form); rec.Code != http.StatusSeeOther || !strings.Contains(flashOf(rec), "did not change") {
		t.Fatalf("unchanged save: %d %s", rec.Code, rec.Body.String())
	}
	assertNoStaticDraft(t, env)
	form["prefix"][0] = "192.0.2.0/25"
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "update")
	form["routeValue"][2] = "198.51.100.2"
	preview := staticBlockPreviewFor(t, env, path, form)
	if preview.Err != "" || !strings.Contains(preview.Preview, "route 192.0.2.0/25 reject;") {
		t.Fatalf("edit preview = %+v", preview)
	}
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "update again")
	draft := storedDraft(t, env)
	want := strings.Replace(staticBlockInclude, "route 192.0.2.0/24 reject;", "route 192.0.2.0/25 reject;", 1)
	want = strings.Replace(want, "via 198.51.100.1;", "via 198.51.100.2;", 1)
	assertAdaptiveCandidateExact(t, env, draft.Changes, "routes.conf", want)
	if len(draft.Changes.StaticBlocks) != 1 || draft.Changes.StaticBlocks[0].Block != preview.Preview {
		t.Fatalf("edit draft = %+v", draft.Changes.StaticBlocks)
	}
	if page := env.do(t, "GET", path, nil).Body.String(); !strings.Contains(page, `name="prefix" value="192.0.2.0/25"`) {
		t.Fatal("edit did not reload staged values")
	}
}

func TestAdaptiveStaticBlockRefusesWrongFamilyAndStaleOrNativeWrites(t *testing.T) {
	env, file := staticBlockEnv(t)
	const path = adaptiveStaticRoutesPath + "/new"
	form := url.Values{
		"file": {file}, "name": {"defaults6"}, "family": {"ipv6"}, "prefix": {"0.0.0.0/0"},
		"routeSource": {""}, "routeKind": {"blackhole"}, "routeValue": {""},
	}
	if preview := staticBlockPreviewFor(t, env, path, form); preview.Err == "" {
		t.Fatal("wrong-family prefix was accepted")
	}
	assertNoStaticDraft(t, env)
	if rec := env.do(t, "POST", adaptiveStaticRoutesPath+"/1/edit", url.Values{"draftView": {shownDraftView(t, env, path)}}); rec.Code != http.StatusNotFound {
		t.Fatalf("native ID accepted by adaptive editor: %d", rec.Code)
	}
	stale := shownDraftView(t, env, path)
	form.Set("prefix", "::/0")
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "create")
	form.Set("draftView", stale)
	form.Set("name", "stale6")
	if rec := env.do(t, "POST", path, form); rec.Code != http.StatusConflict {
		t.Fatalf("stale status = %d", rec.Code)
	}
	if draft := storedDraft(t, env); len(draft.Changes.StaticBlocks) != 1 || draft.Changes.StaticBlocks[0].Name != "defaults6" {
		t.Fatalf("unexpected draft: %+v", draft.Changes)
	}
	if routes, err := env.store.ListStaticRoutes(); err != nil || len(routes) != 0 {
		t.Fatalf("adaptive request touched native routes: %+v %v", routes, err)
	}
}

func TestAdaptiveStaticBlockPreviewReportsBIRDRefusal(t *testing.T) {
	binary := os.Getenv("BIRDY_TEST_BIRD_BINARY")
	if binary == "" {
		t.Skip("requires BIRD 3.3.4")
	}
	env, file := staticBlockEnv(t)
	env.srv.birdBinary = binary
	form := url.Values{
		"file": {file}, "name": {"invalid4"}, "family": {"ipv4"}, "prefix": {"0.0.0.0/0"},
		"routeSource": {""}, "routeKind": {"via"}, "routeValue": {"192.0.2.1 weight 0"},
	}
	preview := staticBlockPreviewFor(t, env, adaptiveStaticRoutesPath+"/new", form)
	if !strings.Contains(preview.Err, "Weight must be in range") || !strings.Contains(preview.Preview, "weight 0;") {
		t.Fatalf("preview = %+v", preview)
	}
	assertNoStaticDraft(t, env)
}

func TestAdaptiveStaticBlockEditPreservesRouteTrivia(t *testing.T) {
	env, file := staticBlockEnv(t)
	writeAdaptiveFile(t, file, strings.Replace(staticBlockInclude, "via 198.51.100.1", "via\t198.51.100.1", 1))
	path := staticBlockPath(t, env, "origins4")
	form := url.Values{
		"name": {"origins4"}, "family": {"ipv4"}, "table": {"transport4"}, "checkLink": {"on"},
		"prefix": {"192.0.2.0/24", "192.0.2.0/24", "0.0.0.0/0"}, "routeSource": {"0", "1", "2"}, "routeKind": {"unreachable", "blackhole", "via"},
		"routeValue":               {"", "", "198.51.100.1"},
		"static_rule_1_act_0_kind": {"preference"}, "static_rule_1_act_0_number": {"150"},
	}
	if rec := postAdaptiveForm(t, env, path, form); rec.Code != http.StatusSeeOther || !strings.Contains(flashOf(rec), "did not change") {
		t.Fatalf("unchanged save: %d %s", rec.Code, rec.Body.String())
	}
	assertNoStaticDraft(t, env)
}

func TestAdaptiveStaticBlockEditMasksAndPreservesStagedLiterals(t *testing.T) {
	env, file := staticBlockEnv(t)
	original := strings.Replace(staticBlockInclude, "preference = 150;", `password "saved-marker";`, 1)
	writeAdaptiveFile(t, file, original)
	path := staticBlockPath(t, env, "origins4")
	page := env.do(t, "GET", path, nil).Body.String()
	if strings.Contains(page, "saved-marker") || !strings.Contains(page, "********") {
		t.Fatal("the form did not mask the existing route clause")
	}
	block := strings.TrimSpace(strings.SplitN(strings.SplitN(original, "protocol static origins4", 2)[1], "protocol static origins6", 2)[0])
	block = "protocol static origins4 " + strings.Replace(block, "saved-marker", "pending-marker", 1)
	assertSeeOther(t, postAdaptiveForm(t, env, path, url.Values{"mode": {"source"}, "block": {block}}), "stage source")
	form := url.Values{
		"name": {"origins4"}, "family": {"ipv4"}, "table": {"transport4"}, "checkLink": {"off"},
		"prefix": {"192.0.2.0/24", "192.0.2.0/24", "0.0.0.0/0"}, "routeSource": {"0", "1", "2"}, "routeKind": {"unreachable", "source", "via"},
		"routeValue": {"", "", "198.51.100.1"},
	}
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "update fields")
	want := strings.Replace(strings.Replace(original, "saved-marker", "pending-marker", 1), "check link;", "check link off;", 1)
	draft := storedDraft(t, env)
	source, err := env.srv.readAdaptiveConfig()
	if err != nil {
		t.Fatal(err)
	}
	candidate, blockers, err := env.srv.adaptiveEdits(source.parsed, draft.Changes)
	if err != nil || len(blockers) != 0 {
		t.Fatalf("candidate: %v %v", blockers, err)
	}
	for _, file := range candidate.set.Files {
		if file.Path == "routes.conf" && file.Content == want {
			return
		}
	}
	t.Fatal("the candidate did not preserve the staged literal and update check link")
}

func TestAdaptiveStaticBlockInvalidSourceRemainsInTheEditor(t *testing.T) {
	env, file := staticBlockEnv(t)
	form := url.Values{"file": {file}, "mode": {"source"}, "block": {`protocol static incomplete { ipv4; route 0.0.0.0/0 via "eth0`}}
	rec := postAdaptiveForm(t, env, adaptiveStaticRoutesPath+"/new", form)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "contains an invalid token") || !strings.Contains(rec.Body.String(), "protocol static incomplete") {
		t.Fatalf("invalid source response: %d %s", rec.Code, rec.Body.String())
	}
	assertNoStaticDraft(t, env)
}

func TestAdaptiveStaticBlockEditsROAFields(t *testing.T) {
	env, file := staticBlockEnv(t)
	if binary := os.Getenv("BIRDY_TEST_BIRD_BINARY"); binary != "" {
		env.srv.birdBinary = binary
	}
	writeAdaptiveFile(t, file, staticBlockInclude+"\nroa4 table r4;\nprotocol static validation {\n  roa4;\n  route 192.0.2.0/24 max  24 as 64500; # keep\n}\n")
	path := staticBlockPath(t, env, "validation")
	page := env.do(t, "GET", path, nil).Body.String()
	for _, want := range []string{`value="roa4" checked`, "BIRD default (r4)", `placeholder="Length" value="24"`, `placeholder="Origin AS" value="64500"`} {
		if !strings.Contains(page, want) {
			t.Errorf("ROA form missing %q", want)
		}
	}
	form := url.Values{
		"mode": {"fields"}, "name": {"validation"}, "family": {"roa4"}, "table": {""},
		"prefix": {"192.0.2.0/24", "198.51.100.0/24"}, "routeSource": {"0", ""}, "routeKind": {"max", "max"},
		"routeValue": {"24 as 64500", "25 as 64501"},
	}
	preview := staticBlockPreviewFor(t, env, path, form)
	want := "protocol static validation {\n  roa4;\n  route 192.0.2.0/24 max  24 as 64500; # keep\n  route 198.51.100.0/24 max 25 as 64501;\n}"
	if preview.Err != "" || preview.Preview != want {
		t.Fatalf("preview = %+v, want %s", preview, want)
	}
	form["routeValue"] = []string{" as 64500", "25 as 64501"}
	if preview := staticBlockPreviewFor(t, env, path, form); !strings.Contains(preview.Err, "Enter a max length and an origin AS") {
		t.Errorf("preview without max length = %+v", preview)
	}
}

func TestAdaptiveStaticBlockNonIPChannelIsEditedAsSource(t *testing.T) {
	env, file := staticBlockEnv(t)
	writeAdaptiveFile(t, file, staticBlockInclude+"\nprotocol static validation { aspa; }\n")
	path := staticBlockPath(t, env, "validation")
	page := env.do(t, "GET", path, nil).Body.String()
	if !strings.Contains(page, "Stage change") || !strings.Contains(page, `value="fields" data-mode-radio disabled`) {
		t.Fatal("a non-IP channel should open in BIRD block mode only")
	}
	rec := postAdaptiveForm(t, env, path, url.Values{"mode": {"fields"}, "family": {"ipv4"}})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "The fields cannot edit this protocol") {
		t.Fatalf("fields response: %d", rec.Code)
	}
	assertNoStaticDraft(t, env)
	block := "# test data\nprotocol static validation {\n  aspa;\n  route aspa 64500 providers 64501;\n}"
	assertSeeOther(t, postAdaptiveForm(t, env, path, url.Values{"mode": {"source"}, "block": {block}}), "edit another static type")
	if page := env.do(t, "GET", path, nil).Body.String(); !strings.Contains(page, ">"+block+"</textarea>") {
		t.Error("reopening lost the block as typed")
	}
}

func TestAdaptiveStaticBlockRawEditAndDelete(t *testing.T) {
	env, _ := staticBlockEnv(t)
	path := staticBlockPath(t, env, "origins6")
	form := url.Values{"mode": {"source"}, "block": {`protocol static origins6 { ipv6; route ::/0 via "eth0"; }`}}
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "source edit")
	deletePath := strings.TrimSuffix(path, "/edit") + "/delete"
	rec := env.do(t, "POST", deletePath, url.Values{"draftView": {shownDraftView(t, env, path)}})
	assertSeeOther(t, rec, "delete block")
	draft := storedDraft(t, env)
	if len(draft.Changes.StaticBlocks) != 1 || draft.Changes.StaticBlocks[0].Kind != configmap.ChangeDelete {
		t.Fatalf("delete draft = %+v", draft.Changes.StaticBlocks)
	}
	if page := env.do(t, "GET", path, nil).Body.String(); !strings.Contains(page, "pending draft removes this protocol") || strings.Contains(page, "Stage change") {
		t.Fatal("a pending removal still allows editing")
	}
	if err := env.store.SwitchToNativeConfigMode(); err != nil {
		t.Fatal(err)
	}
	if rec := env.do(t, "POST", path, url.Values{"draftView": {"0.aaaaaaaaaaaaaaaa"}}); rec.Code != http.StatusConflict {
		t.Fatalf("adaptive form survived a switch to native mode: %d", rec.Code)
	}
}

func staticBlockClonePath(t *testing.T, env *testEnv, name string) string {
	t.Helper()
	page := env.do(t, "GET", adaptiveStaticRoutesPath, nil).Body.String()
	row := tableRowNaming(t, page, name)
	link := regexp.MustCompile(`href="(/library/static-routes/new\?clone=[^"]+)"`).FindStringSubmatch(row)
	if link == nil {
		t.Fatalf("no clone link for %q: %s", name, row)
	}
	return link[1]
}

func TestAdaptiveStaticBlockClonePrefillsTheCreationEditor(t *testing.T) {
	env, file := staticBlockEnv(t)
	clonePath := staticBlockClonePath(t, env, "origins4")
	cloneID := strings.TrimPrefix(clonePath, adaptiveStaticRoutesPath+"/new?clone=")
	row := tableRowNaming(t, env.do(t, "GET", adaptiveStaticRoutesPath, nil).Body.String(), "origins4")
	_, actions, _ := strings.Cut(row, `class="row-actions"`)
	editAt := strings.Index(actions, `/edit"`)
	cloneAt := strings.Index(actions, clonePath)
	deleteAt := strings.Index(actions, `/delete"`)
	if editAt < 0 || cloneAt < 0 || deleteAt < 0 || editAt >= cloneAt || cloneAt >= deleteAt {
		t.Fatalf("row actions = %s, want edit, clone and delete in that order", row)
	}
	if !strings.Contains(row, `title="Clone origins4 into a new static protocol"`) {
		t.Errorf("clone action lacks its label: %s", row)
	}

	page := env.do(t, "GET", clonePath, nil)
	if page.Code != http.StatusOK {
		t.Fatalf("clone form: %d %s", page.Code, page.Body.String())
	}
	body := page.Body.String()
	for _, want := range []string{
		`<form method="post" action="/library/static-routes/new"`,
		`data-preview-url="/library/static-routes/new/preview"`,
		`<h1>Clone origins4</h1>`,
		`name="clone" value="` + cloneID + `"`,
		`id="static-name" class="mono" name="name" value="origins4" autocomplete="off" autofocus>`,
		`<option value="` + file + `" selected>routes.conf</option>`,
		`name="family" value="ipv4" checked>`,
		`<option value="transport4" data-table-family="ipv4" selected>`,
		`name="prefix" value="0.0.0.0/0"`,
		`name="prefix" value="192.0.2.0/24"`,
		`value="198.51.100.1"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("clone form missing %q", want)
		}
	}
	assertNoStaticDraft(t, env)
	if readAdaptiveFile(t, file) != staticBlockInclude {
		t.Fatal("opening the clone form changed the config on disk")
	}
}

func TestAdaptiveStaticBlockCloneStagesTheCopiedBlockUnderItsNewName(t *testing.T) {
	env, file := staticBlockEnv(t)
	clonePath := staticBlockClonePath(t, env, "origins4")
	cloneID := strings.TrimPrefix(clonePath, adaptiveStaticRoutesPath+"/new?clone=")
	const wantBlock = `protocol static origins4_copy {
  ipv4 { table transport4; import all; };
  check link;
  route 192.0.2.0/24 reject;
  route 192.0.2.0/24 blackhole { preference = 150; };
  route 0.0.0.0/0 via 198.51.100.1;
}`
	form := url.Values{
		"clone": {cloneID}, "mode": {"fields"}, "name": {"origins4_copy"}, "file": {file}, "family": {"ipv4"},
		"table": {"transport4"}, "checkLink": {"on"},
		"prefix":                   {"192.0.2.0/24", "192.0.2.0/24", "0.0.0.0/0"},
		"routeSource":              {"0", "1", "2"},
		"routeKind":                {"unreachable", "blackhole", "via"},
		"routeValue":               {"", "", "198.51.100.1"},
		"static_rule_1_act_0_kind": {"preference"}, "static_rule_1_act_0_number": {"150"},
	}
	preview := staticBlockPreviewFor(t, env, adaptiveStaticRoutesPath+"/new", form)
	if preview.Err != "" || preview.File != "routes.conf" || preview.Preview != wantBlock {
		t.Fatalf("clone preview = %+v, want %q in routes.conf", preview, wantBlock)
	}
	assertNoStaticDraft(t, env)

	rec := postAdaptiveForm(t, env, adaptiveStaticRoutesPath+"/new", form)
	assertSeeOther(t, rec, "stage clone")
	draft := storedDraft(t, env)
	if len(draft.Changes.StaticBlocks) != 1 {
		t.Fatalf("draft static blocks = %+v, want one create", draft.Changes.StaticBlocks)
	}
	change := draft.Changes.StaticBlocks[0]
	if change.Kind != configmap.ChangeCreate || change.Name != "origins4_copy" || change.File != file ||
		change.FileHash != "" || change.Offset != 0 || change.Block != wantBlock {
		t.Fatalf("staged clone = %+v, want a create of %q in %s", change, wantBlock, file)
	}
	assertAdaptiveCandidateFile(t, env, draft.Changes, "routes.conf", wantBlock, "protocol static origins4 {")
	if readAdaptiveFile(t, file) != staticBlockInclude {
		t.Fatal("staging the clone wrote the config on disk")
	}
}

func TestAdaptiveStaticBlockClonePreservesMaskedSecrets(t *testing.T) {
	for _, mode := range []string{"fields", "source"} {
		for _, pending := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/pending=%t", mode, pending), func(t *testing.T) {
				env, file := staticBlockEnv(t)
				original := strings.Replace(staticBlockInclude, "preference = 150;", `password "saved-marker";`, 1)
				writeAdaptiveFile(t, file, original)
				path := staticBlockPath(t, env, "origins4")
				_, savedBlock, _ := strings.Cut(original, "\n")
				savedBlock, _, _ = strings.Cut(savedBlock, "protocol static origins6")
				maskedBlock := strings.ReplaceAll(strings.TrimSpace(savedBlock), "saved-marker", "********")
				checkLink := "on"
				if pending {
					maskedBlock = strings.Replace(maskedBlock, "check link;", "check link off;", 1)
					assertSeeOther(t, postAdaptiveForm(t, env, path, url.Values{"mode": {"source"}, "block": {maskedBlock}}), "stage masked edit")
					checkLink = "off"
				}
				clonePath := staticBlockClonePath(t, env, "origins4")
				if page := env.do(t, http.MethodGet, clonePath, nil).Body.String(); strings.Contains(page, "saved-marker") {
					t.Fatal("clone editor revealed a secret")
				}
				form := url.Values{
					"clone": {strings.TrimPrefix(clonePath, adaptiveStaticRoutesPath+"/new?clone=")}, "mode": {mode},
					"name": {"origins4_copy"}, "file": {file}, "family": {"ipv4"}, "table": {"transport4"}, "checkLink": {checkLink},
					"prefix": {"192.0.2.0/24", "192.0.2.0/24", "0.0.0.0/0"}, "routeSource": {"0", "1", "2"}, "routeKind": {"unreachable", "source", "via"},
					"routeValue": {"", "", "198.51.100.1"},
					"block":      {strings.Replace(maskedBlock, "protocol static origins4", "protocol static origins4_copy", 1)},
				}
				if preview := staticBlockPreviewFor(t, env, adaptiveStaticRoutesPath+"/new", form); preview.Err != "" ||
					strings.Contains(preview.Preview, "saved-marker") || !strings.Contains(preview.Preview, "********") {
					t.Fatalf("clone preview did not preserve the mask: %+v", preview)
				}
				assertSeeOther(t, postAdaptiveForm(t, env, adaptiveStaticRoutesPath+"/new", form), "stage masked clone")
				draft := storedDraft(t, env)
				source, err := env.srv.readAdaptiveConfig()
				if err != nil {
					t.Fatal(err)
				}
				// The synthetic secret tests redaction, not BIRD's static-protocol grammar.
				candidate, blockers, err := env.srv.adaptiveEdits(source.parsed, draft.Changes)
				if err != nil || len(blockers) != 0 {
					t.Fatalf("candidate: %v %v", blockers, err)
				}
				want := strings.ReplaceAll(form.Get("block"), "********", "saved-marker")
				for _, candidateFile := range candidate.set.Files {
					if candidateFile.Path == "routes.conf" && strings.Contains(candidateFile.Content, want) {
						return
					}
				}
				t.Fatal("the cloned block did not carry over the source literal")
			})
		}
	}
}

func TestAdaptiveStaticBlockCloneRefusesReadOnlySource(t *testing.T) {
	env, file := staticBlockEnv(t)
	writeAdaptiveFile(t, filepath.Join(filepath.Dir(file), "extra.conf"), "route 192.0.2.0/24 blackhole;\n")
	writeAdaptiveFile(t, file, staticBlockInclude+"\nprotocol static validation {\n  ipv4;\n  include \"extra.conf\";\n}\n")
	list := env.do(t, "GET", adaptiveStaticRoutesPath, nil).Body.String()
	row := tableRowNaming(t, list, "validation")
	if strings.Contains(row, "/new?clone=") || !strings.Contains(row, "Read-only") {
		t.Fatalf("read-only row = %s, want no clone action", row)
	}
	id := regexp.MustCompile(`href="/library/static-routes/([0-9a-f]+)/edit"`).FindStringSubmatch(row)
	if id == nil {
		t.Fatalf("read-only row names no block: %s", row)
	}
	clonePath := adaptiveStaticRoutesPath + "/new?clone=" + id[1]
	page := env.do(t, "GET", clonePath, nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "carries an include") {
		t.Fatalf("read-only clone form: %d %s", page.Code, page.Body.String())
	}
	if strings.Contains(page.Body.String(), "Stage new protocol") {
		t.Fatal("read-only clone form offers a save button")
	}
	form := url.Values{
		"clone": {id[1]}, "draftView": {shownDraftView(t, env, clonePath)},
		"mode": {"fields"}, "name": {"validation_copy"}, "file": {file}, "family": {"ipv4"},
		"prefix": {"192.0.2.0/24"}, "routeSource": {""}, "routeKind": {"blackhole"}, "routeValue": {""},
	}
	rec := env.do(t, "POST", adaptiveStaticRoutesPath+"/new", form)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "carries an include") {
		t.Fatalf("read-only clone save: %d %s", rec.Code, rec.Body.String())
	}
	assertNoStaticDraft(t, env)
}
