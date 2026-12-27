package engine

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestEndpoints(t *testing.T) {
	c := Container{Ports: []string{"127.0.0.1:18081->8080/tcp", "0.0.0.0:90-92->90-92/tcp", "[::]:90-92->90-92/tcp", ":::7->7/tcp", "0.0.0.0:53->53/udp"}}
	want := []endpoint{{"127.0.0.1", 18081}, {"0.0.0.0", 90}, {"0.0.0.0", 91}, {"0.0.0.0", 92}, {"0.0.0.0", 7}}
	if got := c.endpoints(); !slices.Equal(got, want) {
		t.Errorf("got %v", got)
	}
	if (Container{Ports: []string{"0.0.0.0:53->53/udp"}}).Published() {
		t.Error("a UDP port cannot be a web interface")
	}
}

func TestWebURLsFindTheScheme(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusMethodNotAllowed) })
	plain, secure := httptest.NewServer(ok), httptest.NewTLSServer(ok)
	defer plain.Close()
	defer secure.Close()
	// Something like BGP: accepts connections but does not speak HTTP.
	other, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	go func() {
		for {
			c, err := other.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	end := func(addr string) endpoint {
		_, port, _ := net.SplitHostPort(addr)
		n, _ := strconv.Atoi(port)
		return endpoint{"0.0.0.0", n}
	}
	ends := []endpoint{end(plain.Listener.Addr().String()), end(secure.Listener.Addr().String()), end(other.Addr().String())}
	got, err := webURLs(context.Background(), "", ends)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{plain.URL + "/", secure.URL + "/"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if _, err := webURLs(context.Background(), "", ends[2:]); err == nil || !strings.Contains(err.Error(), "not a web interface") {
		t.Errorf("got %v", err)
	}
}

func TestLoopbackPortOfRemoteEngine(t *testing.T) {
	_, err := webURLs(context.Background(), "notebook", []endpoint{{"127.0.0.1", 1}})
	if err == nil || !strings.Contains(err.Error(), "notebook") {
		t.Errorf("must not try this machine instead, got %v", err)
	}
}
