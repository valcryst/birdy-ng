package web

type builderOptionKind uint8

const (
	builderSwitch builderOptionKind = iota + 1
	builderNumber
	builderEnum
	builderASReference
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
)

const (
	chainChoiceRaw      = "raw"
	chainChoiceFunction = "fn:"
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
	{Input: "enforceFirstAS", Group: builderGroupSession, Statement: "enforce first as", Label: "Enforce first AS", Kind: builderSwitch,
		Hint: "Off for route servers, which do not put their own AS first."},
	{Input: "gracefulRestart", Group: builderGroupTransport, Statement: "graceful restart", Label: "Graceful restart", Kind: builderEnum,
		Choices: []string{"on", "off", "aware"}},
	{Input: "holdTime", Group: builderGroupTransport, Statement: "hold time", Label: "Hold time (s)", Kind: builderNumber, Min: 3, Max: 65535, AllowZero: true},
	{Input: "keepaliveTime", Group: builderGroupTransport, Statement: "keepalive time", Label: "Keepalive time (s)", Kind: builderNumber, Min: 1, Max: 65535},
	{Input: "rrClient", Group: builderGroupTransport, Statement: "rr client", Label: "Route reflector client", Kind: builderSwitch},
}

var bgpTemplateChannelOptions = []builderOption{
	{Input: "next_hop_self", Statement: "next hop self", Label: "Next hop self", Kind: builderEnum,
		Choices: []string{"on", "off", "ebgp", "ibgp"}},
	{Input: "keep_filtered", Statement: "import keep filtered", Label: "Keep filtered routes", Kind: builderSwitch,
		Hint: "Keeps rejected routes for show route noexport and filtered."},
}

// builderLimitOff is BIRD's spelling for no limit; it takes no action.
const builderLimitOff = "off"

var builderLimitActions = []string{"warn", "block", "restart", "disable"}

type builderLimitOption struct {
	Input     string
	Statement string
	Label     string
}

var bgpTemplateLimitOptions = []builderLimitOption{
	{Input: "import_limit", Statement: "import limit", Label: "Import limit"},
	{Input: "receive_limit", Statement: "receive limit", Label: "Receive limit"},
	{Input: "export_limit", Statement: "export limit", Label: "Export limit"},
}

type bgpTemplateProfile struct {
	Key    string            `json:"key"`
	Label  string            `json:"label"`
	Fields map[string]string `json:"fields"`
}

// bgpTemplateProfiles only name inputs the session card owns. The page script copies
// them into the form on an explicit click; the server never reads a profile.
var bgpTemplateProfiles = []bgpTemplateProfile{
	{Key: "transit", Label: "Transit provider", Fields: map[string]string{"role": "customer", "enforceFirstAS": "on"}},
	{Key: "route-server", Label: "IX route server", Fields: map[string]string{"role": "rs_client", "enforceFirstAS": "off"}},
	{Key: "peer", Label: "Private or bilateral peer", Fields: map[string]string{"role": "peer", "enforceFirstAS": "on"}},
	{Key: "downstream", Label: "Customer / downstream", Fields: map[string]string{"role": "provider", "enforceFirstAS": "on"}},
	{Key: "ibgp", Label: "Internal iBGP", Fields: map[string]string{"role": "", "enforceFirstAS": ""}},
}
