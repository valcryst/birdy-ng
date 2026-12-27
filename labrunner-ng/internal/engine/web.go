package engine

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/config"
)

const (
	probeTimeout = 3 * time.Second
	// A published range can span thousands of ports.
	maxProbes = 16
)

// endpoint is a published TCP port as the engine reports it.
type endpoint struct {
	bind string
	port int
}

func (c Container) endpoints() []endpoint {
	var out []endpoint
	for _, p := range c.Ports {
		from, to, ok := strings.Cut(p, "->")
		i := strings.LastIndex(from, ":")
		if !ok || i < 0 || !strings.HasSuffix(to, "/tcp") {
			continue
		}
		first, last, isRange := strings.Cut(from[i+1:], "-")
		if !isRange {
			last = first
		}
		a, errA := strconv.Atoi(first)
		b, errB := strconv.Atoi(last)
		if errA != nil || errB != nil {
			continue
		}
		bind := strings.Trim(from[:i], "[]")
		if bind == "::" || bind == "" {
			bind = "0.0.0.0"
		}
		for port := a; port <= b && len(out) < maxProbes; port++ {
			if e := (endpoint{bind, port}); !slices.Contains(out, e) {
				out = append(out, e)
			}
		}
	}
	return out
}

// Published reports whether the container has TCP ports on its host.
func (c Container) Published() bool { return len(c.endpoints()) > 0 }

// Host returns the name of the machine the engine runs on, or "" if it is this
// one. The endpoint of a context does not tell: a tunnel looks like a local
// socket.
func (t *Target) Host(ctx context.Context) (string, error) {
	format := "{{.Name}}"
	if t.Lab.Engine == config.EnginePodman {
		format = "{{if .Host.ServiceIsRemote}}{{.Host.Hostname}}{{end}}"
	}
	name, err := t.Output(ctx, "info", "--format", format)
	if err != nil {
		return "", err
	}
	// Docker Desktop and Podman machines run in a VM that forwards its ports.
	if name == "docker-desktop" || strings.HasPrefix(name, "localhost") {
		return "", nil
	}
	if own, err := os.Hostname(); err == nil && strings.EqualFold(own, name) {
		return "", nil
	}
	return name, nil
}

// WebURLs returns the published ports of c that answer HTTP or HTTPS.
func (t *Target) WebURLs(ctx context.Context, c Container) ([]string, error) {
	ends := c.endpoints()
	if len(ends) == 0 {
		return nil, fmt.Errorf("%s has no published port", c.Service)
	}
	host, err := t.Host(ctx)
	if err != nil {
		return nil, err
	}
	return webURLs(ctx, host, ends)
}

func webURLs(ctx context.Context, host string, ends []endpoint) ([]string, error) {
	urls := make([]string, len(ends))
	errs := make([]error, len(ends))
	var wg sync.WaitGroup
	for i, e := range ends {
		target := e.bind
		ip := net.ParseIP(e.bind)
		switch {
		case ip.IsLoopback() && host != "":
			errs[i] = fmt.Errorf("port %d is only published on %s of %s and cannot be reached from here", e.port, e.bind, host)
			continue
		case ip.IsUnspecified():
			target = cmp.Or(host, "127.0.0.1")
		}
		wg.Go(func() { urls[i], errs[i] = probe(ctx, net.JoinHostPort(target, strconv.Itoa(e.port))) })
	}
	wg.Wait()
	urls = slices.DeleteFunc(urls, func(s string) bool { return s == "" })
	slices.Sort(urls)
	if urls = slices.Compact(urls); len(urls) > 0 {
		return urls, nil
	}
	return nil, errors.Join(errs...)
}

// probe finds out the scheme by asking, because the engine only knows ports.
func probe(ctx context.Context, addr string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	// Labs use self-signed certificates. Nothing is sent but an empty request.
	transport := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DisableKeepAlives: true}
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var last error
	for _, scheme := range []string{"https", "http"} {
		u := url.URL{Scheme: scheme, Host: addr, Path: "/"}
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, u.String(), nil)
		if err != nil {
			return "", err
		}
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			return u.String(), nil
		}
		last = err
	}
	var op *net.OpError
	if errors.As(last, &op) && op.Op == "dial" {
		return "", fmt.Errorf("%s does not answer: %w", addr, op.Err)
	}
	return "", fmt.Errorf("%s is not a web interface", addr)
}
