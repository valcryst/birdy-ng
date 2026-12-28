package birdc

import (
	"context"
	"strings"
	"testing"
	"time"
)

// The replies BIRD 2.17.5 sends to "disable cf" and "enable cf", including the
// informational line it uses when the protocol already is in that state.
func TestSetProtocolEnabled(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled bool
		reply   string
		command string
		changed bool
	}{
		{"disable", false, "0009-cf: disabled\n0000 \n", "disable cf", true},
		{"disable an already disabled protocol", false, "0008-cf: already disabled\n0000 \n", "disable cf", false},
		{"enable", true, "0011-cf: enabled\n0000 \n", "enable cf", true},
		{"enable an already enabled protocol", true, "0010-cf: already enabled\n0000 \n", "enable cf", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, sent := scriptedBird(t, map[string]string{tc.command: tc.reply})
			c, err := DialWithMode(path, Mode2, 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			changed, err := c.SetProtocolEnabled(context.Background(), "cf", tc.enabled)
			if err != nil {
				t.Fatalf("SetProtocolEnabled: %v", err)
			}
			if changed != tc.changed {
				t.Errorf("changed = %v, want %v", changed, tc.changed)
			}
			if cmd := <-sent; cmd != tc.command {
				t.Errorf("sent %q, want %q", cmd, tc.command)
			}
		})
	}
}

// A reply that names no outcome must be an error: reporting success would claim a
// switch BIRD never confirmed.
func TestSetProtocolEnabledRefusesAnUnreadableAnswer(t *testing.T) {
	path, _ := scriptedBird(t, map[string]string{"disable cf": "0000 nothing happened\n"})
	c, err := DialWithMode(path, Mode2, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, err = c.SetProtocolEnabled(context.Background(), "cf", false)
	if err == nil || !strings.Contains(err.Error(), "nothing happened") {
		t.Fatalf("err = %v, want one carrying BIRD's answer", err)
	}
}

func TestReloadBGP(t *testing.T) {
	const protocols = "2002-Name       Proto      Table      State  Since         Info\n" +
		"1002-peer1      BGP        ---        up     2026-12-01    Established   \n" +
		" device1    Device     ---        up     2026-12-01    \n0000 \n"
	for _, tc := range []struct {
		name, protocol, direction, command, reply string
		skipped                                   int
		problem                                   string
	}{
		{name: "both", protocol: "peer1", command: "reload bgp peer1",
			reply: "0015-peer1.ipv4: reloading\n peer1.ipv4: reloading by enhanced refresh\n0000 \n"},
		{name: "in", protocol: "peer1", direction: "in", command: "reload bgp in peer1", reply: "0015-peer1.ipv4: reloading\n0000 \n"},
		{name: "no route refresh for one direction", protocol: "peer1", command: "reload bgp peer1", skipped: 1,
			reply: "8006-peer1: not reloading, route refresh unavailable\n0015-peer1.ipv4: reloading from table\n0000 \n"},
		{name: "refused", protocol: "peer1", direction: "in", command: "reload bgp in peer1", problem: "route refresh unavailable",
			reply: "8006-peer1: not reloading, route refresh unavailable\n0000 \n"},
		{name: "another protocol type", protocol: "device1", problem: "not running a BGP protocol"},
		{name: "every protocol", protocol: "all", problem: "all"},
		{name: "unknown direction", protocol: "peer1", direction: "sideways", problem: "direction"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, sent := scriptedBird(t, map[string]string{"show protocols": protocols, tc.command: tc.reply})
			c, err := DialWithMode(path, Mode2, 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			skipped, err := c.ReloadBGP(context.Background(), tc.protocol, tc.direction)
			if tc.problem != "" {
				if err == nil || !strings.Contains(err.Error(), tc.problem) {
					t.Fatalf("err = %v, want %q", err, tc.problem)
				}
			} else if err != nil || len(skipped) != tc.skipped {
				t.Fatalf("skipped = %q, err = %v", skipped, err)
			}
			for len(sent) > 0 {
				if cmd := <-sent; cmd != "show protocols" && cmd != tc.command {
					t.Errorf("sent %q", cmd)
				}
			}
		})
	}
}
