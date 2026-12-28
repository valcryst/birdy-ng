package lookup

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	rdapBootstrapURL = "https://data.iana.org/rdap/asn.json"
	rdapLimit        = 4 << 20
	bootstrapAge     = 24 * time.Hour
)

var registryNames = map[string]string{
	"rdap.afrinic.net": "AFRINIC",
	"rdap.apnic.net":   "APNIC",
	"rdap.arin.net":    "ARIN",
	"rdap.db.ripe.net": "RIPE NCC",
	"rdap.lacnic.net":  "LACNIC",
}

// RDAP finds the registry responsible for an AS number through IANA's list, so the
// five RIRs need no code of their own.
type RDAP struct {
	BootstrapURL string
	http         *http.Client

	mu      sync.Mutex
	ranges  []rdapRange
	fetched time.Time
}

type rdapRange struct {
	low, high int64
	base      string
}

type Registration struct {
	ASN      int64
	Name     string
	Registry string
	Holder   string
	Contacts []Contact
}

type Contact struct {
	Handle string
	Name   string
	Roles  []string
	Emails []string
	Phones []string
}

func NewRDAP() *RDAP {
	return &RDAP{BootstrapURL: rdapBootstrapURL, http: newHTTPClient(20 * time.Second)}
}

type rdapEntity struct {
	Handle   string       `json:"handle"`
	Roles    []string     `json:"roles"`
	VCard    []any        `json:"vcardArray"`
	Entities []rdapEntity `json:"entities"`
}

func (c *RDAP) AS(ctx context.Context, asn int64) (Registration, error) {
	base, err := c.server(ctx, asn)
	if err != nil {
		return Registration{}, err
	}
	var answer struct {
		Name     string       `json:"name"`
		Entities []rdapEntity `json:"entities"`
	}
	host, err := fetchJSON(ctx, c.http, strings.TrimSuffix(base, "/")+"/autnum/"+strconv.FormatInt(asn, 10), rdapLimit, &answer)
	if errors.Is(err, errNotFound) {
		return Registration{}, fmt.Errorf("the registry has no record of AS%d", asn)
	}
	if err != nil {
		return Registration{}, fmt.Errorf("RDAP: %w", err)
	}
	reg := Registration{ASN: asn, Name: answer.Name, Registry: cmp.Or(registryNames[host], host)}
	for _, entity := range answer.Entities {
		reg.add(entity)
		// ARIN hangs the abuse desk below the organisation. Below any other entity
		// stand the people behind a role, whom nobody needs to see here.
		if slices.Contains(entity.Roles, "registrant") {
			for _, nested := range entity.Entities {
				reg.add(nested)
			}
		}
	}
	return reg, nil
}

func (r *Registration) add(entity rdapEntity) {
	contact := entity.contact()
	// RIPE lists its maintainers as registrants. They have no name of their own and
	// reach nobody.
	if contact.Name == "" || (contact.Name == contact.Handle && len(contact.Emails)+len(contact.Phones) == 0) {
		return
	}
	if r.Holder == "" && slices.Contains(contact.Roles, "registrant") {
		r.Holder = contact.Name
	}
	for i := range r.Contacts {
		if r.Contacts[i].Handle != contact.Handle {
			continue
		}
		for _, role := range contact.Roles {
			if !slices.Contains(r.Contacts[i].Roles, role) {
				r.Contacts[i].Roles = append(r.Contacts[i].Roles, role)
			}
		}
		return
	}
	r.Contacts = append(r.Contacts, contact)
}

// contact reads a jCard (RFC 7095): ["vcard", [[name, params, type, value], ...]].
func (e rdapEntity) contact() Contact {
	c := Contact{Handle: e.Handle, Roles: slices.Clone(e.Roles)}
	if len(e.VCard) < 2 {
		return c
	}
	properties, _ := e.VCard[1].([]any)
	for _, raw := range properties {
		property, _ := raw.([]any)
		if len(property) < 4 {
			continue
		}
		name, _ := property[0].(string)
		value, _ := property[3].(string)
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		switch name {
		case "fn":
			c.Name = value
		case "email":
			c.Emails = append(c.Emails, value)
		case "tel":
			c.Phones = append(c.Phones, strings.TrimPrefix(value, "tel:"))
		}
	}
	return c
}

func (c *RDAP) server(ctx context.Context, asn int64) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.fetched) > bootstrapAge {
		ranges, err := c.bootstrap(ctx)
		switch {
		case err == nil:
			c.ranges, c.fetched = ranges, time.Now()
		case c.ranges == nil: // An outdated list still knows nearly every AS.
			return "", fmt.Errorf("list of registries: %w", err)
		}
	}
	for _, r := range c.ranges {
		if r.low <= asn && asn <= r.high {
			return r.base, nil
		}
	}
	return "", fmt.Errorf("no registry is responsible for AS%d", asn)
}

func (c *RDAP) bootstrap(ctx context.Context) ([]rdapRange, error) {
	var list struct {
		Services [][][]string `json:"services"`
	}
	if _, err := fetchJSON(ctx, c.http, c.BootstrapURL, rdapLimit, &list); err != nil {
		return nil, err
	}
	var ranges []rdapRange
	for _, service := range list.Services {
		if len(service) < 2 {
			continue
		}
		at := slices.IndexFunc(service[1], func(base string) bool { return strings.HasPrefix(base, "https://") })
		if at < 0 {
			continue
		}
		for _, span := range service[0] {
			first, last, ok := strings.Cut(span, "-")
			if !ok {
				last = first
			}
			low, lowErr := strconv.ParseInt(first, 10, 64)
			high, highErr := strconv.ParseInt(last, 10, 64)
			if lowErr == nil && highErr == nil {
				ranges = append(ranges, rdapRange{low, high, service[1][at]})
			}
		}
	}
	if len(ranges) == 0 {
		return nil, errors.New("the answer names no registry")
	}
	return ranges, nil
}
