package web

import (
	"errors"
	"html"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func renderedProjectionBlocks(t *testing.T, v adaptivePolicyBuilderView, form url.Values, callable bool) []adaptiveBuilderBlock {
	t.Helper()
	v.Callable = callable
	form.Set("file", v.File)
	draft, err := v.structuredPolicyDraft(form)
	if err != nil {
		t.Fatalf("render the source form: %v (errs %v)", err, v.Errs)
	}
	var blocks []adaptiveBuilderBlock
	for _, policy := range draft.Policies {
		blocks = append(blocks, adaptiveBuilderBlock{Name: policy.Name, Body: *policy.Body})
	}
	for _, function := range draft.Functions {
		blocks = append(blocks, adaptiveBuilderBlock{Name: function.Name, Body: *function.Body, Callable: true})
	}
	return blocks
}

func TestAdaptivePolicyProjectionRegeneratesEveryRenderedBlock(t *testing.T) {
	v, _ := newAdaptivePolicyBuilderTest(t, configmap.Draft{})
	both := func(pairs ...string) url.Values {
		form := url.Values{"name": {"LAB_RT"}, "familyV4": {"on"}, "familyV6": {"on"}}
		for at := 0; at < len(pairs); at += 2 {
			form.Set(pairs[at], pairs[at+1])
		}
		return form
	}
	cases := []struct {
		name     string
		form     url.Values
		callable bool
	}{
		{"import with every community action and a log-only tag", both(
			"direction", "import", "bogonV4", "DISTRUST_V4", "bogonV6", "SHARED_V6", "matchCommunity", "BLOCKED",
			"addCommunity", "65000:666\n(65547, 900, 1)", "removeCommunity", "BLOCKED\n(65547, 2, 1)",
			"rov", "log", "roa4", "rpki4", "roa6", "rpki6", "rovLogTag", "(65547, 2, 1)", "localASN", "65547",
			"rejectOwnAsn", "on", "acceptOnlyV4", "ALLOW_V4", "acceptOnlyV6", "ALLOW_V6", "clearCommunities", "on"), false},
		{"import with blackhole, windows and a reject-mode ROV", both(
			"direction", "import", "defaultRoute", "accept", "minLenV4", "8", "maxLenV4", "24", "minLenV6", "16",
			"acceptOnlyV4", "ALLOW_V4", "acceptOnlyV6", "ALLOW_V6", "acceptBlackhole", "on", "rov", "reject",
			"roa4", "rpki4", "roa6", "rpki6", "maxAsPathLen", "50", "setLocalPref", "200", "originASSet", "CUSTOMER_AS",
			"bogonASSet", "CUSTOMER_AS", "clearLargeCommunities", "on"), false},
		{"import that drops the default route", both(
			"direction", "import", "defaultRoute", "reject", "maxLenV4", "24", "maxLenV6", "48"), false},
		{"import that takes only the default route", both("direction", "import", "defaultRoute", "only"), false},
		{"export with sets, markers and actions", both(
			"direction", "export", "announceV4", "ALLOW_V4", "announceV6", "ALLOW_V6", "announceDefault", "on",
			"roleTag", "BLOCKED\n(65547, 1, 1)", "matchCommunity", "65000:777", "bogonV4", "DISTRUST_V4",
			"addCommunity", "(65000, 1)", "removeCommunity", "BLOCKED", "clearCommunities", "on"), false},
		{"export of one match community", both("direction", "export", "matchCommunity", "BLOCKED"), false},
		{"export of everything", both("direction", "export", "announceEverything", "on", "addCommunity", "(65000, 1)"), false},
		{"function with a log-only tag", both(
			"direction", "import", "bogonV4", "DISTRUST_V4", "rov", "log", "roa4", "rpki4", "roa6", "rpki6",
			"rovLogTag", "(65547, 2, 1)", "defaultRoute", "accept", "maxLenV4", "24"), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, block := range renderedProjectionBlocks(t, v, tc.form, tc.callable) {
				projection, err := v.projectStructuredPolicyBlock(adaptiveProjectionInput{Block: block, File: v.File})
				if err != nil {
					t.Fatalf("project %s: %v\n%s", block.Name, err, block.Body)
				}
				again := renderedProjectionBlocks(t, v, projection.Form, tc.callable)
				if len(again) != 1 || again[0].Body != block.Body {
					t.Errorf("saving the prefilled form of %s writes %+v, want the body unchanged:\n%s", block.Name, again, block.Body)
				}
			}
		})
	}
}

func TestAdaptivePolicyProjectionPrefillsFieldsAndWeighsEvidence(t *testing.T) {
	v, _ := newAdaptivePolicyBuilderTest(t, configmap.Draft{})
	source := url.Values{
		"direction": {"import"}, "name": {"LAB_IN"}, "familyV4": {"on"}, "bogonV4": {"DISTRUST_V4"},
		"defaultRoute": {"reject"}, "minLenV4": {"8"}, "maxLenV4": {"24"}, "addCommunity": {"65000:666"},
	}
	blocks := renderedProjectionBlocks(t, v, source, false)
	projection, err := v.projectStructuredPolicyBlock(adaptiveProjectionInput{Block: blocks[0], File: v.File})
	if err != nil {
		t.Fatalf("project: %v", err)
	}
	want := url.Values{
		"direction": {"import"}, "name": {"LAB_IN"}, "familyV4": {"on"}, "file": {v.File},
		"bogonV4": {"DISTRUST_V4"}, "defaultRoute": {"reject"}, "minLenV4": {"8"}, "maxLenV4": {"24"},
		"addCommunity": {"(65000, 666)"},
	}
	if !reflect.DeepEqual(projection.Form, want) {
		t.Errorf("Form = %v, want %v", projection.Form, want)
	}
	if projection.Family != "ipv4" || projection.Name != "LAB_IN" ||
		projection.Direction != "import" || projection.AlternativeDirection != "" {
		t.Errorf("projection = %+v, want LAB_IN as an unambiguous ipv4 import", projection)
	}

	ambiguous := adaptiveBuilderBlock{Name: "LAB_OUT_v4", Body: "\tif net ~ DISTRUST_V4 then reject \"bogon prefix\";\n\tbgp_community.empty;\n\taccept;\n"}
	byName, err := v.projectStructuredPolicyBlock(adaptiveProjectionInput{Block: ambiguous})
	if err != nil || byName.Direction != "import" || byName.AlternativeDirection != "export" || byName.Form.Get("clearCommunities") != "on" {
		t.Errorf("name evidence: projection = %+v, err = %v; want an import reading despite the export-like name", byName, err)
	}
	hinted, err := v.projectStructuredPolicyBlock(adaptiveProjectionInput{Block: ambiguous, Direction: "import"})
	if err != nil || hinted.Direction != "import" || hinted.AlternativeDirection != "" || hinted.Form.Get("clearCommunities") != "on" {
		t.Errorf("direction hint: projection = %+v, err = %v; want a binding import reading", hinted, err)
	}

	unsuffixed := adaptiveBuilderBlock{Name: "LAB_IN", Body: ambiguous.Body}
	inferred, err := v.projectStructuredPolicyBlock(adaptiveProjectionInput{Block: unsuffixed, Direction: "import"})
	if err != nil || inferred.Family != "ipv4" {
		t.Errorf("family from the bound bogon set: projection = %+v, err = %v; want ipv4", inferred, err)
	}
}

func TestAdaptivePolicyProjectionKeepsLeadingCommentsIndependentOfFields(t *testing.T) {
	v, _ := newAdaptivePolicyBuilderTest(t, configmap.Draft{})
	block := renderedProjectionBlocks(t, v, url.Values{
		"direction": {"import"}, "name": {"LAB_IN"}, "familyV4": {"on"}, "acceptOnlyV4": {"ALLOW_V4"},
		"acceptBlackhole": {"on"}, "minLenV4": {"8"}, "maxLenV4": {"24"},
	}, false)[0]
	plain, err := v.projectStructuredPolicyBlock(adaptiveProjectionInput{Block: block, File: v.File})
	if err != nil {
		t.Fatalf("project the generated block: %v\n%s", err, block.Body)
	}
	changedForm := make(url.Values, len(plain.Form)+2)
	for name, values := range plain.Form {
		changedForm[name] = append([]string(nil), values...)
	}
	changedForm.Set("editMode", "structured")
	changedForm.Set("policyBuilder", "1")
	changedForm.Set("maxLenV4", "25")
	plainView := adaptivePolicyEditView{adaptivePolicyBuilderView: v, Structured: true, block: block}
	plainView.IsNew = false
	plainView.Name, plainView.Direction, plainView.File = plain.Name, plain.Direction, v.File
	plainView.readBuilderFamilies(changedForm)
	plainBody, err := plainView.readPolicyEdit(changedForm)
	if err != nil || !strings.Contains(plainBody, "net.len > 25") {
		t.Fatalf("save the plain block: body = %q, err = %v", plainBody, err)
	}
	for _, comment := range []string{"# birdy-channel: ipv4 import", "# an ordinary note"} {
		marked := block
		marked.Body = comment + "\n" + block.Body
		got, err := v.projectStructuredPolicyBlock(adaptiveProjectionInput{Block: marked, File: v.File})
		if err != nil {
			t.Fatalf("project %q: %v", comment, err)
		}
		if !reflect.DeepEqual(got.Form, plain.Form) || got.Direction != plain.Direction || got.Family != plain.Family || got.Name != plain.Name {
			t.Errorf("leading comment %q changed the fields: got %+v, want %+v", comment, got, plain)
		}
		if got.Prefix != comment+"\n" {
			t.Errorf("leading comment %q prefix = %q, want it kept verbatim", comment, got.Prefix)
		}
		markedView := plainView
		markedView.block, markedView.blockPrefix = marked, got.Prefix
		markedBody, err := markedView.readPolicyEdit(changedForm)
		if err != nil || markedBody != got.Prefix+plainBody {
			t.Errorf("leading comment %q save = (%q, %v), want the same body beneath the prefix %q", comment, markedBody, err, plainBody)
		}
	}
}

func TestAdaptivePolicyProjectionRefusesWhatItCannotRegenerate(t *testing.T) {
	v, _ := newAdaptivePolicyBuilderTest(t, configmap.Draft{})
	const base = "\tif net ~ DISTRUST_V4 then reject \"bogon prefix\";\n\tbgp_community.add((65000, 666));\n\taccept;\n"
	cases := []struct {
		name  string
		block adaptiveBuilderBlock
		hint  string
		want  string
	}{
		{"a hand-written comment", adaptiveBuilderBlock{Name: "LAB_v4", Body: "\tif net ~ DISTRUST_V4 then reject \"bogon prefix\";\n\t# kept by hand\n\tbgp_community.add((65000, 666));\n\taccept;\n"},
			"", `line 2 "\t# kept by hand"`},
		{"a statement after the verdict", adaptiveBuilderBlock{Name: "LAB_v4", Body: base + "\tbgp_local_pref = 10;\n"},
			"", "a statement follows the final verdict"},
		{"a set the config does not declare", adaptiveBuilderBlock{Name: "LAB_v4", Body: strings.Replace(base, "DISTRUST_V4", "NOPE_V4", 1)},
			"", "The config declares no prefix set called NOPE_V4."},
		{"a family the body does not reveal", adaptiveBuilderBlock{Name: "LAB", Body: "\tbgp_community.empty;\n\taccept;\n"},
			"", "the family cannot be inferred"},
		{"an export function", adaptiveBuilderBlock{Name: "LAB_v4", Callable: true, Body: base},
			"export", "the function builder only builds import rules"},
		{"two match communities", adaptiveBuilderBlock{Name: "LAB_v4", Body: "\tif BLOCKED ~ bgp_community then reject \"matched community BLOCKED\";\n" +
			"\tif (65000, 1) ~ bgp_community then reject \"matched community (65000, 1)\";\n\taccept;\n"},
			"import", "the builder holds one match community"},
		{"two-space indentation, which is no tab of four columns", adaptiveBuilderBlock{Name: "LAB_v4", Body: "  if net ~ DISTRUST_V4 then reject \"bogon prefix\";\n  accept;\n"},
			"", "no builder rule writes this line"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := v.projectStructuredPolicyBlock(adaptiveProjectionInput{Block: tc.block, Direction: tc.hint})
			if !errors.Is(err, errAdaptiveProjectionUnsupported) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want the unsupported refusal containing %q", err, tc.want)
			}
		})
	}
}

func TestGeneratedFilterOpensWithTheTabsOfItsEditor(t *testing.T) {
	for _, tc := range []struct {
		name, mode, tab, gone string
		form                  url.Values
	}{
		{"fits numbered rules", "chain", "rules", "prefixes", url.Values{"direction": {"import"}, "defaultRoute": {"reject"}, "maxLenV6": {"48"}}},
		{"needs the form", "structured", "prefixes", "rules", url.Values{"direction": {"import"}, "maxLenV6": {"48"}, "acceptOnlyV6": {"ALLOW_V6"},
			"acceptBlackhole": {"on"}, "rov": {"reject"}, "roa6": {"rpki6"}, "maxAsPathLen": {"50"}, "originASSet": {"CUSTOMER_AS"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := policyEnv(t)
			writeAdaptiveFile(t, env.confPath, adaptivePolicyBuilderConf)
			source, err := env.srv.readAdaptiveConfig()
			if err != nil {
				t.Fatal(err)
			}
			v := adaptivePolicyBuilderView{}
			populateAdaptivePolicyBuilder(&v, source, configmap.Draft{})
			tc.form.Set("name", "LAB_RT")
			tc.form.Set("familyV6", "on")
			block := renderedProjectionBlocks(t, v, tc.form, false)[0]
			writeAdaptiveFile(t, env.confPath, adaptivePolicyBuilderConf+"filter "+block.Name+" {\n"+block.Body+"\n}\n")
			path := "/policies/" + block.Name + "/edit"
			page := env.do(t, "GET", path, nil).Body.String()
			if !strings.Contains(page, `name="editMode" value="`+tc.mode+`"`) || !strings.Contains(page, `data-section-tab="`+tc.tab+`"`) ||
				strings.Contains(page, `data-section-tab="`+tc.gone+`"`) {
				t.Fatalf("the %s editor does not offer the %s tab alone:\n%s", tc.mode, tc.tab, page)
			}
			if tc.mode != "structured" {
				return
			}
			if !strings.Contains(page, `name="maxLenV6"`) || strings.Contains(page, `name="maxLenV4"`) {
				t.Error("the form offers controls of the family this filter does not have")
			}
			posted := postedFormFields(page)
			if flash := flashOf(postAdaptiveForm(t, env, path, posted)); !strings.Contains(flash, "nothing was saved") {
				t.Errorf("saving the untouched form: flash = %q, want nothing saved", flash)
			}
			posted.Set("maxLenV6", "44")
			assertSeeOther(t, postAdaptiveForm(t, env, path, posted), "stage the edited form")
			if body := *storedDraft(t, env).Changes.Policies[0].Body; !strings.Contains(body, "net.len > 44") {
				t.Errorf("staged body = %s", body)
			}
		})
	}
}

// postedFormFields collects what a browser would submit for the builder page as rendered.
func postedFormFields(page string) url.Values {
	form := url.Values{}
	attr := func(tag, name string) string {
		if m := regexp.MustCompile(` ` + name + `="([^"]*)"`).FindStringSubmatch(tag); m != nil {
			return html.UnescapeString(m[1])
		}
		return ""
	}
	for _, tag := range regexp.MustCompile(`<input[^>]*>`).FindAllString(page, -1) {
		if name := attr(tag, "name"); name != "" && (attr(tag, "type") != "radio" || strings.Contains(tag, " checked")) {
			form.Set(name, attr(tag, "value"))
		}
	}
	for _, m := range regexp.MustCompile(`(?s)(<select[^>]*>)(.*?)</select>`).FindAllStringSubmatch(page, -1) {
		if chosen := regexp.MustCompile(`<option[^>]* selected[^>]*>`).FindString(m[2]); chosen != "" {
			form.Set(attr(m[1], "name"), attr(chosen, "value"))
		}
	}
	for _, m := range regexp.MustCompile(`(?s)(<textarea[^>]*>)(.*?)</textarea>`).FindAllStringSubmatch(page, -1) {
		form.Set(attr(m[1], "name"), html.UnescapeString(m[2]))
	}
	return form
}
