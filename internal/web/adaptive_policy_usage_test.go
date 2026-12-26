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
		{adaptivePoliciesView{Active: "policies/filters", Filters: []adaptivePolicyRow{filter}}, filter.Name},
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

func TestRPKIPolicyUsersShowTwoPeersThenMore(t *testing.T) {
	peers := []string{"peer_1", "peer_2", "peer_3", "peer_4"}
	row := adaptiveRPKIPolicyRow{Name: "is_invalid", Kind: rpkiPolicyKindFunction}
	for _, name := range peers {
		row.Peers = append(row.Peers, adaptivePolicyPeerUse{Name: name, Staged: name == "peer_4"})
	}
	local := rpkiPolicyUsers("local", row)
	remote := remoteRPKIPolicyUsers("remote", rpkiPolicyRow{Name: "is_invalid", Kind: rpkiPolicyKindFunction, Peers: peers})
	for _, view := range []policyUsersView{local, remote} {
		if len(view.Visible) != 2 || len(view.More) != 2 || view.More[1].Label != "peer_4" {
			t.Errorf("%s: visible %+v, more %+v", view.ID, view.Visible, view.More)
		}
	}
	if last := local.More[1]; !last.Staged || last.Href != "/peers/peer_4/edit" {
		t.Errorf("a pending peer behind more lost its link or mark: %+v", last)
	}
}
