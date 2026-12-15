package render

import (
	"strings"
	"testing"
	"time"

	"github.com/valcryst/birdy-ng/internal/store"
)

func baseInput() Input {
	return Input{
		RouterID:  "192.0.2.1",
		LocalASN:  65551,
		Version:   "test",
		Generated: time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC),
	}
}

func bogonSets() []store.PrefixSet {
	return []store.PrefixSet{
		{ID: 1, Name: store.BogonSetV4, Family: store.FamilyV4, System: true, Entries: []store.PrefixEntry{{Prefix: "10.0.0.0/8", Modifier: "+"}}},
		{ID: 2, Name: store.BogonSetV6, Family: store.FamilyV6, System: true, Entries: []store.PrefixEntry{{Prefix: "fc00::/7", Modifier: "+"}}},
	}
}

func sanityPolicy() store.Policy {
	return store.Policy{
		ID: 1, Name: "IMPORT_SANITY", Direction: store.DirImport,
		DefaultRoute: store.DefaultReject, RejectBogonPrefixes: true,
		MinLenV4: 8, MaxLenV4: 24, MinLenV6: 12, MaxLenV6: 48,
		RejectOwnASN: true, MaxASPathLen: 64, BogonASNs: store.BogonASNsAll,
	}
}

func ebgpPeer() store.Peer {
	return store.Peer{
		ID: 1, Name: "edge_v4", Role: store.RoleUpstream, Enabled: true, EnforceFirstAS: true,
		NeighborIP: "198.51.100.1", RemoteASN: 64497,
		ImportLimit: 1000000, ImportLimitAction: "restart",
	}
}

func mustRender(t *testing.T, in Input) string {
	t.Helper()
	out, err := Config(in)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	return out
}

// block returns the body of a named "filter x {...}" or "function x() {...}".
func block(t *testing.T, cfg, decl string) string {
	t.Helper()
	start := strings.Index(cfg, decl)
	if start < 0 {
		t.Fatalf("no %q in:\n%s", decl, cfg)
	}
	end := strings.Index(cfg[start:], "\n}\n")
	if end < 0 {
		t.Fatalf("unterminated %q", decl)
	}
	return cfg[start : start+end]
}

// An eBGP peer must never pick up the iBGP-only options.
func TestEBGPHasNoIBGPOptions(t *testing.T) {
	in := baseInput()
	p := ebgpPeer()
	p.NextHopSelf, p.RRClient = true, true // as if a form had smuggled them in
	p.Validate()                           // Validate is where they are normalised away
	in.Peers = []store.Peer{p}

	out, err := Config(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "next hop self") || strings.Contains(out, "rr client") {
		t.Errorf("eBGP peer picked up iBGP options:\n%s", out)
	}
}

// Transforms are eBGP-only; an iBGP peer must render none of them.
func TestNoExportTransformsForIBGP(t *testing.T) {
	in := baseInput()
	p := store.Peer{Name: "ibgp_core", Role: store.RoleIBGP, Enabled: true,
		NeighborIP: "192.0.2.9", RemoteASN: in.LocalASN, NextHopSelf: true,
		PrependCount: 3, Drained: true, ImportLimitAction: "restart"}
	p.Validate() // normalises the eBGP-only fields away
	in.Peers = []store.Peer{p}
	out, err := Config(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "bgp_path.prepend") || strings.Contains(out, "GRACEFUL_SHUTDOWN") {
		t.Error("iBGP peer should carry no export transforms")
	}
}
