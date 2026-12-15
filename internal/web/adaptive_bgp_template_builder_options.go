package web

type builderOptionKind uint8

const (
	builderSwitch builderOptionKind = iota + 1
	builderNumber
	builderEnum
	builderASReference
	builderSymbol
	builderAddress
)

const (
	builderGroupSession   = "session"
	builderGroupTransport = "transport"
)

const (
	builderModeBuilder = "builder"
	builderModeSource  = "source"
)

const (
	directionModeUnset  = ""
	directionModeNone   = "none"
	directionModeAll    = "all"
	directionModeFilter = "filter"
	directionModeChain  = "chain"
	directionModeSource = "source"
)

// builderOption is one BIRD statement of the form "<Statement> <value>;". The
// empty choice is always offered and writes nothing, so an untouched form never
// states an option BIRD would otherwise default.
type builderOption struct {
	Input     string
	Statement string
	Label     string
	Hint      string
	Group     string
	Kind      builderOptionKind
	Choices   []string
	Min, Max  int64
	// AllowZero admits 0 below Min, for options where BIRD reads 0 as "off".
	AllowZero bool
}

var builderSwitchChoices = []string{"on", "off"}

var bgpTemplateSessionOptions = []builderOption{
	{Input: "localAS", Group: builderGroupSession, Statement: "local as", Label: "Local AS", Kind: builderASReference,
		Hint: "A number or a define such as OWNAS. Leave empty when each peer states its own."},
	{Input: "role", Group: builderGroupSession, Statement: "local role", Label: "BGP role (RFC 9234)", Kind: builderEnum,
		Choices: []string{"provider", "rs_server", "rs_client", "customer", "peer"},
		Hint:    "Our side of the relationship. A transit provider sells us transit, so we are the customer there. Not valid on iBGP sessions."},
	{Input: "requireRoles", Group: builderGroupSession, Statement: "require roles", Label: "Require roles", Kind: builderSwitch,
		Hint: "On makes the session fail when the neighbor sends no role. Needs a role."},
	{Input: "multihop", Group: builderGroupTransport, Statement: "multihop", Label: "Multihop TTL", Kind: builderNumber, Min: 1, Max: 255,
		Hint: "Empty for a directly connected neighbor."},
	{Input: "passive", Group: builderGroupTransport, Statement: "passive", Label: "Passive", Kind: builderSwitch},
	{Input: "ttlSecurity", Group: builderGroupTransport, Statement: "ttl security", Label: "TTL security (GTSM)", Kind: builderSwitch},
	{Input: "bfd", Group: builderGroupTransport, Statement: "bfd", Label: "BFD", Kind: builderSwitch,
		Hint: "A multihop session with BFD needs a local address, which a peer supplies."},
	{Input: "deterministicMed", Group: builderGroupSession, Statement: "deterministic med", Label: "Deterministic MED", Kind: builderSwitch},
	{Input: "enforceFirstAS", Group: builderGroupSession, Statement: "enforce first as", Label: "Enforce first AS", Kind: builderSwitch,
		Hint: "Off for route servers, which do not put their own AS first."},
	{Input: "gracefulRestart", Group: builderGroupTransport, Statement: "graceful restart", Label: "Graceful restart", Kind: builderEnum,
		Choices: []string{"on", "off", "aware"}},
	{Input: "holdTime", Group: builderGroupTransport, Statement: "hold time", Label: "Hold time (s)", Kind: builderNumber, Min: 3, Max: 65535, AllowZero: true},
	{Input: "keepaliveTime", Group: builderGroupTransport, Statement: "keepalive time", Label: "Keepalive time (s)", Kind: builderNumber, Min: 1, Max: 65535},
	{Input: "rrClient", Group: builderGroupTransport, Statement: "rr client", Label: "Route reflector client", Kind: builderSwitch},
}

var bgpTemplateChannelOptions = []builderOption{
	{Input: "table", Statement: "table", Label: "Routing table", Kind: builderSymbol},
	{Input: "next_hop_address", Statement: "next hop address", Label: "Next hop address", Kind: builderAddress},
	{Input: "next_hop_self", Statement: "next hop self", Label: "Next hop self", Kind: builderEnum,
		Choices: nextHopSelfChoices},
	{Input: "keep_filtered", Statement: "import keep filtered", Label: "Keep filtered routes", Kind: builderSwitch,
		Hint: "Keeps rejected routes for show route noexport and filtered."},
}

// builderLimitOff is BIRD's spelling for no limit; it takes no action.
const builderLimitOff = "off"

var builderLimitActions = []string{"warn", "block", "restart", "disable"}

// bgpTemplateChannelOptionAllowed reports whether BIRD's grammar takes the option on
// this channel: neighbors and mpls parse the generic channel_item only, so the
// BGP-specific next hop statements would be a syntax error there.
func bgpTemplateChannelOptionAllowed(family, input string) bool {
	switch input {
	case "next_hop_address", "next_hop_self":
		return family != "neighbors" && family != "mpls"
	}
	return true
}

func bgpTemplateChannelOptionsFor(family string) []builderOption {
	if family != "neighbors" && family != "mpls" {
		return bgpTemplateChannelOptions
	}
	options := make([]builderOption, 0, len(bgpTemplateChannelOptions))
	for _, option := range bgpTemplateChannelOptions {
		if bgpTemplateChannelOptionAllowed(family, option.Input) {
			options = append(options, option)
		}
	}
	return options
}

func builderChannelOptionProblem(family string, option builderOption) string {
	return "BIRD does not accept " + option.Statement + " on the " + family + " channel."
}

type builderLimitOption struct {
	Input     string
	Statement string
	Label     string
}

var bgpTemplateLimitOptions = []builderLimitOption{
	{Input: "import_limit", Statement: "import limit", Label: "import limit"},
	{Input: "receive_limit", Statement: "receive limit", Label: "receive limit"},
	{Input: "export_limit", Statement: "export limit", Label: "export limit"},
}
