// Package configmap projects a parsed BIRD config onto birdy's model.
// ProjectConfig copies values as written and never resolves them; what the
// model cannot carry is reported with its file and line instead of dropped.
// ReadRouterIdentity resolves the local AS a symbol stands for, because a page
// must show that value rather than the name.
package configmap

import "github.com/valcryst/birdy-ng/internal/birdcfg"

// ValueOrigin says where a projected value stands.
type ValueOrigin uint8

const (
	// OriginLocal marks a value the block itself states.
	OriginLocal ValueOrigin = iota + 1

	// OriginInherited marks a value the peer's template states; Span and
	// InheritedFrom point at that statement in the template file.
	OriginInherited

	// OriginUnsupported marks a value the config states and the model has no
	// field for; Reason says why.
	OriginUnsupported

	// OriginIncluded marks a value an included fragment states for the block;
	// Span points into the fragment, so no writer may edit it in place.
	OriginIncluded
)

// ModelValue is one model field as the config writes it: the exact source text,
// empty for a switch that stands alone, never resolved or re-formatted.
type ModelValue struct {
	Value         string
	Origin        ValueOrigin
	Span          birdcfg.Span
	Reason        string
	InheritedFrom string
}

// Projection is birdy's model as read from one parsed config. Slices keep
// config order and Unsupported holds every top-level construct no rubric
// carries.
type Projection struct {
	Settings Settings

	Peers         []BGPSession
	PeerTemplates []BGPSession

	Policies    []Policy
	Functions   []Function
	PrefixSets  []PrefixSet
	ASSets      []ASSet
	Communities []Community

	StaticRoutes []StaticRoute
	RPKIServers  []RPKIServer
	BMPStations  []BMPStation

	Unsupported []UnsupportedConstruct
}

// Settings holds the global values birdy models; RouterID is the only one
// today, the rest appears in Unsupported.
type Settings struct {
	RouterID ModelValue
}

// BGPSession is one protocol bgp or template bgp block. It carries the
// effective value of every field, and its unsupported statements keep the
// peer's own before the template's.
type BGPSession struct {
	Name     string
	Template string
	Span     birdcfg.Span

	Neighbor         ModelValue
	RemoteAS         ModelValue
	LocalAS          ModelValue
	SourceAddress    ModelValue
	Interface        ModelValue
	Description      ModelValue
	Disabled         ModelValue
	Multihop         ModelValue
	Passive          ModelValue
	Password         ModelValue
	Role             ModelValue
	RequireRoles     ModelValue
	EnforceFirstAS   ModelValue
	GracefulRestart  ModelValue
	DeterministicMED ModelValue
	HoldTime         ModelValue
	KeepaliveTime    ModelValue
	BFD              ModelValue
	GTSM             ModelValue
	RRClient         ModelValue
	Onlink           ModelValue
	CheckLink        ModelValue
	StrictBind       ModelValue
	FreeBind         ModelValue
	ConnectRetryTime ModelValue
	RRClusterID      ModelValue
	// AllowLocalAS is LocalASUnlimited for the statement without a number.
	AllowLocalAS ModelValue
	// RSClient makes us a route server toward an external neighbor, independent of Role.
	RSClient ModelValue

	Channels    []Channel
	Unsupported []UnsupportedConstruct

	// InheritanceProblem is empty when the values above are the ones BIRD uses:
	// the session names no template, or its template chain resolves to one
	// unique template per step. Otherwise it says why they may be incomplete
	// (a template missing, defined twice, cyclic, or a head birdy does not
	// read), and a caller that must not write on a guess keeps the session
	// read-only. It is a verdict only; birdy still merges a chain it could resolve.
	InheritanceProblem string

	// head keeps the statement's tokens for a template diagnostic, whose text
	// is the protocol's own head.
	head string

	// policyHidden is set when an include directly in the peer or its template
	// may hide a channel or a policy statement; it keeps the channel verdicts
	// unreliable even for a channel the session does not list.
	policyHidden *UnsupportedConstruct

	// localASRepeated is set when the block that supplies the local AS states it more
	// than once. BIRD keeps the last; the model keeps the first, so a form must show
	// neither as the one in effect.
	localASRepeated bool
}

// FilterMode is what a channel's import or export option says.
type FilterMode uint8

const (
	// FilterUnset means the channel does not state this direction.
	FilterUnset FilterMode = iota

	// FilterAll accepts or announces every route.
	FilterAll

	// FilterNone accepts or announces nothing.
	FilterNone

	// FilterNamed refers to a filter block by name.
	FilterNamed

	// FilterInline includes braced filters and where expressions.
	FilterInline
)

// The projection identifies inline policies without interpreting their rules.
type ChannelFilter struct {
	Mode          FilterMode
	Name          string
	Origin        ValueOrigin
	Span          birdcfg.Span
	Reason        string
	InheritedFrom string
}

// ChannelLimit pairs a number or "off" with the action taken when the limit is hit. An
// empty Action means the statement names none, so BIRD's default, disable, applies.
type ChannelLimit struct {
	Value  ModelValue
	Action ModelValue
}

var limitKeys = map[string][]string{
	"import":  {"import", "limit"},
	"receive": {"receive", "limit"},
	"export":  {"export", "limit"},
}

// Channel is one ipv4 or ipv6 channel. A local channel overrides the template's
// options one by one; it does not replace the channel.
type Channel struct {
	Family string
	Span   birdcfg.Span

	Table              ModelValue
	Import             ChannelFilter
	Export             ChannelFilter
	NextHop            ModelValue
	ImportLimit        ChannelLimit
	ReceiveLimit       ChannelLimit
	ExportLimit        ChannelLimit
	ImportKeepFiltered ModelValue
	// ImportTable is the BGP Adj-RIB-In switch, not the routing table in Table.
	ImportTable ModelValue

	// ImportPolicy and ExportPolicy judge the effective policy statement of each
	// direction; Import and Export carry the value, these say whether birdy may
	// treat it as the whole truth.
	ImportPolicy PolicyBlock
	ExportPolicy PolicyBlock

	Unsupported []UnsupportedConstruct
}

func (c Channel) LimitFor(direction string) ChannelLimit {
	switch direction {
	case "import":
		return c.ImportLimit
	case "receive":
		return c.ReceiveLimit
	case "export":
		return c.ExportLimit
	}
	return ChannelLimit{}
}

// Policy is one named filter block. Its body is arbitrary filter code, so it
// stays in the config and is reported as unsupported instead of translated.
type Policy struct {
	Name string
	Span birdcfg.Span
	Body UnsupportedConstruct
	// Text is the body between the braces as the file writes it, so the page that
	// edits a filter shows the code it will replace rather than a rendering of it.
	Text string
	// A block rebuilt from Name and Text alone would lose locals and comments.
	Header FilterHeader
}

// Function is one named function block. Signature is everything between the name
// and the opening brace (parameters, return type, local variable declarations), as
// written; Text is the body between the braces. Neither is translated, so a typed or
// parameterized function reads like any other.
type Function struct {
	Name      string
	Span      birdcfg.Span
	Signature string
	Text      string
	Body      UnsupportedConstruct

	inferredBool bool
}

// SetEntry is one element of a prefix or AS set, exactly as written.
type SetEntry struct {
	Value string
	Span  birdcfg.Span
}

// PrefixSet is a define whose value is a bracketed list of prefixes.
type PrefixSet struct {
	Name    string
	Span    birdcfg.Span
	Entries []SetEntry
}

// ASSet is a define whose value is a bracketed list of AS numbers or ranges.
type ASSet struct {
	Name    string
	Span    birdcfg.Span
	Entries []SetEntry
}

// Community is a define holding a single regular or large community tuple.
type Community struct {
	Name string
	Span birdcfg.Span
	// Value is the tuple as written, comments and hex spellings included.
	Value ModelValue
	// Fields are the tuple's number tokens in order, with comments and
	// whitespace excluded; a field may be decimal or 0x hex.
	Fields []string
}

// StaticRoute is one route of a static protocol. birdy's static model has no
// table, so Table is OriginUnsupported when the protocol declares one.
type StaticRoute struct {
	Protocol string
	Family   string
	Table    ModelValue
	Prefix   ModelValue
	Action   ModelValue
	NextHop  ModelValue
	Span     birdcfg.Span

	Unsupported []UnsupportedConstruct
}

type RPKIChannel struct {
	Span           birdcfg.Span
	Table          ModelValue
	Problem        string
	RemovalProblem string
}

type RPKIServer struct {
	Name string
	Span birdcfg.Span

	Host    ModelValue
	Port    ModelValue
	Retry   ModelValue
	Refresh ModelValue
	Expire  ModelValue
	ROA4    RPKIChannel
	ROA6    RPKIChannel
	// ASPA is projected for display; the updater never writes it.
	ASPA RPKIChannel

	// StandalonePort marks a Port set outside the remote statement, where the updater
	// does not rewrite it.
	StandalonePort bool
	sshTransport   bool
	inheritsParent bool

	Unsupported []UnsupportedConstruct
}

// BMPStation is one protocol bmp block and the collector it streams to.
type BMPStation struct {
	Name string
	Span birdcfg.Span

	Address       ModelValue
	Port          ModelValue
	PrePolicy     ModelValue
	PostPolicy    ModelValue
	TxBufferLimit ModelValue

	Unsupported []UnsupportedConstruct
}
