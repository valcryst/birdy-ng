package lookup

import (
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

type Kind string

const (
	KindAS     Kind = "asn"
	KindASSet  Kind = "as-set"
	KindPrefix Kind = "prefix"
)

type Query struct {
	Kind   Kind
	Text   string // normalized, as shown and linked
	ASN    int64
	Prefix netip.Prefix
	// Set is the AS-SET without the registry that Text may name, as in RIPE::AS-SET.
	Set string
}

// An AS-SET is one or more AS numbers and AS- names joined by colons, at least one
// of them a name (RFC 2622).
var asSetRe = regexp.MustCompile(`^(?:[A-Z][A-Z0-9-]{0,30}::)?(?:AS[0-9]+:)*AS-[A-Z0-9_-]+(?::AS(?:[0-9]+|-[A-Z0-9_-]+))*$`)

func ParseQuery(text string) (Query, bool) {
	text = strings.ToUpper(strings.TrimSpace(text))
	if len(text) > 128 {
		return Query{}, false
	}
	if asn, err := strconv.ParseInt(strings.TrimPrefix(text, "AS"), 10, 64); err == nil {
		if asn < 1 || asn > 4294967295 {
			return Query{}, false
		}
		return Query{Kind: KindAS, Text: "AS" + strconv.FormatInt(asn, 10), ASN: asn}, true
	}
	if asSetRe.MatchString(text) {
		_, set, named := strings.Cut(text, "::")
		if !named {
			set = text
		}
		return Query{Kind: KindASSet, Text: text, Set: set}, true
	}
	prefix, err := netip.ParsePrefix(text)
	if err != nil {
		addr, addrErr := netip.ParseAddr(text)
		if addrErr != nil || addr.Zone() != "" {
			return Query{}, false
		}
		prefix = netip.PrefixFrom(addr, addr.BitLen())
	}
	prefix = prefix.Masked()
	return Query{Kind: KindPrefix, Text: prefix.String(), Prefix: prefix}, true
}
