package web

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

// The checkboxes alone decide the render scope. A rule that applies to every family,
// an AS path limit here, must not invent a filter for a family the operator left out.
func TestAdaptivePolicyBuilderRendersOnlyTheCheckedFamilies(t *testing.T) {
	tests := []struct {
		name     string
		families url.Values
		want     []string
	}{
		{"both", url.Values{"familyV4": {"on"}, "familyV6": {"on"}}, []string{"LAB_v4", "LAB_v6"}},
		{"IPv4 only", url.Values{"familyV4": {"on"}}, []string{"LAB_v4"}},
		{"IPv6 only", url.Values{"familyV6": {"on"}}, []string{"LAB_v6"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, _ := newAdaptivePolicyBuilderTest(t, configmap.Draft{})
			form := url.Values{
				"direction": {"import"}, "name": {"LAB"}, "file": {v.File}, "maxAsPathLen": {"64"},
			}
			for field, values := range tt.families {
				form[field] = values
			}
			draft, err := v.structuredPolicyDraft(form)
			if err != nil {
				t.Fatalf("structuredPolicyDraft: %v (errs %v)", err, v.Errs)
			}
			var got []string
			for _, filter := range draft.Policies {
				got = append(got, filter.Name)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("staged filters = %v, want %v", got, tt.want)
			}
		})
	}
}

// A disabled control posts nothing, so a rule for a switched-off family came from
// somewhere else and must not reach the draft.
func TestAdaptivePolicyBuilderRefusesARuleOfASwitchedOffFamily(t *testing.T) {
	tests := []struct {
		name  string
		form  url.Values
		drop  []string
		field string
		want  string
	}{
		{
			name:  "bogon set",
			form:  url.Values{"bogonV6": {"ALLOW_V6"}},
			field: "bogonV6",
			want:  "IPv6 is switched off",
		},
		{
			// The two length inputs share the message place next to them.
			name:  "prefix length",
			form:  url.Values{"minLenV6": {"24"}},
			field: "lenV6",
			want:  "IPv6 is switched off",
		},
		{
			name:  "allow-list",
			form:  url.Values{"acceptOnlyV6": {"ALLOW_V6"}},
			field: "acceptOnlyV6",
			want:  "IPv6 is switched off",
		},
		{
			name:  "ROA table",
			form:  url.Values{"rov": {"log"}, "rovLogTag": {"65000:666"}, "roa6": {"rpki6"}},
			field: "roa6",
			want:  "IPv6 is switched off",
		},
		{
			name:  "announce set",
			form:  url.Values{"direction": {"export"}, "announceV6": {"ALLOW_V6"}},
			field: "announceV6",
			want:  "IPv6 is switched off",
		},
		{
			// A repeated key hides the rule behind an empty first value.
			name:  "value behind an empty one",
			form:  url.Values{"bogonV6": {"", "ALLOW_V6"}},
			field: "bogonV6",
			want:  "IPv6 is switched off",
		},
		{
			// Zero is the neutral value of a number, not of a selector.
			name:  "zero in a switched-off selector",
			form:  url.Values{"bogonV6": {"", "0"}},
			field: "bogonV6",
			want:  "IPv6 is switched off",
		},
		{
			// A browser omits both keys when nobody ticked a box.
			name:  "no family at all",
			drop:  []string{"familyV4"},
			field: "familyV4",
			want:  "Choose IPv4, IPv6 or both.",
		},
		{
			// A checked family that renders nothing would quietly skip its rules.
			name:  "a checked family without a rule",
			form:  url.Values{"familyV6": {"on"}},
			field: "familyV6",
			want:  "no rule of this policy applies to it",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, _ := newAdaptivePolicyBuilderTest(t, configmap.Draft{})
			form := url.Values{
				"direction": {"import"}, "name": {"LAB"}, "file": {v.File},
				"familyV4": {"on"}, "bogonV4": {"DISTRUST_V4"},
			}
			for field, values := range tt.form {
				form[field] = values
			}
			for _, field := range tt.drop {
				delete(form, field)
			}
			draft, err := v.structuredPolicyDraft(form)
			if err == nil {
				t.Fatalf("structuredPolicyDraft staged %+v, want a refusal", draft.Policies)
			}
			if len(draft.Policies) != 0 {
				t.Errorf("a refused form staged %+v", draft.Policies)
			}
			if got := v.Errs[tt.field]; !strings.Contains(got, tt.want) {
				t.Errorf("Errs[%q] = %q, want it to say %q", tt.field, got, tt.want)
			}
		})
	}
}

// adaptiveBuilderControlTag returns the opening tag of the named control, so an
// assertion reads the attributes in whatever order the template writes them.
func adaptiveBuilderControlTag(page, field string) string {
	return regexp.MustCompile(`<(?:input|select)[^>]*name="` + field + `"[^>]*>`).FindString(page)
}
