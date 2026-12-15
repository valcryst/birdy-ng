package render

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/store"
)

// GTSM is an eBGP protection; Validate strips it from an iBGP session.
func TestGTSMStrippedForIBGP(t *testing.T) {
	p := store.Peer{
		Name: "ibgp1", Role: store.RoleIBGP, Enabled: true,
		NeighborIP: "192.0.2.9", RemoteASN: 65551, ImportLimitAction: "restart",
		GTSM: true,
	}
	if errs := p.Validate(); len(errs) != 0 {
		t.Fatalf("unexpected validation errors: %v", errs)
	}
	if p.GTSM {
		t.Error("GTSM should be cleared for an iBGP peer")
	}
	if p.GracefulRestart != store.GRAware {
		t.Errorf("graceful restart should default to aware, got %q", p.GracefulRestart)
	}
}
