package birdc

import (
	"bufio"
	"context"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// scriptedBird answers each command line with the canned reply in replies,
// and reports every command it was sent on the returned channel.
func scriptedBird(t *testing.T, replies map[string]string) (string, <-chan string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bird.ctl")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	got := make(chan string, 16)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				conn.Write([]byte(fixtureBanner))
				sc := bufio.NewScanner(conn)
				for sc.Scan() {
					cmd := strings.TrimSpace(sc.Text())
					got <- cmd
					reply, ok := replies[cmd]
					if !ok {
						reply = "9001 syntax error\n"
					}
					conn.Write([]byte(reply))
				}
			}(conn)
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return path, got
}

func TestRestartProtocol(t *testing.T) {
	// The wire bytes BIRD 2.17.5 sends for "restart cf".
	path, sent := scriptedBird(t, map[string]string{"restart cf": "0012-cf: restarted\n0000 \n"})
	c, err := DialWithMode(path, Mode2, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.RestartProtocol(context.Background(), "cf"); err != nil {
		t.Fatalf("RestartProtocol: %v", err)
	}
	if cmd := <-sent; cmd != "restart cf" {
		t.Errorf("sent %q, want \"restart cf\"", cmd)
	}
}

func TestRestartProtocolUnknown(t *testing.T) {
	path, _ := scriptedBird(t, map[string]string{})
	c, err := DialWithMode(path, Mode2, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.RestartProtocol(context.Background(), "nosuch"); err == nil {
		t.Fatal("RestartProtocol on an unknown protocol returned nil, want an error")
	}
}

// A disabled protocol is not restarted: BIRD says so with an informational code,
// not an error code, so "no error code" alone is not success.
func TestRestartProtocolDisabled(t *testing.T) {
	path, _ := scriptedBird(t, map[string]string{"restart cf": "0008-cf: already disabled\n0000 \n"})
	c, err := DialWithMode(path, Mode2, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	err = c.RestartProtocol(context.Background(), "cf")
	if err == nil || !strings.Contains(err.Error(), "already disabled") {
		t.Fatalf("err = %v, want one carrying BIRD's \"already disabled\"", err)
	}
}

// "restart all" is BIRD's command to restart every protocol. A name is passed
// through as given, so the one name that is also that keyword must never be
// sent — even if BIRD would answer it happily.
func TestProtocolCommandsRefuseAll(t *testing.T) {
	path, sent := scriptedBird(t, map[string]string{
		"restart all": "0012-edge1: restarted\n0012-edge2: restarted\n0000 \n",
	})
	c, err := DialWithMode(path, Mode2, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	if err := c.RestartProtocol(ctx, "all"); err == nil {
		t.Error("RestartProtocol(all) returned nil: it restarted every protocol")
	}
	if _, err := c.ProtocolDetail(ctx, "all"); err == nil {
		t.Error("ProtocolDetail(all) returned nil")
	}
	if _, err := c.RoutesByProtocolPage(ctx, "all", RoutePageQuery{}); err == nil {
		t.Error("RoutesByProtocolPage(all) returned nil")
	}
	if _, err := c.SetProtocolEnabled(ctx, "all", false); err == nil {
		t.Error("SetProtocolEnabled(all) returned nil: it disabled every protocol")
	}
	select {
	case cmd := <-sent:
		t.Errorf("sent %q to BIRD", cmd)
	default:
	}
	// BIRD's keywords are case-sensitive: ALL and All are ordinary protocol
	// names (verified on BIRD 2.17.5) and must keep working.
	for _, name := range []string{"ALL", "All", "all_", "allpeers"} {
		if err := ValidateProtocolName(name); err != nil {
			t.Errorf("ValidateProtocolName(%q) = %v, want nil", name, err)
		}
	}
}
