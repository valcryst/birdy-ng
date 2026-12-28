package lookup

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultIRRExplorerURL = "https://irrexplorer.nlnog.net"
	irrExplorerLimit      = 32 << 20
)

// IRRExplorer reads the JSON its own web page uses. That interface is undocumented,
// so anything missing from an answer is left out rather than treated as an error.
type IRRExplorer struct {
	BaseURL string
	http    *http.Client
}

func NewIRRExplorer(baseURL string) *IRRExplorer {
	return &IRRExplorer{BaseURL: cmp.Or(baseURL, DefaultIRRExplorerURL), http: newHTTPClient(75 * time.Second)}
}

type Severity int

const (
	SeveritySuccess Severity = iota
	SeverityInfo
	SeverityWarning
	SeverityDanger
)

func (s Severity) String() string {
	return [...]string{"success", "info", "warning", "danger"}[s]
}

func (s Severity) Label() string {
	return [...]string{"good", "note", "warning", "problem"}[s]
}

type RoutedPrefix struct {
	Prefix     string
	BGPOrigins []int64
	IRR        []RouteObjects
	ROAs       []ROA
	Severity   Severity
	Messages   []string
}

type RouteObjects struct {
	Source string
	ASNs   []int64
}

type ROA struct {
	ASN       int64
	MaxLength int
}

type rawPrefix struct {
	Prefix     string  `json:"prefix"`
	BGPOrigins []int64 `json:"bgpOrigins"`
	RPKIRoutes []struct {
		ASN       int64 `json:"asn"`
		MaxLength int   `json:"rpkiMaxLength"`
	} `json:"rpkiRoutes"`
	IRRRoutes map[string][]struct {
		ASN int64 `json:"asn"`
	} `json:"irrRoutes"`
	Category string `json:"categoryOverall"`
	Messages []struct {
		Text string `json:"text"`
	} `json:"messages"`
}

func (r rawPrefix) routed() RoutedPrefix {
	p := RoutedPrefix{Prefix: r.Prefix, BGPOrigins: r.BGPOrigins}
	for _, source := range slices.Sorted(maps.Keys(r.IRRRoutes)) {
		objects := RouteObjects{Source: source}
		for _, route := range r.IRRRoutes[source] {
			objects.ASNs = append(objects.ASNs, route.ASN)
		}
		p.IRR = append(p.IRR, objects)
	}
	for _, roa := range r.RPKIRoutes {
		p.ROAs = append(p.ROAs, ROA{roa.ASN, roa.MaxLength})
	}
	for _, message := range r.Messages {
		p.Messages = append(p.Messages, message.Text)
	}
	switch r.Category {
	case "success":
		p.Severity = SeveritySuccess
	case "warning":
		p.Severity = SeverityWarning
	case "danger":
		p.Severity = SeverityDanger
	default:
		p.Severity = SeverityInfo
	}
	return p
}

// Trouble comes first, so a cut table still shows it.
func routedPrefixes(raw []rawPrefix) []RoutedPrefix {
	out := make([]RoutedPrefix, 0, len(raw))
	for _, r := range raw {
		out = append(out, r.routed())
	}
	slices.SortStableFunc(out, func(a, b RoutedPrefix) int { return cmp.Compare(b.Severity, a.Severity) })
	return out
}

type ASPrefixes struct {
	Origin []RoutedPrefix
	// Overlaps are prefixes of other networks that cover or lie within Origin.
	Overlaps []RoutedPrefix
}

func (c *IRRExplorer) AS(ctx context.Context, asn int64) (ASPrefixes, error) {
	var answer struct {
		Origin   []rawPrefix `json:"directOrigin"`
		Overlaps []rawPrefix `json:"overlaps"`
	}
	if err := c.get(ctx, "/api/prefixes/asn/AS"+strconv.FormatInt(asn, 10), &answer); err != nil {
		return ASPrefixes{}, err
	}
	return ASPrefixes{Origin: routedPrefixes(answer.Origin), Overlaps: routedPrefixes(answer.Overlaps)}, nil
}

func (c *IRRExplorer) Prefix(ctx context.Context, prefix netip.Prefix) ([]RoutedPrefix, error) {
	var answer []rawPrefix
	if err := c.get(ctx, "/api/prefixes/prefix/"+prefix.String(), &answer); err != nil {
		return nil, err
	}
	return routedPrefixes(answer), nil
}

type SourceSets struct {
	Source string
	Sets   []string
}

// MemberOf lists the AS-SETs that name target directly, by registry.
func (c *IRRExplorer) MemberOf(ctx context.Context, target string) ([]SourceSets, error) {
	var answer struct {
		Sets map[string][]string `json:"setsPerIrr"`
	}
	if err := c.get(ctx, "/api/sets/member-of/as-set/"+url.PathEscape(target), &answer); err != nil {
		return nil, err
	}
	var out []SourceSets
	for _, source := range slices.Sorted(maps.Keys(answer.Sets)) {
		sets := slices.Clone(answer.Sets[source])
		slices.Sort(sets)
		out = append(out, SourceSets{source, sets})
	}
	return out, nil
}

type SetMembers struct {
	Name    string   `json:"name"`
	Source  string   `json:"source"`
	Depth   int      `json:"depth"`
	Members []string `json:"members"`
}

// Expand returns the set itself first, then the sets below it by depth.
func (c *IRRExplorer) Expand(ctx context.Context, set string) ([]SetMembers, error) {
	var answer []SetMembers
	if err := c.get(ctx, "/api/sets/expand/"+url.PathEscape(set), &answer); err != nil {
		return nil, err
	}
	slices.SortStableFunc(answer, func(a, b SetMembers) int { return cmp.Compare(a.Depth, b.Depth) })
	return answer, nil
}

type SourceAge struct {
	Source  string
	Updated time.Time
}

// StaleSources lists the registries whose copy is older than age. Their missing
// objects may exist by now.
func (c *IRRExplorer) StaleSources(ctx context.Context, age time.Duration) ([]SourceAge, error) {
	var answer struct {
		LastUpdate struct {
			IRR map[string]string `json:"irr"`
		} `json:"last_update"`
	}
	if err := c.get(ctx, "/api/metadata/", &answer); err != nil {
		return nil, err
	}
	var out []SourceAge
	for _, source := range slices.Sorted(maps.Keys(answer.LastUpdate.IRR)) {
		stamp := strings.Replace(answer.LastUpdate.IRR[source], " ", "T", 1)
		if updated, err := time.Parse(time.RFC3339, stamp); err == nil && time.Since(updated) > age {
			out = append(out, SourceAge{source, updated})
		}
	}
	return out, nil
}

func (c *IRRExplorer) get(ctx context.Context, path string, out any) error {
	_, err := fetchJSON(ctx, c.http, strings.TrimSuffix(c.BaseURL, "/")+path, irrExplorerLimit, out)
	if errors.Is(err, errNotFound) {
		return errors.New("IRR Explorer does not answer this query")
	}
	if err != nil {
		return fmt.Errorf("IRR Explorer: %w", err)
	}
	return nil
}
