package web

import (
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const staticAttributeClause = `recursive 2001:db8:ffff::1 {
    # keep the order
    bgp_path.prepend(64497);
    bgp_community.add((64496, 100));
    bgp_large_community.add((64496, 1, 2));
  }`

const staticAttributeBlock = `protocol static tagged6 {
  ipv6;
  route 2001:db8:10::/48 ` + staticAttributeClause + `;
  route 2001:db8:20::/48 recursive 2001:db8:ffff::1 # trailing note
  ;
  route 2001:db8:30::/48 blackhole;
}
`

const staticCommentClause = "recursive 2001:db8:ffff::1 # trailing note"

func staticAttributeEnv(t *testing.T, source string) (*testEnv, string) {
	t.Helper()
	env := localPeerEnv(t)
	writeAdaptiveFile(t, env.confPath, "router id 192.0.2.1;\ninclude \"tagged.conf\";\n")
	writeAdaptiveFile(t, filepath.Join(filepath.Dir(env.confPath), "tagged.conf"), source)
	adoptValidAdaptiveConfig(t, env)
	return env, staticBlockPath(t, env, "tagged6")
}

func staticAttributeForm() url.Values {
	return url.Values{
		"mode": {"fields"}, "name": {"tagged6"}, "family": {"ipv6"},
		"routeSource":              {"0", "1", "2"},
		"prefix":                   {"2001:db8:10::/48", "2001:db8:20::/48", "2001:db8:30::/48"},
		"routeKind":                {"recursive", "source", "blackhole"},
		"routeValue":               {"2001:db8:ffff::1", "", ""},
		"static_rule_0_act_0_kind": {"prepend"}, "static_rule_0_act_0_text": {"64497"}, "static_rule_0_act_0_number": {"1"},
		"static_rule_0_act_1_kind": {"add-standard-community"}, "static_rule_0_act_1_text": {"(64496, 100)"},
		"static_rule_0_act_2_kind": {"add-large-community"}, "static_rule_0_act_2_text": {"(64496, 1, 2)"},
	}
}

func TestAdaptiveStaticRoutesShowActionsAndKeepOtherClausesReadOnly(t *testing.T) {
	env, path := staticAttributeEnv(t, staticAttributeBlock)
	page := html.UnescapeString(env.do(t, "GET", path, nil).Body.String())
	for _, want := range []string{
		`<option value="prepend" selected>`, `<option value="add-standard-community" selected>`, `value="(64496, 1, 2)"`,
		`name="routeKind" value="source"`, "Edit in BIRD block", ">" + staticCommentClause + "</pre>",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("edit page missing %q", want)
		}
	}
	for _, unwanted := range []string{"BIRD clause", `value="2001:db8:ffff::1 #`} {
		if strings.Contains(page, unwanted) {
			t.Errorf("edit page still contains %q", unwanted)
		}
	}
}

func TestAdaptiveStaticAttributeRoutesSurviveUnchangedAndNearbyEdits(t *testing.T) {
	env, path := staticAttributeEnv(t, staticAttributeBlock)
	if bin := os.Getenv("BIRDY_TEST_BIRD_BINARY"); bin != "" {
		env.srv.birdBinary = bin
	}
	form := staticAttributeForm()
	if rec := postAdaptiveForm(t, env, path, form); rec.Code != http.StatusSeeOther || !strings.Contains(flashOf(rec), "did not change") {
		t.Fatalf("unchanged save: %d %s", rec.Code, rec.Body.String())
	}
	assertNoStaticDraft(t, env)
	form["prefix"] = []string{"2001:db8:11::/48", "2001:db8:21::/48", "2001:db8:30::/48"}
	form["routeKind"][0], form["routeValue"][0] = "blackhole", ""
	form.Set("static_rule_0_act_1_text", "64496:200")
	form["routeKind"][2] = "unreachable"
	form.Set("static_rule_2_act_0_kind", "add-standard-community")
	form.Set("static_rule_2_act_0_text", "64496:300")
	assertSeeOther(t, postAdaptiveForm(t, env, path, form), "nearby edit")
	want := strings.NewReplacer("2001:db8:10::/48 recursive 2001:db8:ffff::1", "2001:db8:11::/48 blackhole",
		"2001:db8:20::", "2001:db8:21::", "(64496, 100)", "(64496, 200)",
		"blackhole;", "unreachable { bgp_community.add((64496, 200)); };").Replace(staticAttributeBlock)
	want = strings.Replace(want, "unreachable { bgp_community.add((64496, 200))", "unreachable { bgp_community.add((64496, 300))", 1)
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "tagged.conf", want)
}

func TestAdaptiveStaticRouteActionErrorsNameTheField(t *testing.T) {
	env, path := staticAttributeEnv(t, staticAttributeBlock)
	form := staticAttributeForm()
	form.Set("static_rule_0_act_1_text", "64496:99999")
	form.Set("draftView", shownDraftView(t, env, path))
	page := env.do(t, "POST", path, form).Body.String()
	if !strings.Contains(page, `value="64496:99999" aria-invalid="true"`) || !strings.Contains(page, "Route 1: use numbers from 0 to 65535") {
		t.Error("the invalid community is not marked at its route")
	}
	for name, change := range map[string]func(url.Values){
		"unknown source":      func(f url.Values) { f["routeSource"][1] = "9" },
		"source without text": func(f url.Values) { f["routeSource"][1] = "" },
		"smuggled clause":     func(f url.Values) { f["routeValue"][0] = "2001:db8:ffff::1 { bgp_med = 1; }" },
		"commented target":    func(f url.Values) { f["routeValue"][0] = "2001:db8:ffff::1 # note" },
		"missing sources":     func(f url.Values) { f.Del("routeSource") },
	} {
		form := staticAttributeForm()
		change(form)
		if res := staticBlockPreviewFor(t, env, path, form); res.Err == "" || res.Preview != "" {
			t.Errorf("%s was accepted: %+v", name, res)
		}
	}
	assertNoStaticDraft(t, env)
}

func TestStaticRouteClauseEditsKeepComments(t *testing.T) {
	const a, b, c = "bgp_path.prepend(64497);", "bgp_community.add((64496, 1));", "bgp_med = 10;"
	for _, tc := range []struct {
		name, clause, head string
		lines              []string
		want               string
	}{
		{"add first action", "blackhole", "", []string{a}, "blackhole { " + a + " }"},
		{"add several actions", "blackhole", "", []string{a, b}, "blackhole {\n    " + a + "\n    " + b + "\n  }"},
		{"remove the last action", "blackhole { " + a + " }", "", nil, "blackhole"},
		{"keep a comment without actions", "blackhole {  # Example\n    " + a + "\n  }", "", nil, "blackhole {  # Example\n  }"},
		{"fill a commented block", "blackhole {  # Example\n  }", "", []string{a}, "blackhole {  # Example\n    " + a + "\n  }"},
		{"fill an empty block", "blackhole { }", "", []string{a}, "blackhole { " + a + " }"},
		{"change the target only", "blackhole {  # Example\n    " + a + "\n  }", "prohibit", []string{a}, "prohibit {  # Example\n    " + a + "\n  }"},
		{"append below a comment", "blackhole {\n    " + a + " # why\n  }", "", []string{a, b}, "blackhole {\n    " + a + " # why\n    " + b + "\n  }"},
		{"append on one line", "blackhole { " + a + " }", "", []string{a, b}, "blackhole { " + a + " " + b + " }"},
		{"append after a line comment", "blackhole { " + a + " # why\n  }", "", []string{a, b}, "blackhole { " + a + " # why\n    " + b + "\n  }"},
		{"insert first", "blackhole {\n    # note\n    " + a + "\n  }", "", []string{b, a}, "blackhole {\n    # note\n    " + b + "\n    " + a + "\n  }"},
		{"insert in the middle", "blackhole {\n    " + a + " # one\n    " + c + "\n  }", "", []string{a, b, c}, "blackhole {\n    " + a + " # one\n    " + b + "\n    " + c + "\n  }"},
		{"remove the middle", "blackhole {\n    " + a + "\n    " + b + " # gone\n    " + c + "\n  }", "", []string{a, c}, "blackhole {\n    " + a + "\n    # gone\n    " + c + "\n  }"},
		{"remove two", "blackhole {\n    " + a + "\n    " + b + "\n    " + c + "\n  }", "", []string{a}, "blackhole {\n    " + a + "\n  }"},
		{"remove on one line", "blackhole { " + a + " " + b + " " + c + " }", "", []string{a, c}, "blackhole { " + a + " " + c + " }"},
		{"replace and remove", "blackhole { " + a + " " + b + " }", "", []string{c}, "blackhole { " + c + " }"},
		{"replace and append", "blackhole { " + a + " }", "", []string{b, c}, "blackhole { " + b + " " + c + " }"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clause, ok := readStaticRouteClause(tc.clause)
			if !ok {
				t.Fatal("could not read the clause")
			}
			got, err := clause.with(tc.head, tc.lines)
			if err != nil || got != tc.want {
				t.Fatalf("got %q (%v), want %q", got, err, tc.want)
			}
			if after, ok := readStaticRouteClause(got); !ok || !slices.Equal(after.lines, tc.lines) {
				t.Errorf("the result reads as %q", after.lines)
			}
		})
	}
	metric, ok := readStaticRouteClause("blackhole { igp_metric = 10; }")
	if !ok || !slices.Equal(metric.actions, []chainAction{{Kind: chainActionIGPMetric, Number: 10}}) {
		t.Errorf("IGP metric reads as %+v", metric.actions)
	}
	clause, _ := readStaticRouteClause("blackhole { bgp_med /* keep */ = 10; }")
	if _, err := clause.with("", []string{b}); err == nil {
		t.Error("replacing a statement dropped the comment inside it")
	}
	for _, text := range []string{"blackhole { ospf_metric1 = 10; }", "blackhole { if net.len > 8 then bgp_med = 1; }", "blackhole { accept; }", "blackhole { bgp_med = 1; } } {"} {
		if _, ok := readStaticRouteClause(text); ok {
			t.Errorf("the form cannot represent %q", text)
		}
	}
}
