// Package lookup reads public registries for the Network Lookup page. Every call
// leaves the router, so callers check the operator's switch first.
package lookup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/valcryst/birdy-ng/internal/buildinfo"
)

var errNotFound = errors.New("no record")

// fetchJSON names birdy but not the router or its operator to the service. host is
// the server that answered after any redirect.
func fetchJSON(ctx context.Context, client *http.Client, url string, limit int64, out any) (host string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/rdap+json, application/json")
	req.Header.Set("User-Agent", "birdy-ng/"+buildinfo.Version)
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return "", errNotFound
	case http.StatusTooManyRequests:
		return "", errors.New("too many queries for now, try again in a few minutes")
	default:
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	// One byte more than allowed tells a cut answer from a complete one.
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return "", err
	}
	if int64(len(body)) > limit {
		return "", fmt.Errorf("the answer is larger than %d MB", limit>>20)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return "", fmt.Errorf("unreadable answer: %w", err)
	}
	return resp.Request.URL.Host, nil
}

func newHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout}
}
