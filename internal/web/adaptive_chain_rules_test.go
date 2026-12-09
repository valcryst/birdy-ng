package web

import (
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The golden bodies the rule format has to keep: what the renderer writes is what the
// reader reads back.
const (
	chainRulesImportBody = `# birdy-chain: ipv4 import
if (is_v4_rpki_invalid()) then reject;
if (is_ownas_net4()) then reject;
if (bgp_path.len > 64) then reject;
bgp_community.add((65000, 300));
accept;`

	chainRulesExportBody = `# birdy-chain: ipv4 export
if (ok_v4()) then {
  bgp_community.add((65000, 300));
  bgp_path.prepend(65000);
  bgp_path.prepend(65000);
  accept;
}
reject;`
)

func chainRulesImportSpec() chainSpec {
	return chainSpec{
		Rules: []chainRule{
			{Match: chainMatchAll, Decision: chainReject, Conditions: []chainCondition{{Kind: chainConditionFunction, Text: "is_v4_rpki_invalid"}}},
			{Match: chainMatchAll, Decision: chainReject, Conditions: []chainCondition{{Kind: chainConditionFunction, Text: "is_ownas_net4"}}},
			{Match: chainMatchAll, Decision: chainReject, Conditions: []chainCondition{{Kind: chainConditionPathLength, Op: ">", Text: "64"}}},
		},
		Default: chainDefault{Decision: chainAccept, Actions: []chainAction{{Kind: chainActionAddCommunity, Text: "(65000, 300)"}}},
	}
}

func chainRulesExportSpec() chainSpec {
	return chainSpec{
		Rules: []chainRule{{
			Match:      chainMatchAll,
			Decision:   chainAccept,
			Conditions: []chainCondition{{Kind: chainConditionFunction, Text: "ok_v4"}},
			Actions: []chainAction{
				{Kind: chainActionAddCommunity, Text: "(65000, 300)"},
				{Kind: chainActionPrepend, Text: "65000", Number: 2},
			},
		}},
		Default: chainDefault{Decision: chainReject},
	}
}

// chainSpecText spells a spec as one line per rule, so a test names the rules it
// expects instead of comparing structs field by field.
func chainSpecText(spec chainSpec) string {
	var lines []string
	for _, rule := range spec.Rules {
		line := string(rule.Match) + "/" + string(rule.Decision)
		for _, condition := range rule.Conditions {
			text := string(condition.Kind) + ":" + condition.Text
			if condition.Kind == chainConditionPrefixLength || condition.Kind == chainConditionPathLength {
				text = string(condition.Kind) + ":" + condition.Op + " " + condition.Text
			}
			if condition.Kind == chainConditionSource {
				text = "source:" + strings.Join(condition.Sources, ", ")
			}
			if condition.Not {
				text = "!" + text
			}
			line += " [" + text + "]"
		}
		for _, action := range rule.Actions {
			line += " -> " + chainActionText(action)
		}
		lines = append(lines, line)
	}
	last := "default/" + string(spec.Default.Decision)
	for _, action := range spec.Default.Actions {
		last += " -> " + chainActionText(action)
	}
	return strings.Join(append(lines, last), "\n")
}

func chainActionText(action chainAction) string {
	switch action.Kind {
	case chainActionPrepend:
		return "prepend " + action.Text + "x" + strconv.FormatInt(action.Number, 10)
	case chainActionAddCommunity:
		return "add " + action.Text
	}
	return string(action.Kind)
}

func chainRulesReader(t *testing.T) peerChainReader {
	t.Helper()
	catalog, entry := bgpTemplateBuilderCatalog(t)
	return peerChainReader{catalog: catalog, localAS: "OWNAS", file: entry}
}

func TestChainRulesRenderCanonicalBody(t *testing.T) {
	reader := chainRulesReader(t)
	cases := []struct {
		name      string
		direction string
		spec      chainSpec
		want      string
	}{
		{"an import list with a default that acts", "import", chainRulesImportSpec(), chainRulesImportBody},
		{"an export block and a rejecting default", "export", chainRulesExportSpec(), chainRulesExportBody},
		{"not and any", "import", chainSpec{
			Rules: []chainRule{{Match: chainMatchAny, Decision: chainReject, Conditions: []chainCondition{
				{Kind: chainConditionFunction, Text: "ok_v4", Not: true},
				{Kind: chainConditionPathLength, Op: ">", Text: "64"},
			}}},
			Default: chainDefault{Decision: chainReject},
		}, "# birdy-chain: ipv4 import\nif !(ok_v4()) || (bgp_path.len > 64) then reject;\nreject;"},
		{"a chain without rules", "export", chainSpec{Default: chainDefault{Decision: chainAccept}}, "# birdy-chain: ipv4 export\naccept;"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			body, ok := reader.chainBody("ipv4", test.direction, bgpTemplateDirection{Mode: directionModeChain, Rules: test.spec}, map[string]string{})
			if !ok {
				t.Fatalf("the rules render no body")
			}
			if body != test.want {
				t.Fatalf("body =\n%s\nwant\n%s", body, test.want)
			}
		})
	}
}

func TestChainRulesReadBack(t *testing.T) {
	reader := chainRulesReader(t)
	cases := []struct {
		name      string
		direction string
		want      chainSpec
		body      string
	}{
		{"a rejecting import list", "import", chainRulesImportSpec(), chainRulesImportBody},
		{"an exporting block", "export", chainRulesExportSpec(), chainRulesExportBody},
		{"one condition that matches any of two", "import", chainSpec{
			Rules: []chainRule{{Match: chainMatchAny, Decision: chainReject, Conditions: []chainCondition{
				{Kind: chainConditionFunction, Text: "ok_v4", Not: true},
				{Kind: chainConditionPathLength, Op: ">", Text: "64"},
			}}},
			Default: chainDefault{Decision: chainReject},
		}, "# birdy-chain: ipv4 import\nif !(ok_v4()) || (bgp_path.len > 64) then reject;\nreject;"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			read, ok := reader.chainSpec(test.body, "ipv4", test.direction)
			if !ok {
				t.Fatalf("the body reads as no chain")
			}
			if got := chainSpecText(read.Rules); got != chainSpecText(test.want) {
				t.Errorf("rules =\n%s\nwant\n%s", got, chainSpecText(test.want))
			}
			again, ok := reader.chainBody("ipv4", test.direction, read, map[string]string{})
			if !ok || again != test.body {
				t.Errorf("the read rules render\n%s\nwant\n%s", again, test.body)
			}
		})
	}
}

func TestChainRulesRefuseInvalidSpec(t *testing.T) {
	reader := chainRulesReader(t)
	rule := func(decision chainRuleDecision, conditions ...chainCondition) chainRule {
		return chainRule{Match: chainMatchAll, Decision: decision, Conditions: conditions}
	}
	expression := func(text string) chainCondition {
		return chainCondition{Kind: chainConditionExpression, Text: text}
	}
	cases := []struct {
		name      string
		direction string
		spec      chainSpec
		want      string
	}{
		{"a reject rule with actions", "import", chainSpec{
			Rules: []chainRule{{
				Match: chainMatchAll, Decision: chainReject,
				Conditions: []chainCondition{expression("true")},
				Actions:    []chainAction{{Kind: chainActionClearCommunity}},
			}},
			Default: chainDefault{Decision: chainAccept},
		}, "Rule 1: a reject rule takes no actions."},
		{"a rejecting default with actions", "import", chainSpec{
			Default: chainDefault{Decision: chainReject, Actions: []chainAction{{Kind: chainActionClearCommunity}}},
		}, "Default: a reject default takes no actions."},
		{"a rule without a condition", "import", chainSpec{
			Rules:   []chainRule{rule(chainAccept)},
			Default: chainDefault{Decision: chainReject},
		}, "Rule 1: a rule needs at least one condition."},
		{"a function the config does not declare", "import", chainSpec{
			Rules:   []chainRule{rule(chainReject, chainCondition{Kind: chainConditionFunction, Text: "nope"})},
			Default: chainDefault{Decision: chainAccept},
		}, "nope is not a function declared once with no parameters and a bool result"},
		{"an expression with a statement", "import", chainSpec{
			Rules:   []chainRule{rule(chainReject, expression("true; accept"))},
			Default: chainDefault{Decision: chainAccept},
		}, "the expression must be one condition, without ;."},
		{"an expression with a comment", "import", chainSpec{
			Rules:   []chainRule{rule(chainReject, expression("true # )"))},
			Default: chainDefault{Decision: chainAccept},
		}, "the expression must not contain a comment."},
		{"an expression with an unpaired parenthesis", "import", chainSpec{
			Rules:   []chainRule{rule(chainReject, expression("(true"))},
			Default: chainDefault{Decision: chainAccept},
		}, "the parentheses, brackets or braces of the expression do not match."},
		{"a prepend on the receiving side", "import", chainSpec{
			Rules: []chainRule{{
				Match: chainMatchAll, Decision: chainAccept,
				Conditions: []chainCondition{expression("true")},
				Actions:    []chainAction{{Kind: chainActionPrepend, Text: "65000", Number: 1}},
			}},
			Default: chainDefault{Decision: chainReject},
		}, "Rule 1, action 1: prepending applies to what we announce."},
		{"a scalar action stated twice", "import", chainSpec{
			Rules: []chainRule{{
				Match: chainMatchAll, Decision: chainAccept,
				Conditions: []chainCondition{expression("true")},
				Actions:    []chainAction{{Kind: chainActionClearCommunity}, {Kind: chainActionClearCommunity}},
			}},
			Default: chainDefault{Decision: chainAccept},
		}, "Rule 1, action 2: this action stands at most once in a rule."},
		{"a copy count past the size limit", "export", chainSpec{
			Rules: []chainRule{{
				Match: chainMatchAll, Decision: chainAccept,
				Conditions: []chainCondition{expression("true")},
				Actions:    []chainAction{{Kind: chainActionPrepend, Text: "65000", Number: 4294967295}},
			}},
			Default: chainDefault{Decision: chainReject},
		}, "The generated prepend statements exceed the config editor’s size limit."},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			errs := map[string]string{}
			if _, ok := reader.chainBody("ipv4", test.direction, bgpTemplateDirection{Mode: directionModeChain, Rules: test.spec}, errs); ok {
				t.Fatalf("the rules rendered, want a refusal")
			}
			if got := errs["ipv4_"+test.direction+"_chain_box"]; !strings.Contains(got, test.want) {
				t.Errorf("refusal = %q, want it to name %q", got, test.want)
			}
		})
	}
}

func TestChainRuleActions(t *testing.T) {
	reader := chainRulesReader(t)
	for _, tc := range []struct {
		direction, kind, input, line string
		want                         chainAction
	}{
		{"import", "delete-community", "65000:300", "bgp_community.delete((65000, 300));", chainAction{Kind: "delete-community", Text: "(65000, 300)"}},
		{"export", "delete-community", "EDGE_TAG", "bgp_large_community.delete(EDGE_TAG);", chainAction{Kind: "delete-community", Text: "EDGE_TAG"}},
		{"import", "local-pref", "4294967295", "bgp_local_pref = 4294967295;", chainAction{Kind: "local-pref", Number: 4294967295}},
		{"import", "preference", "0", "preference = 0;", chainAction{Kind: "preference", Number: 0}},
		{"export", "med", "0", "bgp_med = 0;", chainAction{Kind: "med", Number: 0}},
	} {
		t.Run(tc.direction+"/"+tc.kind, func(t *testing.T) {
			prefix := "ipv4_" + tc.direction
			form := chainForm(prefix+"_default_action", "accept", prefix+"_default_act_0_kind", tc.kind,
				prefix+"_default_act_0_text", tc.input, prefix+"_default_act_0_number", tc.input)
			spec := parseChainFields(form, prefix)
			problems := map[string]string{}
			body, ok := reader.chainBody("ipv4", tc.direction, bgpTemplateDirection{Mode: directionModeChain, Rules: spec}, problems)
			if want := "# birdy-chain: ipv4 " + tc.direction + "\n" + tc.line + "\naccept;"; !ok || body != want {
				t.Fatalf("body = %q, want %q; problems = %v", body, want, problems)
			}
			read, ok := reader.chainSpec(body, "ipv4", tc.direction)
			if got := read.Rules.Default.Actions; !ok || !slices.Equal(got, []chainAction{tc.want}) {
				t.Errorf("read actions = %+v, want %+v; editable = %v", got, tc.want, ok)
			}
		})
	}
}

func TestChainRuleActionOrder(t *testing.T) {
	reader := chainRulesReader(t)
	const canonical = "# birdy-chain: ipv4 import\nbgp_community.delete((65000, 300));\nbgp_local_pref = 1000;\npreference = 100;\naccept;"
	const reversed = "# birdy-chain: ipv4 import\nbgp_community.delete((65000, 300));\npreference = 100;\nbgp_local_pref = 1000;\naccept;"
	if _, ok := reader.chainSpec(canonical, "ipv4", "import"); !ok {
		t.Fatal("the canonical filter should remain editable")
	}
	if _, ok := reader.chainSpec(reversed, "ipv4", "import"); ok {
		t.Error("the reader made a noncanonical filter editable")
	}
}

func TestChainRulesStayReadOnlyWhenUnrecognized(t *testing.T) {
	reader := chainRulesReader(t)
	for _, test := range []struct {
		name string
		body string
	}{
		{"a condition without its own parentheses", "# birdy-chain: ipv4 import\nif bgp_path.len > 10 then reject;\naccept;"},
		{"no marker", "# our import\nif (ok_v4()) then reject;\naccept;"},
		{"two connectors", "# birdy-chain: ipv4 import\nif (ok_v4()) && (ok_v4()) || (ok_v4()) then reject;\naccept;"},
		{"an add before the clear", "# birdy-chain: ipv4 import\nbgp_community.add((65000, 300));\nbgp_community.empty;\naccept;"},
		{"a clear stated twice", "# birdy-chain: ipv4 import\nbgp_community.empty;\nbgp_community.empty;\naccept;"},
		{"the shape the old editor wrote", "# birdy-chain: ipv4 import\nif !ok_v4() then reject;\nbgp_large_community.add(EDGE_TAG);\naccept;"},
	} {
		if spec, ok := reader.chainSpec(test.body, "ipv4", "import"); ok {
			t.Errorf("%s read back as\n%s", test.name, chainSpecText(spec.Rules))
		}
	}

	t.Run("a body the old editor wrote stages nothing", func(t *testing.T) {
		env := localPeerEnv(t)
		writeAdaptiveFile(t, peerFile(env), strings.Replace(adaptivePeerConfRules,
			"      # birdy-chain: ipv4 import\n      if (ok_v4()) then reject;",
			"      # birdy-chain: ipv4 import\n      if !ok_v4() then reject;", 1))
		adoptValidAdaptiveConfig(t, env)
		page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
		if !strings.Contains(page, "is not what the rules would write") {
			t.Errorf("the form should say the body stays read-only")
		}
		rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
			"neighbor":                       {"10.77.3.3"},
			"ipv4_import":                    {"chain"},
			"ipv4_import_rule_0_action":      {"accept"},
			"ipv4_import_rule_0_cond_0_kind": {"expression"},
			"ipv4_import_rule_0_cond_0_text": {"true"},
			"ipv4_import_default_action":     {"accept"},
		})
		if !strings.Contains(flashOf(rec), "changed nothing") {
			t.Errorf("flash = %q, want the untouched page to stage nothing", flashOf(rec))
		}
		if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
			t.Fatalf("a read-only chain left a draft: ok=%v err=%v", ok, err)
		}
	})
}

// chainRulesPeerConfig carries both directions the fixtures below post against: an
// import block with an action and an export rule without one.
const chainRulesPeerConfig = `function ok_v4() -> bool { return true; }

protocol bgp AS702_SR3_V4 {
  local as 65547;
  neighbor 10.77.3.3 as 702;
  ipv4 {
    import filter {
      # birdy-chain: ipv4 import
      if (ok_v4()) then {
        bgp_community.add((65000, 300));
        accept;
      }
      reject;
    };
    export filter {
      # birdy-chain: ipv4 export
      if (ok_v4()) then accept;
      reject;
    };
  };
}
`

const chainRulesCanonicalImportBody = `# birdy-chain: ipv4 import
if (ok_v4()) then {
  bgp_community.add((65000, 300));
  accept;
}
reject;`

func TestChainRulesPrependBudgetCoversTheWholeDirection(t *testing.T) {
	reader := chainRulesReader(t)
	prependRule := func(as string, count int64) chainRule {
		return chainRule{
			Match:      chainMatchAll,
			Decision:   chainAccept,
			Conditions: []chainCondition{{Kind: chainConditionExpression, Text: "true"}},
			Actions:    []chainAction{{Kind: chainActionPrepend, Text: as, Number: count}},
		}
	}
	prependDefault := func(as string, count int64) chainDefault {
		return chainDefault{Decision: chainAccept, Actions: []chainAction{{Kind: chainActionPrepend, Text: as, Number: count}}}
	}
	// "bgp_path.prepend(6500);" takes 32 bytes with the rule-block indent and its
	// newline, so 2048 copies sit exactly on maxRawConfig and 2049 pass it.
	cases := []struct {
		name      string
		spec      chainSpec
		wantOK    bool
		want      string
		wantLines int
	}{
		{
			name:      "a rule exactly at the byte budget",
			spec:      chainSpec{Rules: []chainRule{prependRule("6500", 2048)}, Default: chainDefault{Decision: chainReject}},
			wantOK:    true,
			wantLines: 2048,
		},
		{
			name: "a rule one line over the byte budget",
			spec: chainSpec{Rules: []chainRule{prependRule("6500", 2049)}, Default: chainDefault{Decision: chainReject}},
			want: "The generated prepend statements exceed the config editor’s size limit.",
		},
		{
			name: "two counts that only together exceed the budget",
			spec: chainSpec{Rules: []chainRule{prependRule("6500", 1025)}, Default: prependDefault("645000", 1025)},
			want: "The generated prepend statements exceed the config editor’s size limit.",
		},
		{
			name: "a count past the uint32 bound",
			spec: chainSpec{Rules: []chainRule{prependRule("6500", math.MaxUint32+1)}, Default: chainDefault{Decision: chainReject}},
			want: "enter a number between 0 and 4294967295.",
		},
		{
			name: "the largest int64 count",
			spec: chainSpec{Rules: []chainRule{prependRule("6500", math.MaxInt64)}, Default: chainDefault{Decision: chainReject}},
			want: "enter a number between 0 and 4294967295.",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			errs := map[string]string{}
			body, ok := reader.chainBody("ipv4", "export", bgpTemplateDirection{Mode: directionModeChain, Rules: test.spec}, errs)
			if ok != test.wantOK {
				t.Fatalf("chainBody ok = %v, want %v (errors %v)", ok, test.wantOK, errs)
			}
			if test.wantOK {
				if got := strings.Count(body, "bgp_path.prepend(6500);"); got != test.wantLines {
					t.Errorf("prepend lines = %d, want %d", got, test.wantLines)
				}
				return
			}
			if got := errs["ipv4_export_chain_box"]; !strings.Contains(got, test.want) {
				t.Errorf("refusal = %q, want it to name %q", got, test.want)
			}
		})
	}
}

func TestChainRulesZeroCopyPrependReadsAsNoAction(t *testing.T) {
	reader := chainRulesReader(t)
	spec := chainSpec{
		Rules: []chainRule{{
			Match:      chainMatchAll,
			Decision:   chainAccept,
			Conditions: []chainCondition{{Kind: chainConditionExpression, Text: "true"}},
			Actions:    []chainAction{{Kind: chainActionPrepend, Text: "65000", Number: 0}},
		}},
		Default: chainDefault{Decision: chainReject},
	}
	const want = "# birdy-chain: ipv4 export\nif (true) then accept;\nreject;"
	body, ok := reader.chainBody("ipv4", "export", bgpTemplateDirection{Mode: directionModeChain, Rules: spec}, map[string]string{})
	if !ok {
		t.Fatalf("the zero-copy rule renders no body")
	}
	if body != want {
		t.Fatalf("body = %q, want %q", body, want)
	}
	read, ok := reader.chainSpec(body, "ipv4", "export")
	if !ok {
		t.Fatalf("the zero-copy body reads as no chain")
	}
	if got := chainSpecText(read.Rules); got != "all/accept [expression:true]\ndefault/reject" {
		t.Errorf("rules = %q, want the action folded away", got)
	}
}

func TestChainRulesZeroCopyPrependStagesNothing(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), chainRulesPeerConfig)
	adoptValidAdaptiveConfig(t, env)
	rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
		"neighbor":                        {"10.77.3.3"},
		"ipv4_export":                     {"chain"},
		"ipv4_export_rule_0_action":       {"accept"},
		"ipv4_export_rule_0_match":        {"all"},
		"ipv4_export_rule_0_cond_0_kind":  {"function"},
		"ipv4_export_rule_0_cond_0_text":  {"ok_v4"},
		"ipv4_export_rule_0_act_0_kind":   {"prepend"},
		"ipv4_export_rule_0_act_0_text":   {"65000"},
		"ipv4_export_rule_0_act_0_number": {"0"},
		"ipv4_export_default_action":      {"reject"},
	})
	if !strings.Contains(flashOf(rec), "changed nothing") {
		t.Errorf("flash = %q, want a zero-copy prepend to stage nothing", flashOf(rec))
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Fatalf("a zero-copy prepend left a draft: ok=%v err=%v", ok, err)
	}
}

func TestChainRulesReadQuotedAndNestedExpressions(t *testing.T) {
	reader := chainRulesReader(t)
	for _, expression := range []string{
		`"a then b" = "a then b"`,
		`")" = ")"`,
		`"(" = "("`,
		`(true && false) || true`,
	} {
		t.Run(expression, func(t *testing.T) {
			spec := chainSpec{
				Rules: []chainRule{{
					Match:      chainMatchAll,
					Decision:   chainReject,
					Conditions: []chainCondition{{Kind: chainConditionExpression, Text: expression}},
				}},
				Default: chainDefault{Decision: chainReject},
			}
			body, ok := reader.chainBody("ipv4", "import", bgpTemplateDirection{Mode: directionModeChain, Rules: spec}, map[string]string{})
			if !ok {
				t.Fatalf("the expression renders no body")
			}
			read, ok := reader.chainSpec(body, "ipv4", "import")
			if !ok {
				t.Fatalf("body %q reads as no chain", body)
			}
			if got := chainSpecText(read.Rules); got != "all/reject [expression:"+expression+"]\ndefault/reject" {
				t.Errorf("rules = %q, want the expression kept", got)
			}
		})
	}
	t.Run("a mismatched delimiter stays read-only", func(t *testing.T) {
		body := "# birdy-chain: ipv4 import\nif ([true)) then reject;\nreject;"
		if spec, ok := reader.chainSpec(body, "ipv4", "import"); ok {
			t.Errorf("the mismatched body read back as\n%s", chainSpecText(spec.Rules))
		}
	})
}

func TestChainRulesKeepTheInternalsOfABody(t *testing.T) {
	reader := chainRulesReader(t)
	for _, test := range []struct {
		name string
		body string
	}{
		{"an internal blank line", strings.Replace(chainRulesCanonicalImportBody, "\n  accept;", "\n\n  accept;", 1)},
		{"a rule-block line at the wrong indentation", strings.Replace(chainRulesCanonicalImportBody, "\n  bgp_community", "\n    bgp_community", 1)},
	} {
		t.Run(test.name, func(t *testing.T) {
			if spec, ok := reader.chainSpec(test.body, "ipv4", "import"); ok {
				t.Errorf("the noncanonical body read back as\n%s", chainSpecText(spec.Rules))
			}
		})
	}

	t.Run("a canonical body in the file stays editable", func(t *testing.T) {
		env := localPeerEnv(t)
		writeAdaptiveFile(t, peerFile(env), chainRulesPeerConfig)
		adoptValidAdaptiveConfig(t, env)
		page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
		if strings.Contains(page, "is not what the rules would write") {
			t.Errorf("the canonical body should stay editable")
		}
		for _, want := range []string{`data-rules-prefix="ipv4_import"`, `value="ok_v4" selected`, `value="(65000, 300)"`} {
			if !strings.Contains(page, want) {
				t.Errorf("the editable form should show %q", want)
			}
		}
		rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
			"neighbor":                       {"10.77.3.3"},
			"ipv4_import":                    {"chain"},
			"ipv4_import_rule_0_action":      {"accept"},
			"ipv4_import_rule_0_match":       {"all"},
			"ipv4_import_rule_0_cond_0_kind": {"function"},
			"ipv4_import_rule_0_cond_0_text": {"ok_v4"},
			"ipv4_import_rule_0_act_0_kind":  {"add-community"},
			"ipv4_import_rule_0_act_0_text":  {"(65000, 300)"},
			"ipv4_import_default_action":     {"reject"},
		})
		if !strings.Contains(flashOf(rec), "changed nothing") {
			t.Errorf("flash = %q, want the untouched canonical body to stage nothing", flashOf(rec))
		}
	})

	t.Run("a noncanonical body in the file stays read-only and stages nothing", func(t *testing.T) {
		env := localPeerEnv(t)
		writeAdaptiveFile(t, peerFile(env), strings.Replace(chainRulesPeerConfig,
			"\n        bgp_community.add((65000, 300));", "\n          bgp_community.add((65000, 300));", 1))
		adoptValidAdaptiveConfig(t, env)
		page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()
		if !strings.Contains(page, "is not what the rules would write") {
			t.Errorf("the form should say the noncanonical body stays read-only")
		}
		rec := postAdaptiveForm(t, env, "/peers/AS702_SR3_V4/edit", url.Values{
			"neighbor":                       {"10.77.3.3"},
			"ipv4_import":                    {"chain"},
			"ipv4_import_rule_0_action":      {"accept"},
			"ipv4_import_rule_0_cond_0_kind": {"function"},
			"ipv4_import_rule_0_cond_0_text": {"ok_v4"},
			"ipv4_import_default_action":     {"reject"},
		})
		if !strings.Contains(flashOf(rec), "changed nothing") {
			t.Errorf("flash = %q, want the noncanonical body to stage nothing", flashOf(rec))
		}
		if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
			t.Fatalf("a noncanonical chain left a draft: ok=%v err=%v", ok, err)
		}
	})
}

func TestChainRulesPagesPostTheRuleFieldNames(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfRules)
	adoptValidAdaptiveConfig(t, env)
	pages := map[string]string{
		"peer edit":    env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String(),
		"template new": env.do(t, "GET", "/peers/templates/new", nil).Body.String(),
		"peer new":     env.do(t, "GET", "/peers/new", nil).Body.String(),
	}
	for name, page := range pages {
		for _, want := range []string{
			`data-rules-prefix="ipv4_import"`,
			`name="ipv4_import_rule_0_action"`,
			`name="ipv4_import_rule_0_cond_0_kind"`,
			`name="ipv4_import_rule_0_cond_0_not"`,
			`name="ipv4_import_rule_0_cond_0_op"`,
			`<option value="prefix-set">Prefix set</option>`,
			`<option value="prefix-length">Prefix length</option>`,
			`<option value="path-length">AS path length</option>`,
			`name="ipv4_import_rule_0_cond_0_text"`,
			`name="ipv4_import_default_action"`,
			`name="ipv4_import_rule_0_act_0_kind"`,
			`data-rule-template="rule"`,
			`data-rule-template="condition"`,
			`data-rule-template="action"`,
			`data-rule-command="add-rule"`,
			`data-default-rule`,
		} {
			if !strings.Contains(page, want) {
				t.Errorf("%s lacks %q", name, want)
			}
		}
		for _, unwanted := range []string{
			`name="ipv4_import_chain"`, `_chain_expr`, `name="ipv4_import_tags"`,
			`name="ipv4_import_prepend"`, `name="ipv4_import_prepend_as"`,
			`name="ipv4_import_clear_communities"`, `name="ipv4_import_clear_large_communities"`,
		} {
			if strings.Contains(page, unwanted) {
				t.Errorf("%s still posts the old field %q", name, unwanted)
			}
		}
	}
	for name, page := range pages {
		t.Run(name, func(t *testing.T) { assertChainActionChoices(t, page) })
	}
	if got := pages["peer edit"]; !strings.Contains(got, `name="ipv4_import_default_act_0_text"`) {
		t.Error("the peer page should show the default's action fields")
	}
}

func assertChainActionChoices(t *testing.T, page string) {
	t.Helper()
	for _, tc := range []struct {
		direction    string
		want, absent []string
	}{
		{"import", []string{"add-community", "delete-community", "clear-community", "clear-large-community", "local-pref", "preference"}, []string{"med", "prepend"}},
		{"export", []string{"add-community", "delete-community", "clear-community", "clear-large-community", "med", "prepend"}, []string{"local-pref", "preference"}},
	} {
		_, panel, found := strings.Cut(page, `data-rules-prefix="ipv4_`+tc.direction+`"`)
		_, action, hasAction := strings.Cut(panel, `<template data-rule-template="action">`)
		if !found || !hasAction {
			t.Fatalf("no action row template in %s", tc.direction)
		}
		action, _, _ = strings.Cut(action, "</template>")
		for _, value := range tc.want {
			if !strings.Contains(action, `<option value="`+value+`"`) {
				t.Errorf("%s action menu lacks %s", tc.direction, value)
			}
		}
		for _, value := range tc.absent {
			if strings.Contains(action, `<option value="`+value+`"`) {
				t.Errorf("%s action menu offers %s", tc.direction, value)
			}
		}
		if !strings.Contains(action, `name="ipv4_`+tc.direction+`_rule_0_act_0_number"`) {
			t.Errorf("%s action template lacks the numeric input", tc.direction)
		}
	}
}
