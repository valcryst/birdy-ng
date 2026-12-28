package web

type builderOptionKind uint8

const (
	builderSwitch builderOptionKind = iota + 1
	builderNumber
	builderEnum
	builderASReference
	builderSymbol
	builderAddress
	// builderText is written as a quoted string.
	builderText
	builderRouterID
	builderASCount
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
)

// builderOption is one BIRD statement of the form "<Statement> <value>;". The
// empty choice is always offered and writes nothing, so an untouched form never
// states an option BIRD would otherwise default.
type builderOption struct {
	Input     string
	Statement string
	Label     string
	Kind      builderOptionKind
	Choices   []string
	Min, Max  int64
	// AllowZero admits 0 below Min, for options where BIRD reads 0 as "off".
	AllowZero bool
}

const (
	sourceAddressInput = "sourceAddress"
	allowLocalASInput  = "allowLocalAS"
)

var builderSwitchChoices = []string{"on", "off"}

var bgpTemplateSessionOptions = []builderOption{
	{Input: "localAS", Statement: "local as", Label: "Local AS", Kind: builderASReference},
	{Input: "role", Statement: "local role", Label: "BGP role (RFC 9234)", Kind: builderEnum,
		Choices: []string{"provider", "rs_server", "rs_client", "customer", "peer"}},
	{Input: "requireRoles", Statement: "require roles", Label: "Require roles", Kind: builderSwitch},
	{Input: "multihop", Statement: "multihop", Label: "Multihop TTL", Kind: builderNumber, Min: 1, Max: 255},
	{Input: "passive", Statement: "passive", Label: "Passive", Kind: builderSwitch},
	{Input: "ttlSecurity", Statement: "ttl security", Label: "TTL security", Kind: builderSwitch},
	{Input: "bfd", Statement: "bfd", Label: "BFD", Kind: builderSwitch},
	{Input: "deterministicMed", Statement: "deterministic med", Label: "Deterministic MED", Kind: builderSwitch},
	{Input: "enforceFirstAS", Statement: "enforce first as", Label: "Enforce first AS", Kind: builderSwitch},
	{Input: "gracefulRestart", Statement: "graceful restart", Label: "Graceful restart", Kind: builderEnum,
		Choices: []string{"on", "off", "aware"}},
	{Input: "holdTime", Statement: "hold time", Label: "Hold time (s)", Kind: builderNumber, Min: 3, Max: 65535, AllowZero: true},
	{Input: "keepaliveTime", Statement: "keepalive time", Label: "Keepalive time (s)", Kind: builderNumber, Min: 1, Max: 65535},
	{Input: "rrClient", Statement: "rr client", Label: "RR client", Kind: builderSwitch},
	{Input: "rsClient", Statement: "rs client", Label: "RS client", Kind: builderSwitch},
	{Input: sourceAddressInput, Statement: "source address", Label: "Source address", Kind: builderAddress},
	{Input: "interface", Statement: "interface", Label: "Interface", Kind: builderText},
	{Input: "onlink", Statement: "onlink", Label: "Onlink", Kind: builderSwitch},
	{Input: "checkLink", Statement: "check link", Label: "Check link", Kind: builderSwitch},
	{Input: "strictBind", Statement: "strict bind", Label: "Strict bind", Kind: builderSwitch},
	{Input: "freeBind", Statement: "free bind", Label: "Free bind", Kind: builderSwitch},
	{Input: "connectRetryTime", Statement: "connect retry time", Label: "Connect retry time (s)", Kind: builderNumber, Min: 1, Max: 65535},
	{Input: "rrClusterID", Statement: "rr cluster id", Label: "RR cluster ID", Kind: builderRouterID},
	{Input: allowLocalASInput, Statement: "allow local as", Label: "Allow local AS", Kind: builderASCount},
}

var bgpTemplateChannelOptions = []builderOption{
	{Input: "table", Statement: "table", Label: "Routing table", Kind: builderSymbol},
	{Input: "next_hop_address", Statement: "next hop address", Label: "Next hop address", Kind: builderAddress},
	{Input: "next_hop_self", Statement: "next hop self", Label: "Next hop self", Kind: builderEnum,
		Choices: nextHopSelfChoices},
	{Input: "keep_filtered", Statement: "import keep filtered", Label: "Keep filtered routes", Kind: builderSwitch},
}

// builderLimitOff is BIRD's spelling for no limit; it takes no action.
const builderLimitOff = "off"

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
	Direction string
}

var bgpTemplateLimitOptions = []builderLimitOption{
	{Input: "import_limit", Statement: "import limit", Direction: "import"},
	{Input: "receive_limit", Statement: "receive limit", Direction: "receive"},
	{Input: "export_limit", Statement: "export limit", Direction: "export"},
}
