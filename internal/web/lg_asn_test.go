package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdc"
)

func asnRoute(protocol, path string) birdc.RouteEntry {
	return birdc.RouteEntry{
		Network: "203.0.113.0/24", Protocol: protocol, Primary: true,
		Attrs: []string{"BGP.as_path: " + path},
	}
}

func decodeLGAnswer(t *testing.T, body string) LGView {
	t.Helper()
	var v LGView
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return v
}

func TestLookingGlassOriginAndTransitReachBirdWithParsedASNs(t *testing.T) {
	env := newTestEnv(t, false)
	env.fc.routes["origin:64496:0@"] = []birdc.RouteTable{{Name: "master4", Routes: []birdc.RouteEntry{asnRoute("edge_v4", "64500 64496")}}}
	env.fc.routes["origin:64496:0@master4"] = env.fc.routes["origin:64496:0@"]
	env.fc.routes["transit:64500"] = env.fc.routes["origin:64496:0@"]

	for _, tc := range []struct{ path, call, target string }{
		{"/api/lg?type=origin&target=AS64496", "origin:64496:0@", "64496"},
		{"/api/lg?type=origin&target=64496&table=master4", "origin:64496:0@master4", "64496"},
		{"/api/lg?type=transit&target=as64500", "transit:64500", "64500"},
	} {
		env.fc.routeCalls = nil
		v := decodeLGAnswer(t, env.do(t, http.MethodGet, tc.path, nil).Body.String())
		if v.Err != "" || !v.Ran || len(v.Tables) != 1 || v.Target != tc.target {
			t.Errorf("%s: view = %+v, want a ran query echoing target %q", tc.path, v, tc.target)
		}
		if len(env.fc.routeCalls) != 1 || env.fc.routeCalls[0] != tc.call {
			t.Errorf("%s: BIRD was asked %v, want %q", tc.path, env.fc.routeCalls, tc.call)
		}
	}
}

func TestLookingGlassPrefixLookupPassesExcludeTransit(t *testing.T) {
	env := newTestEnv(t, false)
	env.fc.routes["for:203.0.113.0/24"] = []birdc.RouteTable{{Name: "master4", Routes: []birdc.RouteEntry{asnRoute("edge_v4", "64500 64496")}}}

	v := decodeLGAnswer(t, env.do(t, http.MethodGet, "/api/lg?type=for&target=203.0.113.0%2F24&exclude_transit=AS64501", nil).Body.String())
	if v.Err != "" || v.ExcludeTransit != "64501" {
		t.Errorf("view = %+v, want the canonical excluded ASN echoed", v)
	}
	if len(env.fc.routeQueries) != 1 || env.fc.routeQueries[0].ExcludeTransitASN != 64501 {
		t.Errorf("BIRD queries = %+v, want ExcludeTransitASN 64501", env.fc.routeQueries)
	}

	env.fc.routeQueries = nil
	env.do(t, http.MethodGet, "/api/lg?type=for&target=203.0.113.0%2F24", nil)
	if len(env.fc.routeQueries) != 1 || env.fc.routeQueries[0].ExcludeTransitASN != 0 {
		t.Errorf("BIRD queries = %+v, want no exclusion by default", env.fc.routeQueries)
	}
}

func TestLookingGlassRefusesASNInputsItCannotHonorBeforeAskingBird(t *testing.T) {
	env := newTestEnv(t, false)
	for _, tc := range []struct{ name, query string }{
		{"origin target is a prefix", "type=origin&target=203.0.113.0%2F24"},
		{"origin target is zero", "type=origin&target=0"},
		{"origin target is above 32 bits", "type=origin&target=4294967296"},
		{"origin target is signed", "type=origin&target=%2B64496"},
		{"transit target is text", "type=transit&target=AS-FOO"},
		{"origin transit is invalid", "type=origin&target=64496&transit=x"},
		{"transit on a prefix lookup", "type=for&target=203.0.113.0%2F24&transit=64500"},
		{"transit on a transit query", "type=transit&target=64500&transit=64501"},
		{"exclude on an origin query", "type=origin&target=64496&exclude_transit=64500"},
		{"exclude on a peer query", "type=protocol&target=edge_v4&exclude_transit=64500"},
		{"exclude is invalid", "type=for&target=203.0.113.0%2F24&exclude_transit=0"},
		{"table on a transit query", "type=transit&target=64500&table=master4"},
		{"table on a peer query", "type=protocol&target=edge_v4&table=master4"},
	} {
		env.fc.routeCalls = nil
		v := decodeLGAnswer(t, env.do(t, http.MethodGet, "/api/lg?"+tc.query, nil).Body.String())
		if v.Err == "" || v.Ran {
			t.Errorf("%s: view = %+v, want a refusal", tc.name, v)
		}
		if len(env.fc.routeCalls) != 0 {
			t.Errorf("%s: BIRD was asked %v", tc.name, env.fc.routeCalls)
		}
	}
}

func TestLookingGlassPagerKeepsTheASNFilters(t *testing.T) {
	env := newTestEnv(t, false)
	env.fc.routeLookup = func(string, birdc.RoutePageQuery) (birdc.RoutePage, error) {
		return birdc.RoutePage{
			Tables:  []birdc.RouteTable{{Name: "master4", Routes: []birdc.RouteEntry{asnRoute("edge_v4", "64500 64496")}}},
			HasMore: true,
		}, nil
	}
	for _, query := range []string{
		"type=for&target=203.0.113.0%2F24&exclude_transit=64501&limit=1",
		"type=origin&target=64496&transit=64500&table=master4&limit=1",
	} {
		req := httptest.NewRequest(http.MethodGet, "/lg?"+query, nil)
		next := env.srv.runLookingGlass(req).Pager.NextLink()
		want, _ := url.ParseQuery(query)
		want.Set("offset", "1")
		got, err := url.Parse(next)
		if err != nil || got.Query().Encode() != want.Encode() {
			t.Errorf("next link %q, want the query %q at offset 1", next, want.Encode())
		}
	}
}

func TestTraceOriginDrawsTheGraphAndPassesTransitAndTable(t *testing.T) {
	env := newTestEnv(t, false)
	env.fc.tables = []string{"master4", "vrf_b"}
	env.fc.routes["origin:64496:64500@vrf_b"] = []birdc.RouteTable{{Name: "vrf_b", Routes: []birdc.RouteEntry{
		asnRoute("edge_v4", "64500 64501 64496"),
		asnRoute("edge_v6", "64500 64496"),
	}}}

	rec := env.do(t, http.MethodGet, "/lg?tab=trace&type=origin&target=AS64496&transit=64500&table=vrf_b", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET: %d", rec.Code)
	}
	if calls := env.fc.routeCalls; len(calls) != 1 || calls[0] != "origin:64496:64500@vrf_b" {
		t.Fatalf("BIRD was asked %v", calls)
	}
	if q := env.fc.routeQueries[0]; !q.All {
		t.Errorf("query = %+v, want per-route attributes for the paths", q)
	}
	graph := traceData(t, rec.Body.String())
	if len(graph.Routes) != 2 || len(traceNodesLabelled(graph, "AS64496", "origin")) != 1 {
		t.Errorf("graph = %+v, want two routes sharing one origin node", graph)
	}
}

func TestTraceViewEchoesTypeTargetAndTransit(t *testing.T) {
	env := newTestEnv(t, false)
	env.fc.routes["origin:64496:64500@"] = []birdc.RouteTable{{Name: "master4", Routes: []birdc.RouteEntry{asnRoute("edge_v4", "64500 64496")}}}

	for _, tc := range []struct{ query, typ, target, transit string }{
		{"target=203.0.113.0%2F24", "for", "203.0.113.0/24", ""},
		{"type=origin&target=AS64496&transit=AS64500", "origin", "64496", "64500"},
		{"type=origin&target=x&transit=64500", "origin", "x", "64500"},
	} {
		req := httptest.NewRequest(http.MethodGet, "/lg?tab=trace&"+tc.query, nil)
		v := env.srv.runAsPathTrace(req)
		if v.Type != tc.typ || v.Target != tc.target || v.Transit != tc.transit {
			t.Errorf("%s: type %q target %q transit %q, want %q %q %q", tc.query, v.Type, v.Target, v.Transit, tc.typ, tc.target, tc.transit)
		}
	}
}

func TestTraceRefusesWhatItCannotRunWithoutAskingBird(t *testing.T) {
	env := newTestEnv(t, false)
	for _, tc := range []struct{ name, query, want, echoedInput string }{
		{"asn as prefix trace", "target=AS64500", traceASNRefusal, `value="AS64500"`},
		{"asn as explicit prefix trace", "type=for&target=64500", traceASNRefusal, ""},
		{"transit on a prefix trace", "type=for&target=203.0.113.0%2F24&transit=64500", "transit AS applies to an ASN trace only", ""},
		{"peer query is no trace", "type=protocol&target=edge_v4", "unknown trace type", ""},
		{"prefix as origin", "type=origin&target=203.0.113.0%2F24", "AS number is expected", ""},
		{"bad transit", "type=origin&target=64496&transit=0", "transit AS number is expected", ""},
	} {
		env.fc.routeCalls = nil
		rec := env.do(t, http.MethodGet, "/lg?tab=trace&"+tc.query, nil)
		page := rec.Body.String()
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status = %d, want 200", tc.name, rec.Code)
		}
		if tc.echoedInput != "" && !strings.Contains(page, tc.echoedInput) {
			t.Errorf("%s: the form lost %q", tc.name, tc.echoedInput)
		}
		if !strings.Contains(page, tc.want) || strings.Contains(page, "data-trace-route=") {
			t.Errorf("%s: the page lacks %q or drew a result", tc.name, tc.want)
		}
		if len(env.fc.routeCalls) != 0 {
			t.Errorf("%s: BIRD was asked %v", tc.name, env.fc.routeCalls)
		}
	}
}

// asnEchoTarget answers like a current Birdy: it echoes every query field,
// including the ASN filters, and hands the received query to the test.
func asnEchoTarget(t *testing.T) (*httptest.Server, chan url.Values) {
	t.Helper()
	queries := make(chan url.Values, 4)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		queries <- q
		offset, _ := strconv.Atoi(q.Get("offset"))
		limit, _ := strconv.Atoi(q.Get("limit"))
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"type":%q,"target":%q,"all":%t,"ran":true,"offset":%d,"limit":%d,"hasMore":false,`+
			`"table":%q,"excludeTransit":%q,"transit":%q,`+
			`"tables":[{"Name":"master4","Routes":[{"Network":"203.0.113.0/24","Protocol":"remote_v4","Attrs":["BGP.as_path: 64500 64496"]}]}]}`,
			q.Get("type"), q.Get("target"), q.Get("all") == "1", offset, limit, q.Get("table"), q.Get("exclude_transit"), q.Get("transit"))
	}))
	t.Cleanup(target.Close)
	return target, queries
}

func TestRemoteLookingGlassForwardsTheASNQueries(t *testing.T) {
	target, queries := asnEchoTarget(t)
	env := newRemoteSelectionEnv(t, target)

	for _, tc := range []struct {
		path string
		want url.Values
	}{
		{"/lg?type=origin&target=AS64496&table=vrf_b", url.Values{"type": {"origin"}, "target": {"64496"}, "table": {"vrf_b"}, "total": {"1"}}},
		{"/lg?type=transit&target=64500", url.Values{"type": {"transit"}, "target": {"64500"}, "total": {"1"}}},
		{"/lg?type=for&target=203.0.113.0%2F24&exclude_transit=AS64501", url.Values{"type": {"for"}, "target": {"203.0.113.0/24"}, "exclude_transit": {"64501"}, "total": {"1"}}},
		{"/lg?tab=trace&type=origin&target=64496&transit=64500", url.Values{"type": {"origin"}, "target": {"64496"}, "transit": {"64500"}, "sessions": {"1"}}},
	} {
		page := env.do(t, http.MethodGet, tc.path).Body.String()
		if strings.Contains(page, remoteLGFailure) {
			t.Errorf("%s: the remote read failed: %s", tc.path, page)
		}
		var got url.Values
		if strings.Contains(tc.path, "tab=trace") {
			<-queries // the table inventory read
		}
		got = <-queries
		for _, key := range []string{"all", "offset", "limit"} {
			got.Del(key)
		}
		if got.Encode() != tc.want.Encode() {
			t.Errorf("%s: the target was asked %q, want %q", tc.path, got.Encode(), tc.want.Encode())
		}
	}
	if calls := env.env.fc.routeCalls; len(calls) != 0 {
		t.Errorf("the remote pages asked this router's BIRD: %v", calls)
	}
}

func TestRemoteLookingGlassRefusesAnAnswerThatDroppedAnASNFilter(t *testing.T) {
	const route = `"tables":[{"Name":"master4","Routes":[{"Network":"203.0.113.0/24","Protocol":"remote_v4"}]}]`
	for _, tc := range []struct{ name, path, echo string }{
		{"exclude", "/lg?type=for&target=203.0.113.0%2F24&exclude_transit=64501", `"type":"for","target":"203.0.113.0/24"`},
		{"exclude changed", "/lg?type=for&target=203.0.113.0%2F24&exclude_transit=64501", `"type":"for","target":"203.0.113.0/24","excludeTransit":"64502"`},
		{"transit", "/lg?tab=trace&type=origin&target=64496&transit=64500", `"type":"origin","target":"64496"`},
	} {
		limit := defaultPageSize
		if strings.Contains(tc.path, "tab=trace") {
			limit = maxPageSize
		}
		target := newAnsweringLookingGlassTarget(t, fmt.Sprintf(`{%s,"all":true,"ran":true,"offset":0,"limit":%d,"hasMore":false,%s}`, tc.echo, limit, route))
		env := newRemoteSelectionEnv(t, target)
		page := env.do(t, http.MethodGet, tc.path).Body.String()
		if !strings.Contains(page, errRemoteLGView.Error()) || strings.Contains(page, "data-trace-route=") {
			t.Errorf("%s: the page showed an unfiltered answer as filtered", tc.name)
		}
	}
}

func TestRemoteLookingGlassRefusesASNInputsBeforeAskingTheTarget(t *testing.T) {
	target, queries := asnEchoTarget(t)
	env := newRemoteSelectionEnv(t, target)
	for _, path := range []string{
		"/lg?type=origin&target=AS0",
		"/lg?type=for&target=203.0.113.0%2F24&exclude_transit=x",
		"/lg?tab=trace&type=for&target=203.0.113.0%2F24&transit=64500",
	} {
		env.do(t, http.MethodGet, path)
	}
	close(queries)
	for q := range queries {
		// The trace tab reads the table inventory before it settles the query.
		if q.Get("tables") != "1" {
			t.Errorf("the target was asked %q for a refused query", q.Encode())
		}
	}
}
