package web

import (
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestAdaptiveFilterNewShowsOneFilterEditor(t *testing.T) {
	env := policyEnv(t)
	for _, suffix := range []string{"", "?direction=export&preset=EXPORT_OWN", "?mode=code", "?custom=1"} {
		t.Run(suffix, func(t *testing.T) {
			rec := env.do(t, http.MethodGet, adaptiveFilterNewPath+suffix, nil)
			page := rec.Body.String()
			if rec.Code != http.StatusOK {
				t.Fatalf("new filter returned %d", rec.Code)
			}
			for _, want := range []string{"<h1>New filter</h1>", `name="file"`,
				`value="` + peerFile(env) + `" selected`, `data-preview-url="/policies/new/preview"`, "Stage filter", "bird.conf (entry file)", "BIRD code"} {
				if !strings.Contains(page, want) {
					t.Errorf("new filter is missing %q", want)
				}
			}
			for _, unwanted := range []string{"Policy type", "Use preset", `name="direction"`, `name="familyV4"`, `name="familyV6"`, "Called functions", "The first matching rule decides."} {
				if strings.Contains(page, unwanted) {
					t.Errorf("new filter still shows %q", unwanted)
				}
			}
			if suffix == "?mode=code" || suffix == "?custom=1" {
				if !strings.Contains(page, `name="editMode" value="code"`) || !strings.Contains(page, `name="block"`) {
					t.Error("new filter has no BIRD code editor")
				}
			} else if !strings.Contains(page, `name="name" class="mono" value=""`) || !strings.Contains(page, "Filter rules") || !strings.Contains(page, `value="reject" selected`) ||
				!strings.Contains(page, "filter FILTER_NAME {") || !regexp.MustCompile(`data-rule-list>\s*</div>`).MatchString(page) {
				t.Error("new builder is not empty with Reject as the default")
			}
		})
	}
}

func TestAdaptiveFilterNewScopesSymbolsAtTheChosenInsertionPoint(t *testing.T) {
	env := policyEnv(t)
	writeAdaptiveFile(t, env.confPath, `router id 10.99.0.1;
function early_match() -> bool { return true; }
roa4 table origin4;
include "bgp.d/verizon.conf";
function late_match() -> bool { return false; }
`)
	adoptValidAdaptiveConfig(t, env)
	page := env.do(t, http.MethodGet, adaptiveFilterNewPath, nil).Body.String()
	match := regexp.MustCompile(`data-filter-scope="([^"]+)"`).FindStringSubmatch(page)
	if len(match) != 2 {
		t.Fatal("the filter editor does not tell pickers which symbols are in scope")
	}
	var scope struct {
		Files   map[string]int
		Symbols map[string]int
	}
	if err := json.Unmarshal([]byte(html.UnescapeString(match[1])), &scope); err != nil {
		t.Fatal(err)
	}
	entry, peer := scope.Files[env.confPath], scope.Files[peerFile(env)]
	if early, ok := scope.Symbols["early_match"]; !ok || early >= entry || early >= peer {
		t.Fatalf("early function visibility = %+v", scope)
	}
	if late, ok := scope.Symbols["late_match"]; !ok || late < entry || late < peer {
		t.Fatalf("late function visibility = %+v", scope)
	}
	if origin, ok := scope.Symbols["origin4"]; !ok || origin >= entry || origin >= peer {
		t.Fatalf("ROA table visibility = %+v", scope)
	}
}

func TestAdaptiveFilterNewOffersEntryFileFunctionsAheadOfTheSessions(t *testing.T) {
	env := policyEnv(t)
	writeAdaptiveFile(t, env.confPath, `router id 10.99.0.1;
function from_edge(int asn) -> bool { return bgp_path.first = asn; }
include "bgp.d/verizon.conf";
`)
	adoptValidAdaptiveConfig(t, env)
	page := env.do(t, http.MethodGet, adaptiveFilterNewPath, nil).Body.String()
	match := regexp.MustCompile(`data-filter-scope="([^"]+)"`).FindStringSubmatch(page)
	if len(match) != 2 {
		t.Fatal("the filter editor does not tell pickers which symbols are in scope")
	}
	var scope struct {
		Files   map[string]int
		Symbols map[string]int
	}
	if err := json.Unmarshal([]byte(html.UnescapeString(match[1])), &scope); err != nil {
		t.Fatal(err)
	}
	at, ok := scope.Symbols["from_edge"]
	if !ok || at >= scope.Files[env.confPath] || !strings.Contains(page, `label="from_edge(int asn)"`) {
		t.Fatalf("the entry file does not offer from_edge: %+v", scope)
	}
}

func TestAdaptiveFilterNewPreviewsAndStagesExactlyOneBlock(t *testing.T) {
	env := policyEnv(t)
	if bin := os.Getenv("BIRDY_TEST_BIRD_BINARY"); bin != "" {
		env.srv.birdBinary = bin
	}
	before, peerBefore := readAdaptiveFile(t, env.confPath), readAdaptiveFile(t, peerFile(env))
	form := url.Values{
		"name": {"edge_routes"}, "editMode": {"chain"}, "file": {peerFile(env)},
		"filter_default_action": {"reject"}, "filter_default_log": {"not exported"},
		"filter_rule_0_action": {"accept"}, "filter_rule_0_match": {"any"},
		"filter_rule_0_cond_0_kind": {"prefix"}, "filter_rule_0_cond_0_op": {"="}, "filter_rule_0_cond_0_text": {"192.0.2.0/24"},
		"filter_rule_0_cond_1_kind": {"prefix"}, "filter_rule_0_cond_1_op": {"="}, "filter_rule_0_cond_1_text": {"2001:db8::/32"},
		"draftView": {shownDraftView(t, env, adaptiveFilterNewPath)},
	}
	res := policyEditPreview(t, env, adaptiveFilterNewPath, form)
	if res.Err != "" || res.File != "bgp.d/verizon.conf" {
		t.Fatalf("preview = %+v", res)
	}
	for _, want := range []string{"filter edge_routes {", "192.0.2.0/24", "2001:db8::/32", `reject "not exported";`} {
		if !strings.Contains(res.Preview, want) {
			t.Errorf("code preview lacks %q:\n%s", want, res.Preview)
		}
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("preview stored a draft: found=%t error=%v", ok, err)
	}
	assertSeeOther(t, env.do(t, http.MethodPost, adaptiveFilterNewPath, form), "stage a new filter")
	changes := storedDraft(t, env).Changes
	if len(changes.Policies) != 1 || changes.Policies[0].Name != "edge_routes" || changes.Policies[0].Kind != configmap.ChangeCreate || changes.Policies[0].File != peerFile(env) {
		t.Fatalf("staged policies = %+v", changes.Policies)
	}
	assertAdaptiveCandidateExact(t, env, changes, "bgp.d/verizon.conf", strings.Replace(peerBefore, "template bgp ", res.Preview+"\n\ntemplate bgp ", 1))
	if readAdaptiveFile(t, env.confPath) != before || readAdaptiveFile(t, peerFile(env)) != peerBefore {
		t.Error("staging changed a config file")
	}
}

func TestAdaptiveFilterNewRefusesAFileBeforeItsDependency(t *testing.T) {
	env := policyEnv(t)
	bin := os.Getenv("BIRDY_TEST_BIRD_BINARY")
	if bin == "" {
		t.Skip("BIRDY_TEST_BIRD_BINARY names no checker")
	}
	env.srv.birdBinary = bin
	late := filepath.Join(filepath.Dir(env.confPath), "late.conf")
	writeAdaptiveFile(t, late, "function lab_helper() -> bool { return true; }\n")
	writeAdaptiveFile(t, env.confPath, "router id 10.99.0.1;\ninclude \"bgp.d/*.conf\";\ninclude \"late.conf\";\n")
	adoptValidAdaptiveConfig(t, env)
	form := url.Values{
		"name": {"edge_routes"}, "editMode": {"chain"}, "file": {env.confPath},
		"filter_default_action": {"reject"}, "filter_rule_0_action": {"accept"},
		"filter_rule_0_cond_0_kind": {"function"}, "filter_rule_0_cond_0_text": {"lab_helper"},
		"draftView": {shownDraftView(t, env, adaptiveFilterNewPath)},
	}
	if res := policyEditPreview(t, env, adaptiveFilterNewPath, form); res.Preview != "" || !strings.Contains(res.Err, "bird -p rejected the filter") {
		t.Fatalf("early file preview = %+v", res)
	}
	rec := env.do(t, http.MethodPost, adaptiveFilterNewPath, form)
	if page := rec.Body.String(); rec.Code != http.StatusOK || !strings.Contains(page, "bird -p rejected the filter") || !strings.Contains(page, `value="lab_helper" selected`) {
		t.Fatalf("early file was not refused with the posted rule intact (status %d)", rec.Code)
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("refusal stored a draft: found=%t error=%v", ok, err)
	}
	form.Set("file", late)
	if res := policyEditPreview(t, env, adaptiveFilterNewPath, form); res.Err != "" || !strings.Contains(res.Preview, "lab_helper()") {
		t.Fatalf("later file preview = %+v", res)
	}
}

func TestAdaptiveFilterNewRefusesTheOldFamilyBuilder(t *testing.T) {
	env := policyEnv(t)
	form := url.Values{"policyBuilder": {"1"}, "name": {"old_filter"}, "file": {peerFile(env)},
		"familyV4": {"on"}, "familyV6": {"on"}, "maxAsPathLen": {"64"}}
	rec := postAdaptiveForm(t, env, adaptiveFilterNewPath+"?direction=import", form)
	if rec.Code != http.StatusConflict {
		t.Fatalf("old form returned %d, want reload refusal", rec.Code)
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("old form stored a draft: found=%t error=%v", ok, err)
	}
}
