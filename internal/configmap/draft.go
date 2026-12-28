package configmap

type ChangeKind uint8

const (
	// ChangeUpdate edits a block in place. A rename is an update; the draft type
	// says whether it follows references or refuses a name still in use.
	ChangeUpdate ChangeKind = iota + 1
	ChangeCreate
	ChangeDelete
)

// Draft leaves options with nil pointers unchanged.
type Draft struct {
	RouterID *string

	Peers        []PeerDraft
	BGPTemplates []BGPTemplateDraft
	Policies     []PolicyDraft
	Functions    []FunctionDraft
	PrefixSets   []SetDraft
	ASSets       []SetDraft
	Communities  []CommunityDraft
	StaticRoutes []StaticRouteDraft
	StaticBlocks []StaticBlockDraft `json:",omitempty"`
	RPKIServers  []RPKIServerDraft
	BMPStations  []BMPStationDraft
	Pipes        []PipeDraft
	Internal     []InternalDraft `json:",omitempty"`
}

// PeerDraft rejects removing a switch set by the template: omission would inherit it.
// A new peer goes in the template's file, or in the entry file without a template.
type PeerDraft struct {
	Name string
	Kind ChangeKind

	// SetName renames the declaration head. The updater refuses a name another
	// statement of the config uses: a rename does not follow references.
	SetName *string

	// CloneSource names the protocol bgp block a create copies. Neither the copy's
	// statements nor a secret of the block enter the draft: they are read from the
	// config the draft is applied to, so a clone states no value beyond its name and
	// neighbor.
	CloneSource *string

	// RawBody is the statements between the block's braces as the operator wrote them,
	// and the whole of what a create or an update writes: a draft that carries one
	// beside a field or a clone source is refused instead of dropping one of the two.
	// A nil value leaves the body alone.
	RawBody *string

	// Head is the declaration as the operator wrote it, up to and including the opening
	// brace. It is written instead of a head birdy would render, and names the object by
	// SetName, or by Name without one. A nil value keeps the head.
	Head *string `json:",omitempty"`

	Template    string
	SetTemplate *string
	// LocalAS is only read, for creates stored before LocalASText could name a define.
	LocalAS     *int64
	LocalASText *string `json:",omitempty"`

	Neighbor      *string
	RemoteAS      *int64
	SourceAddress *string
	Password      *string
	// Multihop 0 is a direct session, as in BIRD itself.
	Multihop    *int64
	Description *string `json:",omitempty"`

	// The bool pointers distinguish explicit off from leaving a switch to the template or BIRD default.
	Role             *string
	RequireRoles     *bool
	EnforceFirstAS   *bool
	GracefulRestart  *string
	DeterministicMED *bool
	HoldTime         *int64
	KeepaliveTime    *int64
	Passive          *bool
	BFD              *bool
	RRClient         *bool
	TTLSecurity      *bool
	RSClient         *bool `json:",omitempty"`

	Interface        *string `json:",omitempty"`
	Onlink           *bool   `json:",omitempty"`
	CheckLink        *bool   `json:",omitempty"`
	StrictBind       *bool   `json:",omitempty"`
	FreeBind         *bool   `json:",omitempty"`
	ConnectRetryTime *int64  `json:",omitempty"`
	// RRClusterID is a number, an IPv4 address or the name of a define.
	RRClusterID *string `json:",omitempty"`
	// AllowLocalAS is a count or LocalASUnlimited.
	AllowLocalAS *string `json:",omitempty"`

	// ClearOptions names the options whose own statement an update removes, so the
	// template's value, or BIRD's default, applies again. The names are the ones a
	// refusal reports. A value the same draft states for an option wins.
	ClearOptions []string `json:",omitempty"`

	Channels []ChannelDraft
}

// PipeDraft guards offset-based writes with a file digest: different include
// layouts can expand to the same logical config. A create names a new block
// and uses the entry file when File is empty.
type PipeDraft struct {
	Kind     ChangeKind
	File     string
	FileHash string
	Offset   int
	Name     string
	SetName  *string `json:",omitempty"` // nil keeps the name; an empty string makes the pipe anonymous.
	Body     string

	// Head works like PeerDraft.Head.
	Head *string `json:",omitempty"`
}

type InternalDraft struct {
	Protocol string
	PipeDraft
}

// BGPTemplateDraft keeps source code separate from the peer option model.
// A create can target a config file; an edit preserves the existing declaration head
// unless SetName renames the template.
type BGPTemplateDraft struct {
	Name   string
	Kind   ChangeKind
	File   string
	Parent string
	Body   string

	// SetName renames the template and every BGP block that inherits from it. A rename
	// is refused when the old name appears anywhere else or the new name is taken.
	SetName *string `json:",omitempty"`

	// Head works like PeerDraft.Head.
	Head *string `json:",omitempty"`

	// ExactBody includes the boundary whitespace of an update, unlike older body drafts.
	ExactBody bool `json:",omitempty"`
}

// ChannelDraft overrides only the requested options of an inherited channel. A
// Remove flag deletes the channel's own statement of that option, so the template's
// value, or BIRD's default, applies again; it is never written as an explicit "off"
// or "none", and a draft that removes and sets the same option is refused.
//
// The limits below state BIRD's whole statement: a number or off, and the action taken
// when the limit is hit. An action that is left out keeps the one the channel applies
// today, because BIRD reads the whole statement and would otherwise fall back to its
// default, disable. NextHopSelf is on, off, ibgp or ebgp.
type ChannelDraft struct {
	Family                string
	Present               *bool
	Import                *ChannelFilterRef
	Export                *ChannelFilterRef
	ImportLimit           *int64
	ImportKeepFiltered    bool  // Legacy create flag; old drafts serialized false for unchanged.
	SetImportKeepFiltered *bool `json:",omitempty"`

	ImportLimitAction  *string
	ImportLimitOff     bool
	ReceiveLimit       *int64
	ReceiveLimitAction *string
	ReceiveLimitOff    bool
	ExportLimit        *int64
	ExportLimitAction  *string
	ExportLimitOff     bool

	NextHopSelf *string

	// ImportChain and ExportChain state an inline chain birdy writes for one
	// direction, replacing whatever the channel states there. A draft that carries
	// one beside a filter reference, or beside the removal of the same direction, is
	// refused: the two would write one statement twice.
	ImportChain *ChannelChainDraft
	ExportChain *ChannelChainDraft

	RemoveImport       bool
	RemoveExport       bool
	RemoveImportLimit  bool
	RemoveReceiveLimit bool
	RemoveExportLimit  bool
	RemoveNextHopSelf  bool
	RemoveKeepFiltered bool `json:",omitempty"`
}

type ChannelFilterRef struct {
	Mode FilterMode
	Name string
}

// CanonicalText spells the reference the way a channel option takes it ("all",
// "none" or "filter NAME"), the text the config is written with and a form shows.
// It does not validate: a mode or name ApplyDraft would refuse is spelled as
// given, and a mode that is no reference yields an empty string.
func (r ChannelFilterRef) CanonicalText() string {
	switch r.Mode {
	case FilterAll:
		return "all"
	case FilterNone:
		return "none"
	case FilterNamed:
		return "filter " + r.Name
	}
	return ""
}

// SetDraft replaces the entry list without allowing a change of set kind.
type SetDraft struct {
	Name    string
	Kind    ChangeKind
	Entries []string
	// SetName renames the define and every reference to it.
	SetName string `json:",omitempty"`
}

type CommunityDraft struct {
	Name  string
	Kind  ChangeKind
	Value string
	// SetName renames the define and every reference to it.
	SetName string `json:",omitempty"`
}

// PolicyDraft writes one named BIRD filter. Body is the statements between the
// block's braces exactly as the operator entered them; a create and an update
// carry one, a delete carries none. File is where a create writes the block and
// keeps the default of the entry file when empty; an update replaces the body
// where the filter already stands.
type PolicyDraft struct {
	Name string
	Kind ChangeKind
	File string
	Body *string

	// Structured marks a body birdy renders rather than one an operator wrote, so a
	// create writes it in front of the file's first protocol or template instead of
	// the file's first statement: it names the sets and helpers declared above it.
	Structured      bool
	CloneFrom       string `json:",omitempty"`
	KeepBodyPadding bool   `json:",omitempty"`
	SetName         string `json:",omitempty"`

	// Head works like PeerDraft.Head.
	Head *string `json:",omitempty"`
}

type StaticAction uint8

const (
	// StaticRouteVia routes the prefix to NextHop.
	StaticRouteVia StaticAction = iota + 1

	// StaticRouteBlackhole, StaticRouteUnreachable and StaticRouteProhibit
	// discard the prefix without a next hop.
	StaticRouteBlackhole
	StaticRouteUnreachable
	StaticRouteProhibit

	// StaticRouteReject and StaticRouteDrop are BIRD's aliases for unreachable
	// and blackhole. They stand last because a pending draft stores the value,
	// so a new action must not renumber an existing one.
	StaticRouteReject
	StaticRouteDrop
)

// StaticRouteDraft is a requested change to one route of a protocol static
// block. Prefix identifies the route, so an update keeps it and rewrites action
// and next hop; NextHop is required for StaticRouteVia and refused otherwise.
type StaticRouteDraft struct {
	Protocol string
	Kind     ChangeKind
	Prefix   string
	Action   StaticAction
	NextHop  string
}

// RPKIServerDraft is a requested change to a protocol rpki block and its RTR
// endpoint. An unnamed block, which BIRD accepts, is addressed by an empty name
// when it is the only rpki protocol of the config. NewName adds a name to such a
// block; a block that already states one is not renamed. A create needs a name
// and binds the roa4/roa6 tables the config already declares; it writes neither a
// table declaration nor a filter.
type RPKIServerDraft struct {
	Name string
	Kind ChangeKind

	NewName *string

	Host    *string
	Port    *int64
	Retry   *int64
	Refresh *int64
	Expire  *int64

	// Nil leaves a channel unchanged (or absent on create); an empty string removes it on update.
	ROA4Table *string
	ROA6Table *string
}

// BMPStationDraft is a requested change to a protocol bmp block; Name follows
// the same rule as RPKIServerDraft.Name.
type BMPStationDraft struct {
	Name string
	Kind ChangeKind

	Address       *string
	Port          *int64
	TxBufferLimit *int64

	// PrePolicy and PostPolicy are create-only: a new block states the RIB views it
	// monitors, while an update leaves the monitoring statements as written. A false
	// value is written as the statement's absence, which is BIRD's default.
	PrePolicy  *bool
	PostPolicy *bool
}
