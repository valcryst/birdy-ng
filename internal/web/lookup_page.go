package web

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/valcryst/birdy-ng/internal/configmap"
	"github.com/valcryst/birdy-ng/internal/lookup"
	"github.com/valcryst/birdy-ng/internal/peeringdb"
	"github.com/valcryst/birdy-ng/internal/store"
)

const (
	lookupPrefixRows = 300
	lookupMemberRows = 500
	// Registries update every few hours; one this far behind has a problem.
	staleRegistryAge = 3 * 24 * time.Hour
)

type lookupPageView struct {
	Active   string
	ReadOnly bool
	Input    string
	Query    lookup.Query
	Err      string
	Panels   []lookupPanel
	// Off names the services that could answer this query but are switched off.
	Off     []string
	Actions lookupActions
}

type lookupPanel struct {
	Title string
	Src   string
}

// lookupActions are the forms a result can be taken to. They exist in Adaptive only:
// the native forms take no prefilled values.
type lookupActions struct {
	Peer bool
	Sets bool
}

type lookupResult struct {
	Err     string
	Query   lookup.Query
	Actions lookupActions

	Net       *peeringdb.Net
	ASSets    []string
	Exchanges []lookupExchange

	Registration *lookup.Registration

	Prefixes []lookupPrefixTable
	MemberOf []lookup.SourceSets
	Sets     []lookupSet
	Stale    []lookup.SourceAge
	// Partial is what could not be loaded beside a usable main answer.
	Partial []string
}

type lookupExchange struct {
	peeringdb.Exchange
	Addresses []lookupAddress
}

type lookupAddress struct {
	Address string
	// Peer is the session that already has this neighbor address.
	Peer string
}

type lookupPrefixTable struct {
	Title string
	Empty string
	Rows  []lookup.RoutedPrefix
	Total int
}

type lookupSet struct {
	lookup.SetMembers
	Total int
}

func (e lookupExchange) Speed() string {
	switch {
	case e.SpeedMbit <= 0:
		return ""
	case e.SpeedMbit%1000 == 0:
		return strconv.Itoa(e.SpeedMbit/1000) + " Gbit/s"
	}
	return strconv.Itoa(e.SpeedMbit) + " Mbit/s"
}

func (s *Server) handleLookupPage(w http.ResponseWriter, r *http.Request) {
	v := lookupPageView{Active: "lookup", ReadOnly: s.readOnly, Input: strings.TrimSpace(r.URL.Query().Get("q"))}
	if v.Input == "" {
		render(w, s.log, "lookup.html", v)
		return
	}
	query, ok := lookup.ParseQuery(v.Input)
	if !ok {
		v.Err = "Enter an AS number, an AS-SET such as AS-EXAMPLE, or a prefix."
		render(w, s.log, "lookup.html", v)
		return
	}
	v.Query, v.Input = query, query.Text
	v.Actions = s.lookupActions()
	allowed := s.lookupServices()
	for _, service := range []struct {
		title, path string
		on          bool
		kinds       []lookup.Kind
	}{
		{"PeeringDB", "peeringdb", allowed.PeeringDB, []lookup.Kind{lookup.KindAS}},
		{"Registration and contacts", "registration", allowed.RDAP, []lookup.Kind{lookup.KindAS}},
		{"IRR Explorer", "irr", allowed.IRRExplorer, []lookup.Kind{lookup.KindAS, lookup.KindASSet, lookup.KindPrefix}},
	} {
		for _, kind := range service.kinds {
			if kind != query.Kind {
				continue
			}
			if service.on {
				v.Panels = append(v.Panels, lookupPanel{service.title, "/lookup/" + service.path + "?q=" + url.QueryEscape(query.Text)})
			} else {
				v.Off = append(v.Off, service.title)
			}
		}
	}
	render(w, s.log, "lookup.html", v)
}

func (s *Server) lookupActions() lookupActions {
	settings, ok, err := s.store.GetSettings()
	if err != nil || !ok || settings.ConfigMode != store.ConfigModeAdaptive || s.readOnly {
		return lookupActions{}
	}
	return lookupActions{Peer: true, Sets: s.irrEnabled()}
}

func (s *Server) handleLookupPeeringDB(w http.ResponseWriter, r *http.Request) {
	s.lookupFragment(w, r, "lookup-peeringdb", lookup.KindAS, s.lookupServices().PeeringDB, s.lookUpPeeringDB)
}

func (s *Server) handleLookupRegistration(w http.ResponseWriter, r *http.Request) {
	s.lookupFragment(w, r, "lookup-registration", lookup.KindAS, s.lookupServices().RDAP, s.lookUpRegistration)
}

func (s *Server) handleLookupIRR(w http.ResponseWriter, r *http.Request) {
	s.lookupFragment(w, r, "lookup-irr", "", s.lookupServices().IRRExplorer, s.lookUpIRR)
}

func (s *Server) lookupFragment(w http.ResponseWriter, r *http.Request, template string, kind lookup.Kind, on bool,
	run func(context.Context, lookup.Query) (lookupResult, error)) {
	query, ok := lookup.ParseQuery(r.URL.Query().Get("q"))
	if !ok || (kind != "" && query.Kind != kind) {
		http.Error(w, "unknown query", http.StatusBadRequest)
		return
	}
	var result lookupResult
	if !on {
		result.Err = "This service is switched off under Settings, Lookups."
	} else {
		var err error
		result, err = s.lookupCache.get(template+" "+query.Text, func() (lookupResult, error) { return run(r.Context(), query) })
		if err != nil {
			result = lookupResult{Err: err.Error()}
		}
	}
	result.Query = query
	result.Actions = s.lookupActions()
	if result.Exchanges != nil {
		result.Exchanges = markConfiguredPeers(result.Exchanges, s.neighborNames())
	}
	render(w, s.log, template, result)
}

func (s *Server) lookUpPeeringDB(ctx context.Context, query lookup.Query) (lookupResult, error) {
	network, err := s.peeringDBClient().Lookup(ctx, query.ASN)
	if err != nil {
		return lookupResult{}, err
	}
	result := lookupResult{Net: &network, Exchanges: []lookupExchange{}}
	// The field is free text and may name several sets.
	for _, name := range strings.FieldsFunc(network.IRRASSet, func(r rune) bool { return r == ' ' || r == ',' || r == ';' }) {
		if set, ok := lookup.ParseQuery(name); ok && set.Kind == lookup.KindASSet {
			result.ASSets = append(result.ASSets, set.Text)
		}
	}
	exchanges, err := s.peeringDBClient().Exchanges(ctx, query.ASN)
	if err != nil {
		result.Partial = append(result.Partial, "The exchanges could not be loaded: "+err.Error())
	}
	for _, exchange := range exchanges {
		result.Exchanges = append(result.Exchanges, lookupExchange{Exchange: exchange})
	}
	return result, nil
}

func (s *Server) lookUpRegistration(ctx context.Context, query lookup.Query) (lookupResult, error) {
	registration, err := s.rdap.AS(ctx, query.ASN)
	return lookupResult{Registration: &registration}, err
}

func (s *Server) lookUpIRR(ctx context.Context, query lookup.Query) (lookupResult, error) {
	client := lookup.NewIRRExplorer(s.lookupServices().IRRExplorerURL)
	var result lookupResult
	var target string
	switch query.Kind {
	case lookup.KindAS:
		target = query.Text
		prefixes, err := client.AS(ctx, query.ASN)
		if err != nil {
			return result, err
		}
		result.Prefixes = []lookupPrefixTable{
			newLookupPrefixTable("Prefixes of "+query.Text, "No BGP route, IRR object or ROA names this AS as origin.", prefixes.Origin),
		}
		if len(prefixes.Overlaps) != 0 {
			result.Prefixes = append(result.Prefixes, newLookupPrefixTable("Overlapping prefixes", "", prefixes.Overlaps))
		}
	case lookup.KindASSet:
		target = query.Set
		sets, err := client.Expand(ctx, query.Set)
		if err != nil {
			return result, err
		}
		if len(sets) == 0 {
			return result, fmt.Errorf("no registry has an AS-SET named %s", query.Set)
		}
		for _, set := range sets {
			row := lookupSet{SetMembers: set, Total: len(set.Members)}
			row.Members = set.Members[:min(len(set.Members), lookupMemberRows)]
			result.Sets = append(result.Sets, row)
		}
	case lookup.KindPrefix:
		prefixes, err := client.Prefix(ctx, query.Prefix)
		if err != nil {
			return result, err
		}
		result.Prefixes = []lookupPrefixTable{
			newLookupPrefixTable("Prefixes in and around "+query.Text, "No BGP route, IRR object or ROA covers this prefix.", prefixes),
		}
	}
	if target != "" {
		sets, err := client.MemberOf(ctx, target)
		if err != nil {
			result.Partial = append(result.Partial, "The AS-SETs that name it could not be loaded: "+err.Error())
		}
		result.MemberOf = sets
	}
	stale, err := client.StaleSources(ctx, staleRegistryAge)
	if err != nil {
		result.Partial = append(result.Partial, "The age of the registry data is unknown: "+err.Error())
	}
	result.Stale = stale
	return result, nil
}

func newLookupPrefixTable(title, empty string, rows []lookup.RoutedPrefix) lookupPrefixTable {
	return lookupPrefixTable{Title: title, Empty: empty, Rows: rows[:min(len(rows), lookupPrefixRows)], Total: len(rows)}
}

func (s *Server) neighborNames() map[netip.Addr]string {
	names := map[netip.Addr]string{}
	if !s.lookupActions().Peer {
		return names
	}
	source, err := s.readAdaptiveConfig()
	if err != nil {
		return names
	}
	for _, peer := range configmap.ProjectConfig(source.parsed).Peers {
		if addr, err := netip.ParseAddr(peer.Neighbor.Value); err == nil {
			names[addr.WithZone("")] = peer.Name
		}
	}
	return names
}

// markConfiguredPeers copies, since the rows come from the shared cache.
func markConfiguredPeers(exchanges []lookupExchange, names map[netip.Addr]string) []lookupExchange {
	out := make([]lookupExchange, 0, len(exchanges))
	for _, exchange := range exchanges {
		exchange.Addresses = nil
		for _, text := range []string{exchange.IPv4, exchange.IPv6} {
			if addr, err := netip.ParseAddr(text); err == nil {
				exchange.Addresses = append(exchange.Addresses, lookupAddress{addr.String(), names[addr]})
			}
		}
		out = append(out, exchange)
	}
	return out
}

const (
	lookupCacheAge  = 10 * time.Minute
	lookupCacheSize = 64
)

// lookupCache keeps a reload or a click back from asking the services again.
// PeeringDB counts repeated anonymous queries against the address.
type lookupCache struct {
	mu      sync.Mutex
	entries map[string]lookupCacheEntry
}

type lookupCacheEntry struct {
	result lookupResult
	at     time.Time
}

func (c *lookupCache) get(key string, load func() (lookupResult, error)) (lookupResult, error) {
	c.mu.Lock()
	entry, ok := c.entries[key]
	c.mu.Unlock()
	if ok && time.Since(entry.at) < lookupCacheAge {
		return entry.result, nil
	}
	result, err := load()
	// Half an answer is shown but not kept, so a reload can complete it.
	if err != nil || len(result.Partial) != 0 {
		return result, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil || len(c.entries) >= lookupCacheSize {
		c.entries = map[string]lookupCacheEntry{}
	}
	c.entries[key] = lookupCacheEntry{result, time.Now()}
	return result, nil
}

func (c *lookupCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = nil
}
