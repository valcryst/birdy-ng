package birdcfg

// The option lists hold the corpus keys plus each protocol's documented options; a
// key that is missing is reported as unknown instead of swallowed, because a missing
// key is visible and an extra one is not.
type protocolType uint8

const (
	protocolUnknown protocolType = iota
	protocolBFD
	protocolBGP
	protocolBMP
	protocolDevice
	protocolDirect
	protocolKernel
	protocolOSPF
	protocolPipe
	protocolRAdv
	protocolRPKI
	protocolStatic
)

func protocolTypeNamed(name string) protocolType {
	return protocolNames[name]
}

var protocolNames = map[string]protocolType{
	"bfd":    protocolBFD,
	"bgp":    protocolBGP,
	"bmp":    protocolBMP,
	"device": protocolDevice,
	"direct": protocolDirect,
	"kernel": protocolKernel,
	"ospf":   protocolOSPF,
	"pipe":   protocolPipe,
	"radv":   protocolRAdv,
	"rpki":   protocolRPKI,
	"static": protocolStatic,
}

var protocolKindName = map[protocolType]string{
	protocolBFD:    "protocol bfd",
	protocolBGP:    "protocol bgp",
	protocolBMP:    "protocol bmp",
	protocolDevice: "protocol device",
	protocolDirect: "protocol direct",
	protocolKernel: "protocol kernel",
	protocolOSPF:   "protocol ospf",
	protocolPipe:   "protocol pipe",
	protocolRAdv:   "protocol radv",
	protocolRPKI:   "protocol rpki",
	protocolStatic: "protocol static",
}

// Every protocol accepts these channel openers, so they are not repeated in each list.
var channelDeclarationKeys = []string{"ipv4", "ipv6", "roa4", "roa6", "flow4", "flow6", "aspa", "eth", "evpn", "vpn4", "vpn6", "mpls"}

var bgpChannelDeclarationKeys = []string{
	"ipv4", "ipv6", "ipv4 multicast", "ipv6 multicast", "ipv4 mpls", "ipv6 mpls",
	"vpn4 mpls", "vpn6 mpls", "vpn4 multicast", "vpn6 multicast", "flow4", "flow6", "evpn", "mpls", "neighbors",
}

func BGPChannelNames() []string {
	return append([]string(nil), bgpChannelDeclarationKeys...)
}

var bgpChannelOptionKeys = []string{
	"aigp", "cost", "domain", "export in", "export settle time", "export table", "graceful restart",
	"import table", "label policy", "label range", "long lived graceful restart", "long lived stale time", "mandatory",
	"max long lived stale time", "min long lived stale time", "missing lladdr",
	"next hop prefer local", "require add paths", "require extended next hop", "validate",
}

var bgpSessionOptionKeys = []string{
	"disable rx", "dynamic name", "dynamic name digits", "igp metric", "interface", "interface range",
	"med metric", "start delay time",
}

var mplsChannelOptionKeys = []string{"domain", "label policy", "label range"}

var channelOptionKeys = []string{
	"add paths", "advertise hostname", "base table", "debug", "default bgp_local_pref",
	"default bgp_med", "export", "export filter", "export keep filtered",
	"export limit", "extended next hop", "free bind", "gateway", "igp table",
	"import", "import filter", "import keep filtered", "import limit",
	"interpret communities", "link local next hop format", "next hop address",
	"next hop keep", "next hop prefer global", "next hop self", "optional",
	"preference", "receive limit", "rpki reload", "secondary", "strict bind", "table",
}

// BIRD takes these in every protocol.
var commonProtocolKeys = []string{
	"debug", "description", "disabled", "hostname", "mrtdump", "restart time",
	"router id", "thread group", "vrf",
}

var protocolOptionKeys = map[protocolType][]string{
	protocolBFD: {
		"accept", "authentication", "express thread group", "idle tx interval",
		"interface", "min rx interval", "min tx interval", "multihop", "multiplier",
		"neighbor", "passive", "strict bind", "zero udp6 checksum rx",
	},
	protocolBGP: {
		"add paths", "advertise hostname", "aigp", "allow as sets",
		"allow bgp_local_pref", "allow bgp_med", "allow local as",
		"authentication", "base table", "bfd", "capabilities", "check link",
		"confederation", "confederation member", "connect delay time",
		"connect retry time", "default bgp_local_pref", "default bgp_med",
		"deterministic med", "direct", "disable after cease", "disable after error",
		"enable as4", "enable enhanced route refresh", "enable extended messages",
		"enable route refresh", "enforce first as", "error forget time",
		"error wait time", "export settle time", "free bind", "graceful restart",
		"graceful restart time", "hold time", "igp table",
		"interpret communities", "keepalive time", "keys",
		"link local next hop format", "local", "local as", "local role",
		"long lived graceful restart", "long lived stale time",
		"max graceful restart time", "max long lived stale time",
		"min graceful restart time", "min hold time", "min keepalive time",
		"min long lived stale time", "multihop", "neighbor", "next hop address",
		"next hop keep", "next hop prefer global", "next hop self", "onlink",
		"passive", "password", "path metric", "prefer older", "preference",
		"require add paths", "require as4", "require enhanced route refresh",
		"require extended messages", "require extended next hop",
		"require graceful restart", "require hostname",
		"require long lived graceful restart", "require roles",
		"require route refresh", "rr client", "rr cluster id", "rs client",
		"secondary", "send hold time", "setkey", "source address",
		"startup hold time", "strict bind", "ttl security", "tx size warning",
		"validate",
	},
	protocolBMP: {
		"local address", "monitoring", "station", "system description", "system name",
		"tx buffer limit", "tx interval",
	},
	protocolDevice: {
		"interface", "scan time",
	},
	protocolDirect: {
		"check link", "interface",
	},
	protocolKernel: {
		"graceful restart", "kernel table", "learn", "merge paths", "metric",
		"netlink rx buffer", "persist", "scan time",
	},
	protocolOSPF: {
		"area", "authentication", "bfd", "check link", "default cost", "default cost2",
		"default nssa", "ecmp", "ecmp weight", "external", "graceful restart",
		"graceful restart time", "instance id", "link lsa suppression",
		"merge external", "networks", "nssa", "password", "preference", "rfc1583compat",
		"rfc5838", "rx buffer", "stub router", "summary", "tick", "translator",
		"translator stability", "ttl security", "tx class", "tx length", "virtual link",
		"vpn pe",
	},
	protocolPipe: {
		"export", "export filter", "export in", "export limit", "import",
		"import filter", "import in", "import keep filtered", "import limit",
		"max generation", "peer table", "preference", "receive limit", "rpki reload",
		"table",
	},
	protocolRAdv: radvOptionKeys,
	protocolRPKI: {
		"authentication", "bird private key", "expire", "ignore max length",
		"local address", "max version", "min version", "password", "port", "refresh",
		"remote", "remote public key", "retry", "transport", "user",
	},
	protocolStatic: {
		"bfd", "check link", "igp table", "neighbors", "route",
	},
}

var ospfAreaOptionKeys = []string{
	"authentication", "default cost", "default cost2", "default nssa",
	"external", "interface", "networks", "nssa", "password", "stub", "stub cost",
	"stubnet", "summary", "translator", "translator stability", "virtual link",
}

var ospfInterfaceOptionKeys = []string{
	"authentication", "bfd", "check link", "cost", "dead", "dead count", "ecmp weight", "hello",
	"link lsa suppression", "neighbors", "password", "passwords", "poll", "priority", "ptp address",
	"ptp netmask", "real broadcast", "retransmit", "rx buffer", "strict nonbroadcast", "stub",
	"transmit delay", "ttl security", "tx class", "tx dscp", "tx length", "tx priority", "type", "wait",
}

// BIRD also takes these on the protocol itself, where they serve as the default for
// its interfaces.
var radvOptionKeys = []string{
	"current hop limit", "custom option", "default lifetime", "default preference",
	"dnssl", "interface", "link mtu", "managed", "max ra interval", "min delay",
	"min ra interval", "ns", "other config", "prefix", "prefix linger time",
	"propagate routes", "rdnss", "reachable time", "retrans timer",
	"route lifetime", "route linger time", "route preference", "router discovery", "skip",
	"solicited ra unicast", "trigger",
}

var radvPrefixOptionKeys = []string{"autonomous", "onlink", "pd preferred", "preferred lifetime", "skip", "valid lifetime"}
