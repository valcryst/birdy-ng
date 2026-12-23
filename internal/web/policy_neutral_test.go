package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/store"
)

// A policy form offers both rule groups without asking for a direction, and
// reopens the MatchCommunity action that was saved with it.
func TestNeutralPolicyFormCreatesAndReopensWithoutDirection(t *testing.T) {
	env := newTestEnv(t, false)
	withIdentity(t, env)

	form := url.Values{
		"name": {"BLOCK_TAG"}, "description": {"reject routes tagged by the peer"},
		"defaultRoute": {""}, "bogonAsns": {"off"}, "rov": {"off"},
		"matchCommunity": {"65000:666"}, "matchCommunityAction": {"reject"},
		"announceFromCustomer": {"on"}, "familyV4": {"on"}, "familyV6": {"on"},
	}
	if rec := env.do(t, "POST", "/policies/new", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("create neutral policy: %d %s", rec.Code, rec.Body.String())
	}
	pol, err := env.store.GetPolicyByName("BLOCK_TAG")
	if err != nil {
		t.Fatal(err)
	}
	if pol.MatchCommunity != "65000:666" || pol.MatchCommunityAction != store.MatchCommunityReject ||
		pol.DefaultRoute != "" || !pol.AnnounceFromCustomer {
		t.Fatalf("stored policy lost explicit rules: %+v", pol)
	}

	page := env.do(t, "GET", "/policies/BLOCK_TAG/edit", nil).Body.String()
	for _, want := range []string{
		`value="BLOCK_TAG"`, `value="65000:666"`, "Reject rules", "Permit rules", `name="matchCommunityAction"`,
		`value="reject" selected`, `name="announceFromCustomer" checked`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("policy form missing %q", want)
		}
	}
	if strings.Contains(page, `name="direction"`) {
		t.Error("the policy form must not ask for a direction")
	}
}

// The same policy in a peer's import and export chain survives saving and
// reopening both channel pickers.
func TestNeutralPolicyAssignedToBothPeerChains(t *testing.T) {
	env := newTestEnv(t, false)
	withIdentity(t, env)
	id, err := env.store.CreatePolicy(store.Policy{
		Name: "SHARED_TAG", BogonASNs: store.BogonASNsOff, ROV: store.ROVOff,
		MatchCommunity: "65000:666", MatchCommunityAction: store.MatchCommunityReject,
		AnnounceFromCustomer: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	idStr := strconv.FormatInt(id, 10)
	form := peerForm()
	form["importPolicyIds"] = []string{idStr}
	form["exportPolicyIds"] = []string{idStr}
	if rec := env.do(t, "POST", "/peers/new", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("save peer: %d %s", rec.Code, rec.Body.String())
	}
	peer, err := env.store.GetPeerByName("transit_v4")
	if err != nil {
		t.Fatal(err)
	}
	imports, exports, err := env.store.PeerPolicies(peer.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(imports) != 1 || imports[0].ID != id || len(exports) != 1 || exports[0].ID != id {
		t.Fatalf("both chains should hold the policy: imports=%+v exports=%+v", imports, exports)
	}

	list := env.do(t, "GET", "/policies", nil).Body.String()
	if !strings.Contains(list, "1 peer") || strings.Contains(list, "2 peers") {
		t.Errorf("a policy assigned to both chains of one peer counts one peer:\n%s", list)
	}

	page := env.do(t, "GET", "/peers/transit_v4/edit", nil).Body.String()
	for _, field := range []string{`name="importPolicyIds"`, `name="exportPolicyIds"`} {
		start := strings.Index(page, field)
		if start < 0 {
			t.Fatalf("peer form has no %s select", field)
		}
		end := strings.Index(page[start:], "</select>")
		if end < 0 || !strings.Contains(page[start:start+end], `value="`+idStr+`" selected`) {
			t.Errorf("%s does not select SHARED_TAG:\n%s", field, page[start:start+end])
		}
	}

	preview := decodePreview[previewResp](t, env.do(t, "POST", "/peers/preview", form).Body.String())
	if preview.Err != "" {
		t.Fatalf("peer preview: %s", preview.Err)
	}
	for _, want := range []string{"import filter ebgp_in_transit_v4;", "export filter ebgp_out_transit_v4;", "SHARED_TAG_v4();"} {
		if !strings.Contains(preview.Preview, want) {
			t.Errorf("preview missing %q:\n%s", want, preview.Preview)
		}
	}
}

// The preview follows the stored MatchCommunity action rather than choosing one
// from a direction.
func TestNeutralPolicyPreviewKeepsExplicitMatchAction(t *testing.T) {
	env := newTestEnv(t, false)
	withIdentity(t, env)
	for _, action := range []string{store.MatchCommunityReject, store.MatchCommunityAccept} {
		form := url.Values{
			"name": {"TAG_RULE"}, "defaultRoute": {""}, "bogonAsns": {"off"}, "rov": {"off"},
			"matchCommunity": {"65000:200"}, "matchCommunityAction": {action},
			"familyV4": {"on"}, "familyV6": {"on"},
		}
		rec := env.do(t, "POST", "/policies/preview", form)
		if rec.Code != http.StatusOK {
			t.Fatalf("preview status %d", rec.Code)
		}
		resp := decodePreview[previewResp](t, rec.Body.String())
		if resp.Err != "" {
			t.Fatalf("preview err: %s", resp.Err)
		}
		var want, unwanted string
		if action == store.MatchCommunityReject {
			want, unwanted = `reject "matched community 65000:200";`, "then return true;"
		} else {
			want, unwanted = "then return true;", `reject "matched community`
		}
		if !strings.Contains(resp.Preview, want) {
			t.Errorf("action %s preview missing %q:\n%s", action, want, resp.Preview)
		}
		if strings.Contains(resp.Preview, unwanted) {
			t.Errorf("action %s preview contains %q:\n%s", action, unwanted, resp.Preview)
		}
	}
}

// A chain naming a policy that no longer exists is still refused.
func TestPeerChainRefusesMissingPolicyID(t *testing.T) {
	env := newTestEnv(t, false)
	form := peerForm()
	form["importPolicyIds"] = []string{"999999"}
	rec := env.do(t, "POST", "/peers/new", form)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected the form back, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "One of the selected policies no longer exists.") {
		t.Errorf("missing policy should be explained: %s", rec.Body)
	}
	if peers, _ := env.store.ListPeers(); len(peers) != 0 {
		t.Error("peer must not be stored")
	}
}
