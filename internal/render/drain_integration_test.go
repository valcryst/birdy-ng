//go:build integration

package render

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/valcryst/birdy-ng/internal/store"
)

// runFilterTable starts a throwaway BIRD daemon with a static route imported
// into table t4 and returns `show route table t4 all`.
func runFilterTable(t *testing.T, cfg string) string {
	t.Helper()
	bin := os.Getenv("BIRDY_TEST_BIRD_BINARY")
	if bin == "" {
		bin = "bird"
	}
	version, err := exec.Command(bin, "--version").CombinedOutput()
	if err != nil {
		t.Skipf("bird not available: %v", err)
	}
	if !strings.HasPrefix(strings.TrimSpace(string(version)), "BIRD version 3.") {
		t.Skipf("needs BIRD 3.x, got %q", strings.TrimSpace(string(version)))
	}
	birdc := filepath.Join(filepath.Dir(bin), "birdc")
	if _, err := os.Stat(birdc); err != nil {
		birdc, err = exec.LookPath("birdc")
		if err != nil {
			t.Skip("birdc not installed")
		}
	}

	dir := t.TempDir()
	confPath := filepath.Join(dir, "bird.conf")
	if err := os.WriteFile(confPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "bird.ctl")
	var birdLog bytes.Buffer
	cmd := exec.Command(bin, "-f", "-c", confPath, "-s", sock, "-P", filepath.Join(dir, "bird.pid"))
	cmd.Stdout, cmd.Stderr = &birdLog, &birdLog
	if err := cmd.Start(); err != nil {
		t.Skipf("cannot start bird: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	var out []byte
	for range 50 {
		out, err = exec.Command(birdc, "-s", sock, "show", "route", "table", "t4", "all").CombinedOutput()
		if err == nil {
			return string(out)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("birdc show route: %v\n%s\nbird output:\n%s\nconfig:\n%s", err, out, birdLog.String(), cfg)
	return ""
}

// A policy permit must not short-circuit an import chain: the drain transform
// still runs after the whole chain, and a later veto still rejects the route.
func TestIntegrationImportChainHonoursDrainAndLaterVeto(t *testing.T) {
	permit := store.Policy{
		ID: 1, Name: "PERMIT_ALL", AnnounceEverything: true,
		BogonASNs: store.BogonASNsOff, ROV: store.ROVOff,
	}
	veto := store.Policy{
		ID: 2, Name: "VETO_LONG", MinLenV4: 8, MaxLenV4: 16,
		BogonASNs: store.BogonASNsOff, ROV: store.ROVOff,
	}
	render := func(chain []store.Policy) string {
		in := baseInput()
		in.PrefixSets = bogonSets()
		in.Policies = []store.Policy{permit, veto}
		p := store.Peer{
			Name: "core", Role: store.RoleIBGP, Enabled: true, Drained: true,
			NeighborIP: "192.0.2.9", RemoteASN: in.LocalASN, ImportLimitAction: "restart",
			ImportPolicies: chain,
		}
		in.Peers = []store.Peer{p}
		return mustRender(t, in)
	}

	renderConfig := func(chain []store.Policy) string {
		cfg := render(chain)
		body := "router id 192.0.2.1;\n" +
			"protocol device {}\n" +
			"protocol static src4 { ipv4; route 198.51.100.0/24 blackhole; }\n" +
			"ipv4 table t4;\n" +
			block(t, cfg, "function PERMIT_ALL_v4") + "\n}\n\n" +
			block(t, cfg, "function VETO_LONG_v4") + "\n}\n\n" +
			block(t, cfg, "filter ibgp_in_core") + "\n}\n\n" +
			"protocol pipe test_pipe { table t4; peer table master4; import filter ibgp_in_core; export none; }\n"
		return body
	}

	out := runFilterTable(t, renderConfig([]store.Policy{permit}))
	if !strings.Contains(out, "198.51.100.0/24") {
		t.Fatalf("the permitting policy should import the route:\n%s", out)
	}
	if !strings.Contains(out, "bgp_local_pref: 0") {
		t.Fatalf("a drained import must accept with local preference 0 even after a policy permit:\n%s", out)
	}

	out = runFilterTable(t, renderConfig([]store.Policy{permit, veto}))
	if strings.Contains(out, "198.51.100.0/24") {
		t.Fatalf("a later veto must still reject the route after an earlier policy permit:\n%s", out)
	}
}
