package peeringdb

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLookupParsesNet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.RawQuery, "asn=64500") {
			t.Errorf("unexpected query %q", r.URL.RawQuery)
		}
		w.Write([]byte(`{"data":[{"asn":64500,"name":"Example Networks","info_prefixes4":5000,"info_prefixes6":100,"irr_as_set":"AS-EXAMPLE"}]}`))
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, http: srv.Client()}
	n, err := c.Lookup(context.Background(), 64500)
	if err != nil {
		t.Fatal(err)
	}
	if n.Name != "Example Networks" || n.MaxPrefixV4 != 5000 || n.MaxPrefixV6 != 100 || n.IRRASSet != "AS-EXAMPLE" {
		t.Fatalf("parsed wrong: %+v", n)
	}
}

func TestLookupNoRecord(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, http: srv.Client()}
	if _, err := c.Lookup(context.Background(), 64500); err == nil {
		t.Error("an empty result should be an error")
	}
}

// A record for one network is a few kilobytes. A response far larger than that
// is refused rather than read into memory on the router.
func TestLookupRefusesOversizedResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"data":[{"asn":64500,"name":"`))
		w.Write([]byte(strings.Repeat("A", maxResponseBytes)))
		w.Write([]byte(`"}]}`))
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, http: srv.Client()}
	if n, err := c.Lookup(context.Background(), 64500); err == nil {
		t.Fatalf("an oversized response should be refused, got a %d-byte name", len(n.Name))
	}
}

func TestUnknownNetworkIsNoServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"data": [], "meta": {"error": "Entity not found"}}`))
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, http: srv.Client()}
	if _, err := c.Lookup(context.Background(), 64500); err == nil || !strings.Contains(err.Error(), "no PeeringDB record for AS64500") {
		t.Errorf("err = %v", err)
	}
	if got, err := c.Exchanges(context.Background(), 64500); err != nil || len(got) != 0 {
		t.Errorf("exchanges = %v, %v", got, err)
	}
}
