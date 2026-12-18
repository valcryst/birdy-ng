package web

import (
	"encoding/json"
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
		"prefix": {"0.0.0.0/0", "198.51.100.0/24", "198.51.100.0/24"}, "routeKind": {"via", "via", "custom"},
		"routeValue": {"192.0.2.1 weight 2 via 192.0.2.2", `"eth0"`, "blackhole { preference = 100; }"},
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
	for _, want := range []string{"Edit origins4", "Generated BIRD code", `name="prefix" value="0.0.0.0/0"`, `name="prefix" value="192.0.2.0/24"`, "blackhole { preference = 150; }", `data-static-target aria-label="Next hop" placeholder='Next hop or "interface"' value="198.51.100.1"`} {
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
		"prefix": {"192.0.2.0/24", "192.0.2.0/24", "0.0.0.0/0"}, "routeKind": {"unreachable", "custom", "via"},
		"routeValue": {"", "blackhole { preference = 150; }", "198.51.100.1"},
	}
	if rec := postAdaptiveForm(t, env, path, form); rec.Code != http.StatusSeeOther || !strings.Contains(flashOf(rec), "did not change") {
		t.Fatalf("unchanged save: %d %s", rec.Code, rec.Body.String())
	}
	assertNoStaticDraft(t, env)
	form["prefix"][0] = "192.0.2.0/25"
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "update")
	form["routeValue"][2] = "198.51.100.2"
	preview := staticBlockPreviewFor(t, env, path, form)
	if preview.Err != "" || !strings.Contains(preview.Preview, "route 192.0.2.0/25 unreachable;") {
		t.Fatalf("edit preview = %+v", preview)
	}
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "update again")
	draft := storedDraft(t, env)
	want := strings.Replace(staticBlockInclude, "route 192.0.2.0/24 reject;", "route 192.0.2.0/25 unreachable;", 1)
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
		"routeKind": {"blackhole"}, "routeValue": {""},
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
		"routeKind": {"via"}, "routeValue": {"192.0.2.1 weight 0"},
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
		"prefix": {"192.0.2.0/24", "192.0.2.0/24", "0.0.0.0/0"}, "routeKind": {"unreachable", "custom", "via"},
		"routeValue": {"", "blackhole { preference = 150; }", "198.51.100.1"},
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
		"prefix": {"192.0.2.0/24", "192.0.2.0/24", "0.0.0.0/0"}, "routeKind": {"unreachable", "custom", "via"},
		"routeValue": {"", `blackhole { password "********"; }`, "198.51.100.1"},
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

func TestAdaptiveStaticBlockNonIPChannelIsReadOnly(t *testing.T) {
	env, file := staticBlockEnv(t)
	writeAdaptiveFile(t, file, staticBlockInclude+"\nprotocol static validation { roa4; }\n")
	path := staticBlockPath(t, env, "validation")
	page := env.do(t, "GET", path, nil).Body.String()
	if strings.Contains(page, "Stage changes") || !strings.Contains(page, `readonly>protocol static validation`) {
		t.Fatal("non-IP channel is not read-only")
	}
	rec := env.do(t, "POST", strings.TrimSuffix(path, "/edit")+"/delete", url.Values{"draftView": {shownDraftView(t, env, path)}})
	if rec.Code != http.StatusConflict {
		t.Fatalf("delete response: %d", rec.Code)
	}
	assertNoStaticDraft(t, env)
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
	if page := env.do(t, "GET", path, nil).Body.String(); !strings.Contains(page, "pending draft removes this protocol") || strings.Contains(page, "Stage changes") {
		t.Fatal("a pending removal still allows editing")
	}
	if err := env.store.SwitchToNativeConfigMode(); err != nil {
		t.Fatal(err)
	}
	if rec := env.do(t, "POST", path, url.Values{"draftView": {"0.aaaaaaaaaaaaaaaa"}}); rec.Code != http.StatusConflict {
		t.Fatalf("adaptive form survived a switch to native mode: %d", rec.Code)
	}
}
