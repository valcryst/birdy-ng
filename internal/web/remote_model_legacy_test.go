package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRemoteModelReadsLegacyPolicyEnvelope(t *testing.T) {
	const legacy = `{"imports":[{"ID":11,"Name":"legacy_in","Direction":"import","DefaultRoute":"reject",` +
		`"MatchCommunity":"65000:666","MatchCommunityAction":""}],` +
		`"exports":[{"ID":13,"Name":"legacy_out","Direction":"export","AnnounceFromCustomer":true,` +
		`"MatchCommunity":"65000:100","MatchCommunityAction":""}],` +
		`"inUse":{"11":1},"templateUse":{},"setNames":{}}`
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/capabilities":
			fmt.Fprint(w, `{"version":"0.3.0","birdMode":"bird2","readOnly":false,"configMode":"native","pendingApply":null}`)
		case "/api/model/policies":
			fmt.Fprint(w, legacy)
		default:
			http.NotFound(w, r)
		}
	}))
	defer target.Close()

	central := newTestEnv(t, false)
	id, err := central.store.CreateInstance("legacy edge", target.URL, remoteModelToken)
	if err != nil {
		t.Fatal(err)
	}
	api := remoteModelGet(t, central, "/api/model/policies", id)
	for _, want := range []string{
		`"policies":[`, `"legacy_in"`, `"legacy_out"`,
		`"MatchCommunityAction":"reject"`, `"MatchCommunityAction":"accept"`,
	} {
		if !strings.Contains(api, want) {
			t.Errorf("relayed legacy policy model missing %q: %s", want, api)
		}
	}
	if strings.Contains(api, `"imports"`) || strings.Contains(api, `"exports"`) {
		t.Errorf("relayed model still carries the old envelope: %s", api)
	}

	page := remoteModelGet(t, central, "/policies", id)
	for _, want := range []string{"legacy_in", "legacy_out", "reject 65000:666", "accept 65000:100", "1 peer"} {
		if !strings.Contains(page, want) {
			t.Errorf("remote policy page missing %q", want)
		}
	}
}
