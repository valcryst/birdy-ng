package web

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

const ruleEditCommentedBody = `	# keep own space out
	if net = 192.0.2.0/24 || is_ownas_net6() then reject; /* trailing note */
	# local pref for the rest
	if is_v6_rpki_invalid() then reject; else bgp_local_pref = 200;
	accept;`

func ruleEditValues(t *testing.T, block adaptiveBuilderBlock, overrides map[string]string) url.Values {
	t.Helper()
	edit, err := newAdaptivePolicyRuleEdit(block)
	if err != nil {
		t.Fatalf("newAdaptivePolicyRuleEdit(%s) = %v", block.Name, err)
	}
	form := url.Values{adaptivePolicyRuleDigestKey: {edit.Digest}}
	for _, field := range edit.Fields() {
		form.Set(field.Key, field.Value)
	}
	for key, value := range overrides {
		form.Set(key, value)
	}
	return form
}

func TestAdaptivePolicyRuleEditSplitsScreenshotBodies(t *testing.T) {
	tests := []struct {
		name string
		body string
		want []string
	}{
		{
			name: "if with condition and reject",
			body: "\tif net = 198.51.100.0/24 || is_ownas_net6() then reject;",
			want: []string{"condition:net = 198.51.100.0/24 || is_ownas_net6()", "statement:reject"},
		},
		{
			name: "if then reject else assignment",
			body: "\tif is_v6_rpki_invalid() then reject; else bgp_local_pref = 200;",
			want: []string{"condition:is_v6_rpki_invalid()", "statement:reject", "statement:bgp_local_pref = 200"},
		},
		{
			name: "if returns true then return false",
			body: "\tif net = 198.51.100.0/24 then return true;\n\treturn false;",
			want: []string{"condition:net = 198.51.100.0/24", "return:true", "return:false"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			edit, err := newAdaptivePolicyRuleEdit(adaptiveBuilderBlock{Name: "f", Body: tt.body})
			if err != nil {
				t.Fatalf("newAdaptivePolicyRuleEdit() = %v", err)
			}
			var got []string
			for _, field := range edit.Fields() {
				got = append(got, string(field.Kind)+":"+field.Value)
			}
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("fields = %q, want %q", got, tt.want)
			}
			if edit.Body() != tt.body {
				t.Errorf("Body() = %q, want the stored body %q", edit.Body(), tt.body)
			}
		})
	}
}

func TestAdaptivePolicyRuleEditKeepsCommentsSignatureAndKeywordsVerbatim(t *testing.T) {
	block := adaptiveBuilderBlock{
		Name: "is_bogon", Callable: true, Signature: "(prefix p) -> bool", Body: ruleEditCommentedBody,
	}
	edit, err := newAdaptivePolicyRuleEdit(block)
	if err != nil {
		t.Fatalf("newAdaptivePolicyRuleEdit() = %v", err)
	}
	if edit.Signature != "(prefix p) -> bool" {
		t.Errorf("Signature = %q, want the stored signature", edit.Signature)
	}
	form := ruleEditValues(t, block, map[string]string{
		"ruleField0": "net = 203.0.113.0/24 ||\r\nis_ownas_net6()",
		"ruleField4": "bgp_local_pref = 300",
	})
	_, body, err := edit.applyPostedValues(form)
	if err != nil {
		t.Fatalf("applyPostedValues() = %v", err)
	}
	want := strings.NewReplacer("192.0.2.0/24 || is_ownas_net6()", "203.0.113.0/24 ||\nis_ownas_net6()", "bgp_local_pref = 200", "bgp_local_pref = 300").Replace(ruleEditCommentedBody)
	if body != want {
		t.Errorf("body = %q, want %q", body, want)
	}
}

func TestAdaptivePolicyRuleEditUnchangedFormReproducesBodyBytes(t *testing.T) {
	block := adaptiveBuilderBlock{Name: "f", Body: ruleEditCommentedBody + "\n"}
	edit, err := newAdaptivePolicyRuleEdit(block)
	if err != nil {
		t.Fatalf("newAdaptivePolicyRuleEdit() = %v", err)
	}
	_, body, err := edit.applyPostedValues(ruleEditValues(t, block, nil))
	if err != nil {
		t.Fatalf("applyPostedValues() = %v", err)
	}
	if body != block.Body {
		t.Errorf("body = %q, want the stored body unchanged", body)
	}
}

func TestAdaptivePolicyRuleEditSplitsNestedBranchesAndCase(t *testing.T) {
	body := "\tif a then {\n\t\tif b then return 1; else return 2;\n\t} else if c then reject \"why\";\n\tcase net.type {\n\t\tNET_IP4: accept;\n\t}"
	edit, err := newAdaptivePolicyRuleEdit(adaptiveBuilderBlock{Name: "f", Body: body})
	if err != nil {
		t.Fatalf("newAdaptivePolicyRuleEdit() = %v", err)
	}
	var got []string
	for _, field := range edit.Fields() {
		got = append(got, field.Branch+":"+string(field.Kind)+":"+field.Value)
	}
	want := []string{
		":condition:a", "then:condition:b", "then:return:1", "else:return:2",
		"else:condition:c", "then:statement:reject \"why\"", ":statement:case net.type {\n\t\tNET_IP4: accept;\n\t}",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("fields = %q, want %q", got, want)
	}
}

func TestAdaptivePolicyRuleEditRefusals(t *testing.T) {
	block := adaptiveBuilderBlock{Name: "f", Body: "\tif net = 192.0.2.0/24 then reject;\n\treturn true;"}
	tests := []struct {
		name      string
		overrides map[string]string
		digest    *string
		wantErr   error
		wantField string
	}{
		{name: "empty condition", overrides: map[string]string{"ruleField0": "  "}, wantErr: errAdaptivePolicyRuleInvalid, wantField: "ruleField0"},
		{name: "condition swallows the then keyword", overrides: map[string]string{"ruleField0": "net = 192.0.2.0/24 # x"}, wantErr: errAdaptivePolicyRuleInvalid, wantField: "ruleField0"},
		{name: "statement becomes two", overrides: map[string]string{"ruleField1": "accept; reject"}, wantErr: errAdaptivePolicyRuleInvalid, wantField: "ruleField1"},
		{name: "value closes the block", overrides: map[string]string{"ruleField2": "true; }"}, wantErr: errAdaptivePolicyRuleInvalid, wantField: "ruleField2"},
		{name: "digest of another body", digest: new(string), wantErr: errAdaptivePolicyRuleStale},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			edit, err := newAdaptivePolicyRuleEdit(block)
			if err != nil {
				t.Fatalf("newAdaptivePolicyRuleEdit() = %v", err)
			}
			form := ruleEditValues(t, block, tt.overrides)
			if tt.digest != nil {
				form.Set(adaptivePolicyRuleDigestKey, *tt.digest)
			}
			posted, body, err := edit.applyPostedValues(form)
			if !errors.Is(err, tt.wantErr) || body != "" {
				t.Fatalf("applyPostedValues() = (%q, %v), want an empty body and %v", body, err, tt.wantErr)
			}
			if tt.wantField == "" {
				return
			}
			for _, field := range posted.Fields() {
				if (field.Key == tt.wantField) != (field.Error != "") {
					t.Errorf("field %s Error = %q, want an error only on %s", field.Key, field.Error, tt.wantField)
				}
			}
		})
	}
}

func TestAdaptivePolicyRuleEditRefusesBodyTheParserRejects(t *testing.T) {
	for name, body := range map[string]string{
		"missing then": "\tif a reject;",
		"extra brace":  "\taccept;\n}\nfilter x {",
		"empty":        "\t# only a comment\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := newAdaptivePolicyRuleEdit(adaptiveBuilderBlock{Name: "f", Body: body}); err == nil {
				t.Errorf("newAdaptivePolicyRuleEdit(%q) = nil, want an error", body)
			}
		})
	}
}

func TestAdaptivePolicyRuleEditPartialRendersFieldsAndSignature(t *testing.T) {
	edit, err := newAdaptivePolicyRuleEdit(adaptiveBuilderBlock{
		Name: "is_bogon", Signature: "(prefix p) -> bool", Callable: true,
		Body: "\t# keep\n\tif net = 192.0.2.0/24 then return true;\n\treturn false;",
	})
	if err != nil {
		t.Fatalf("newAdaptivePolicyRuleEdit() = %v", err)
	}
	var out strings.Builder
	if err := tmpl.ExecuteTemplate(&out, "adaptive-policy-rule-fields", edit); err != nil {
		t.Fatalf("ExecuteTemplate() = %v", err)
	}
	html := out.String()
	for _, want := range []string{
		`name="ruleDigest" value="` + edit.Digest + `"`,
		`name="ruleField0" class="mono" value="net = 192.0.2.0/24"`,
		`name="ruleField1" class="mono" value="true"`,
		`name="ruleField2" class="mono" value="false"`,
		`is_bogon(prefix p) -&gt; bool`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("partial lacks %q in:\n%s", want, html)
		}
	}
}
