// Package peeringdb looks a network up in PeeringDB by AS number, so the peer
// form can pre-fill the tedious, error-prone fields: max-prefix limits, a name,
// and the IRR AS-SET. It dials out to a third party, so birdy only uses it when
// the operator opts in.
package peeringdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/valcryst/birdy-ng/internal/buildinfo"
)

// Net is the slice of a PeeringDB network record birdy cares about.
type Net struct {
	ASN         int64  `json:"asn"`
	Name        string `json:"name"`
	MaxPrefixV4 int    `json:"maxPrefixV4"`
	MaxPrefixV6 int    `json:"maxPrefixV6"`
	IRRASSet    string `json:"irrAsSet"`
	Website     string `json:"website"`
	Policy      string `json:"policy"`
}

// Client queries the PeeringDB API. BaseURL is overridable so tests can point it
// at a local server.
type Client struct {
	BaseURL string
	http    *http.Client
}

func New() *Client {
	return &Client{BaseURL: "https://www.peeringdb.com/api", http: &http.Client{Timeout: 12 * time.Second}}
}

// maxResponseBytes bounds what Lookup reads. One network's record is a few
// kilobytes, its ports a few hundred at most; the cap keeps a broken or hostile endpoint from making birdy buffer
// an unbounded response in memory on the router.
const maxResponseBytes = 1 << 20

// pdbResponse mirrors the fields birdy reads from GET /net?asn=N.
type pdbResponse struct {
	Data []struct {
		ASN           int64  `json:"asn"`
		Name          string `json:"name"`
		InfoPrefixes4 int    `json:"info_prefixes4"`
		InfoPrefixes6 int    `json:"info_prefixes6"`
		IRRASSet      string `json:"irr_as_set"`
		Website       string `json:"website"`
		Policy        string `json:"policy_general"`
	} `json:"data"`
}

// Lookup returns the PeeringDB record for an AS number, or an error if none
// exists. It never blocks longer than the client timeout.
func (c *Client) Lookup(ctx context.Context, asn int64) (Net, error) {
	var pr pdbResponse
	if err := c.get(ctx, "net", asn, &pr); err != nil {
		return Net{}, err
	}
	if len(pr.Data) == 0 {
		return Net{}, fmt.Errorf("no PeeringDB record for AS%d", asn)
	}
	n := pr.Data[0]
	return Net{ASN: n.ASN, Name: n.Name, MaxPrefixV4: n.InfoPrefixes4, MaxPrefixV6: n.InfoPrefixes6, IRRASSet: n.IRRASSet,
		Website: n.Website, Policy: n.Policy}, nil
}

// Exchange is one port of a network at an internet exchange.
type Exchange struct {
	Name        string `json:"name"`
	IPv4        string `json:"ipaddr4"`
	IPv6        string `json:"ipaddr6"`
	SpeedMbit   int    `json:"speed"`
	RouteServer bool   `json:"is_rs_peer"`
	Operational bool   `json:"operational"`
}

func (c *Client) Exchanges(ctx context.Context, asn int64) ([]Exchange, error) {
	var answer struct {
		Data []Exchange `json:"data"`
	}
	if err := c.get(ctx, "netixlan", asn, &answer); err != nil {
		return nil, err
	}
	slices.SortStableFunc(answer.Data, func(a, b Exchange) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return answer.Data, nil
}

func (c *Client) get(ctx context.Context, object string, asn int64, out any) error {
	if asn < 1 || asn > 4294967295 {
		return fmt.Errorf("peeringdb: invalid ASN %d", asn)
	}
	u := c.BaseURL + "/" + object + "?asn=" + url.QueryEscape(strconv.FormatInt(asn, 10))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "birdy-ng/"+buildinfo.Version)
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("peeringdb: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil // PeeringDB's way to say that the filter matches nothing.
	case http.StatusTooManyRequests:
		return errors.New("peeringdb: too many queries for now, try again in a few minutes")
	default:
		return fmt.Errorf("peeringdb: HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(out); err != nil {
		return fmt.Errorf("peeringdb: decode: %w", err)
	}
	return nil
}
