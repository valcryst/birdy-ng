package web

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

func TestAdaptivePolicyUsagePopover(t *testing.T) {
	function := adaptiveFunctionRow{Name: "test_func"}
	filter := adaptivePolicyRow{Name: "test_filter", Kind: "CUSTOM"}
	for i := 1; i <= 7; i++ {
		label := fmt.Sprintf("peer_%d", i)
		function.Users = append(function.Users, adaptiveFunctionUse{Label: label})
		filter.Users = append(filter.Users, adaptivePolicyPeerUse{Name: label, Href: "/peers/" + label, Staged: i == 7})
	}
	for _, tc := range []struct {
		view adaptivePoliciesView
		name string
	}{
		{adaptivePoliciesView{Active: "policies/functions", Functions: []adaptiveFunctionRow{function}}, function.Name},
		{adaptivePoliciesView{Active: "policies/filters", Sections: []adaptivePolicySection{{Param: "offset", Rows: []adaptivePolicyRow{filter}}}}, filter.Name},
	} {
		var buf bytes.Buffer
		render(&nopHeaderWriter{&buf}, slog.Default(), "adaptive_policies.html", tc.view)
		page := buf.String()
		start := strings.Index(page, "<tbody data-search-target>")
		if start < 0 {
			t.Fatalf("no table for %s", tc.name)
		}
		row, _, _ := strings.Cut(page[start:], "</tr>")
		visible, more, ok := strings.Cut(row, "<div popover id=")
		if !ok || !strings.Contains(visible, ">4 more...</button>") || strings.Count(visible, "chip mono") != 3 || strings.Count(more, "chip mono") != 4 {
			t.Errorf("unexpected usage split for %s: %s", tc.name, row)
		}
		if strings.Contains(visible, "peer_4") || !strings.Contains(more, "peer_7") {
			t.Errorf("unexpected usage order for %s: %s", tc.name, row)
		}
		if tc.name == filter.Name && (!strings.Contains(more, "href=\"/peers/peer_7\"") || !strings.Contains(more, ">pending</span>")) {
			t.Errorf("peer link or pending badge missing in popover: %s", more)
		}
	}

	env := functionEnv(t)
	page := env.do(t, http.MethodGet, "/policies?tab=functions", nil).Body.String()
	if strings.Contains(page, "policy-users-more") || !strings.Contains(page, ">Not called</span>") {
		t.Error("small lists should not show a more button")
	}
}
