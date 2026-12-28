package birdc

import (
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// hangAfterBanner serves the BIRD welcome banner and then never replies, so a
// command blocks in readFrame until its context intervenes.
func hangAfterBanner(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bird.ctl")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			// Banner only; then hold the connection open and silent.
			conn.Write([]byte(fixtureBanner))
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return path
}

func TestCommandContextCancel(t *testing.T) {
	c, err := DialWithMode(hangAfterBanner(t), Mode2, 30*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()

	ctx, cancel := context.WithCancel(context.Background())
	go func() { cancel() }()

	start := time.Now()
	_, err = c.Command(ctx, "show status")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	// The Client's own timeout is 30s; cancellation must return well before it.
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("cancel took %s — did not abort the blocked read", elapsed)
	}
}

func TestCommandContextDeadline(t *testing.T) {
	c, err := DialWithMode(hangAfterBanner(t), Mode2, 30*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err = c.Command(ctx, "show status")
	if err == nil {
		t.Fatal("want a deadline error, got nil")
	}
	// The short ctx deadline must win over the Client's 30s command timeout.
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("deadline took %s — ctx deadline was not applied", elapsed)
	}
}

// cancelOnReplyConn lets the cancellation hook close the socket while a valid
// reply is already buffered but has not reached Command yet.
type cancelOnReplyConn struct {
	net.Conn
	replySize    int
	cancel       context.CancelFunc
	closed       <-chan struct{}
	signalClosed func()
}

func (c *cancelOnReplyConn) Read(p []byte) (int, error) {
	n, err := io.ReadFull(c.Conn, p[:c.replySize])
	if err != nil {
		return n, err
	}
	c.cancel()
	select {
	case <-c.closed:
		return n, nil
	case <-time.After(time.Second):
		return 0, errors.New("test: cancellation did not close the socket")
	}
}

func (c *cancelOnReplyConn) Close() error {
	err := c.Conn.Close()
	c.signalClosed()
	return err
}

func TestCommandRecoversAfterCancelRacingReply(t *testing.T) {
	const answer = "0013 Daemon is up and running\n"
	srv := startCommandServer(t, func(string) *string { reply := answer; return &reply })
	c, err := DialWithMode(srv.path, Mode2, 5*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	closed := make(chan struct{})
	c.conn = &cancelOnReplyConn{
		Conn: c.conn, replySize: len(answer), cancel: cancel, closed: closed,
		signalClosed: sync.OnceFunc(func() { close(closed) }),
	}
	c.r.Reset(c.conn)

	reply, err := c.Command(ctx, "show status")
	if err != nil || reply.Terminal.Code != 13 {
		t.Fatalf("racing reply = %+v, %v; want the buffered status reply", reply, err)
	}
	if c.conn != nil {
		t.Error("the successful command kept the socket that cancellation closed")
	}
	reply, err = c.Command(t.Context(), "show status")
	if err != nil || reply.Terminal.Code != 13 {
		t.Fatalf("next reply = %+v, %v; want status from a fresh connection", reply, err)
	}
}
