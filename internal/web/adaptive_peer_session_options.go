package web

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const (
	peerSessionInternal = "ibgp"
	peerSessionExternal = "ebgp"
)

// peerSessionSpec ties one BIRD option to its form input, the model value behind it and
// the draft slot it is written to. Exactly one of flag, text and number is set.
type peerSessionSpec struct {
	option builderOption
	// field is the name configmap reports and clears the option by.
	field string
	group string
	// hint has to fit on one line beside the control; everything longer goes into help.
	hint string
	help string
	// applies names the only kind of session BIRD accepts the option on.
	applies string
	// needs is the input that has to carry a value before this option makes sense.
	needs string

	model  func(configmap.BGPSession) configmap.ModelValue
	flag   func(*configmap.PeerDraft) **bool
	text   func(*configmap.PeerDraft) **string
	number func(*configmap.PeerDraft) **int64
}

// The order is the one validation and the audit row report the options in.
var peerSessionSpecs = []peerSessionSpec{
	{option: templateSessionOption("role"), field: "role", group: "relationship", applies: peerSessionExternal,
		hint:  "Our role toward the neighbor. eBGP only.",
		help:  "BGP role of this eBGP session per RFC 9234: provider, customer, peer, rs_server or rs_client. BIRD uses the OTC attribute to mark routes and filter route leaks.",
		model: func(s configmap.BGPSession) configmap.ModelValue { return s.Role },
		text:  func(d *configmap.PeerDraft) **string { return &d.Role }},
	{option: templateSessionOption("requireRoles"), field: "require roles", group: "relationship", applies: peerSessionExternal, needs: "role",
		hint:  "Strict mode of RFC 9234.",
		help:  "Requires a BGP role from the neighbor too; the session is not established unless both sides have one. Default: off.",
		model: func(s configmap.BGPSession) configmap.ModelValue { return s.RequireRoles },
		flag:  func(d *configmap.PeerDraft) **bool { return &d.RequireRoles }},
	{option: templateSessionOption("enforceFirstAS"), field: "enforce first as", group: "handling", applies: peerSessionExternal,
		hint:  "Leave it off toward route servers. eBGP only.",
		help:  "Rejects routes whose first (leftmost) AS is not the neighbor's AS. Valid on eBGP only; leave it off for route servers, whose paths do not start with their own AS. Default: off.",
		model: func(s configmap.BGPSession) configmap.ModelValue { return s.EnforceFirstAS },
		flag:  func(d *configmap.PeerDraft) **bool { return &d.EnforceFirstAS }},
	{option: templateSessionOption("deterministicMed"), field: "deterministic med", group: "handling",
		hint:  "Default: off.",
		help:  "Implements the full RFC 4271 route selection, independent of arrival order. BIRD's default compares routes one by one, so results can depend on arrival order. Slower, and incompatible with sorted tables. Default: off.",
		model: func(s configmap.BGPSession) configmap.ModelValue { return s.DeterministicMED },
		flag:  func(d *configmap.PeerDraft) **bool { return &d.DeterministicMED }},
	{option: templateSessionOption("holdTime"), field: "hold time", group: "timers",
		hint:   "Default: 240. 0 turns keepalives off.",
		help:   "Seconds proposed in the OPEN message. The negotiated hold time is the lower of this value and the neighbor's; 0 disables keepalives. Default: 240.",
		model:  func(s configmap.BGPSession) configmap.ModelValue { return s.HoldTime },
		number: func(d *configmap.PeerDraft) **int64 { return &d.HoldTime }},
	{option: templateSessionOption("keepaliveTime"), field: "keepalive time", group: "timers",
		hint:   "Default: a third of the hold time.",
		help:   "Seconds between keepalive messages. BIRD scales it to the negotiated hold time; default is one third of the hold time.",
		model:  func(s configmap.BGPSession) configmap.ModelValue { return s.KeepaliveTime },
		number: func(d *configmap.PeerDraft) **int64 { return &d.KeepaliveTime }},
	{option: templateSessionOption("gracefulRestart"), field: "graceful restart", group: "timers",
		hint:  "Default: aware.",
		help:  "Aware announces support for restarting neighbors but does not permit a local restart; on also allows this router to restart gracefully, which needs matching graceful restart settings in the other protocols. Off disables the mechanism. Default: aware.",
		model: func(s configmap.BGPSession) configmap.ModelValue { return s.GracefulRestart },
		text:  func(d *configmap.PeerDraft) **string { return &d.GracefulRestart }},
	{option: templateSessionOption("passive"), field: "passive", group: "reachability",
		hint:  "Wait for the neighbor to open the connection.",
		model: func(s configmap.BGPSession) configmap.ModelValue { return s.Passive },
		flag:  func(d *configmap.PeerDraft) **bool { return &d.Passive }},
	{option: templateSessionOption("bfd"), field: "bfd", group: "reachability",
		hint:  "Needs a protocol bfd in the config.",
		help:  "Uses BFD to detect a dead neighbor faster and restarts the session when BFD fails. Needs a protocol bfd in the config; multihop sessions, including iBGP by default, also need a source address.",
		model: func(s configmap.BGPSession) configmap.ModelValue { return s.BFD },
		flag:  func(d *configmap.PeerDraft) **bool { return &d.BFD }},
	{option: templateSessionOption("ttlSecurity"), field: "ttl security", group: "security",
		hint:  "GTSM, RFC 5082. Both ends must use it.",
		help:  "GTSM (RFC 5082): ignores received packets whose TTL is lower than expected: 255 for direct sessions, 256 minus the hop count for multihop. Set the exact hop count with multihop.",
		model: func(s configmap.BGPSession) configmap.ModelValue { return s.GTSM },
		flag:  func(d *configmap.PeerDraft) **bool { return &d.TTLSecurity }},
	{option: templateSessionOption("rrClient"), field: "rr client", group: "relationship", applies: peerSessionInternal,
		hint:  "iBGP only.",
		help:  "BIRD acts as a route reflector and treats this iBGP neighbor as a client. Default: off.",
		model: func(s configmap.BGPSession) configmap.ModelValue { return s.RRClient },
		flag:  func(d *configmap.PeerDraft) **bool { return &d.RRClient }},
	{option: templateSessionOption("rsClient"), field: "rs client", group: "relationship", applies: peerSessionExternal,
		hint:  "eBGP only.",
		help:  "BIRD acts as a route server for this eBGP neighbor: it does not prepend its own AS to the AS path and keeps MED. Default: off.",
		model: configmap.BGPSession.EffectiveRSClient,
		flag:  func(d *configmap.PeerDraft) **bool { return &d.RSClient }},
	{option: templateSessionOption("interface"), field: "interface", group: "reachability",
		hint:  "Direct sessions only.",
		help:  "Interface of the session. Needed for IPv6 link-local addresses and for onlink; not possible on multihop sessions, which iBGP uses by default.",
		model: func(s configmap.BGPSession) configmap.ModelValue { return unquotedValue(s.Interface) },
		text:  func(d *configmap.PeerDraft) **string { return &d.Interface }},
	{option: templateSessionOption("onlink"), field: "onlink", group: "reachability",
		hint:  "Default: off. Needs an interface.",
		help:  "Starts the session without waiting for the neighbor's subnet to appear on an interface; next hops of its routes become onlink too. Needs an interface unless the session is passive. Direct sessions only, so iBGP also needs multihop set to direct. Default: off.",
		model: func(s configmap.BGPSession) configmap.ModelValue { return s.Onlink },
		flag:  func(d *configmap.PeerDraft) **bool { return &d.Onlink }},
	{option: templateSessionOption("checkLink"), field: "check link", group: "reachability",
		hint:  "Default: on for direct sessions.",
		help:  "Shuts the session down as soon as the interface loses its link. Direct sessions only. Default: on for direct sessions, off for multihop.",
		model: func(s configmap.BGPSession) configmap.ModelValue { return s.CheckLink },
		flag:  func(d *configmap.PeerDraft) **bool { return &d.CheckLink }},
	{option: templateSessionOption("strictBind"), field: "strict bind", group: "reachability",
		hint:  "Set it on all BGP sessions or on none.",
		help:  "Binds the listening socket to the source address and interface instead of all addresses, so one of the two has to be set. Sockets bound to one address and to all addresses collide: use it on all sessions with the same address family and local port, or on none. Default: off.",
		model: func(s configmap.BGPSession) configmap.ModelValue { return s.StrictBind },
		flag:  func(d *configmap.PeerDraft) **bool { return &d.StrictBind }},
	{option: templateSessionOption("freeBind"), field: "free bind", group: "reachability",
		hint:  "Default: off.",
		help:  "Lets the listening socket bind to an address no interface has yet (IP_FREEBIND). Sessions that share a listening socket should use the same value. Default: off.",
		model: func(s configmap.BGPSession) configmap.ModelValue { return s.FreeBind },
		flag:  func(d *configmap.PeerDraft) **bool { return &d.FreeBind }},
	{option: templateSessionOption("connectRetryTime"), field: "connect retry time", group: "timers",
		hint:   "Default: 120.",
		help:   "Seconds to wait before retrying a failed attempt to connect. Default: 120.",
		model:  func(s configmap.BGPSession) configmap.ModelValue { return s.ConnectRetryTime },
		number: func(d *configmap.PeerDraft) **int64 { return &d.ConnectRetryTime }},
	{option: templateSessionOption("rrClusterID"), field: "rr cluster id", group: "relationship", needs: "rrClient",
		hint:  "Default: the router ID.",
		help:  "Cluster ID this route reflector uses to detect loops, as an IPv4 address or a number. Route reflectors of one cluster need the same value. Default: the router ID.",
		model: func(s configmap.BGPSession) configmap.ModelValue { return s.RRClusterID },
		text:  func(d *configmap.PeerDraft) **string { return &d.RRClusterID }},
	{option: templateSessionOption(allowLocalASInput), field: "allow local as", group: "handling",
		hint:  "How often our own AS may be in the path. Default: 0.",
		help:  "BIRD rejects routes with the local AS in the AS path. This sets how many occurrences are allowed. The value unlimited writes the option without a number, which turns the check off; prevent loops by other means then. Default: 0.",
		model: func(s configmap.BGPSession) configmap.ModelValue { return s.AllowLocalAS },
		text:  func(d *configmap.PeerDraft) **string { return &d.AllowLocalAS }},
	{option: builderOption{Input: "description", Statement: "description", Label: "Description", Kind: builderText},
		field: "description", group: "general",
		model: func(s configmap.BGPSession) configmap.ModelValue { return unquotedValue(s.Description) },
		text:  func(d *configmap.PeerDraft) **string { return &d.Description }},
}

func unquotedValue(value configmap.ModelValue) configmap.ModelValue {
	value.Value = strings.Trim(value.Value, `"`)
	return value
}

func templateSessionOption(input string) builderOption {
	at := slices.IndexFunc(bgpTemplateSessionOptions, func(option builderOption) bool { return option.Input == input })
	return bgpTemplateSessionOptions[at]
}

func (s peerSessionSpec) staged(draft *configmap.PeerDraft) (string, bool) {
	switch {
	case s.flag != nil:
		if held := *s.flag(draft); held != nil {
			return adaptiveOnOffText(*held), true
		}
	case s.number != nil:
		if held := *s.number(draft); held != nil {
			return strconv.FormatInt(*held, 10), true
		}
	default:
		if held := *s.text(draft); held != nil {
			return *held, true
		}
	}
	return "", false
}

func (s peerSessionSpec) set(draft *configmap.PeerDraft, value string) string {
	switch {
	case s.flag != nil:
		on := value == "on"
		*s.flag(draft) = &on
	case s.number != nil:
		number, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return "Enter a whole number."
		}
		*s.number(draft) = &number
	default:
		*s.text(draft) = &value
	}
	return ""
}

func (s peerSessionSpec) keepStaged(merged *configmap.PeerDraft, staged configmap.PeerDraft) {
	switch {
	case s.flag != nil:
		*s.flag(merged) = keepStagedValue(*s.flag(&staged), *s.flag(merged))
	case s.number != nil:
		*s.number(merged) = keepStagedValue(*s.number(&staged), *s.number(merged))
	default:
		*s.text(merged) = keepStagedValue(*s.text(&staged), *s.text(merged))
	}
}

// mergePeerSessionOptions keeps a clear and a value for one option from standing side by
// side: whichever the newer change carries replaces what the draft held.
func mergePeerSessionOptions(merged *configmap.PeerDraft, staged configmap.PeerDraft) {
	cleared := slices.Clone(merged.ClearOptions)
	keep := func(field string, stated bool) {
		if !stated && slices.Contains(staged.ClearOptions, field) && !slices.Contains(cleared, field) {
			cleared = append(cleared, field)
		}
	}
	for _, spec := range peerSessionSpecs {
		_, stated := spec.staged(merged)
		keep(spec.field, stated)
		if !slices.Contains(cleared, spec.field) {
			spec.keepStaged(merged, staged)
		}
	}
	keep(multihopField, merged.Multihop != nil)
	if !slices.Contains(cleared, multihopField) {
		merged.Multihop = keepStagedValue(staged.Multihop, merged.Multihop)
	}
	keep(localASField, merged.LocalASText != nil)
	if !slices.Contains(cleared, localASField) {
		merged.LocalASText = keepStagedValue(staged.LocalASText, merged.LocalASText)
	}
	merged.ClearOptions = cleared
}

func adaptivePeerSessionUnchanged(change configmap.PeerDraft) bool {
	return len(change.ClearOptions) == 0 && !slices.ContainsFunc(peerSessionSpecs, func(spec peerSessionSpec) bool {
		_, stated := spec.staged(&change)
		return stated
	})
}

func adaptivePeerSessionAudit(change configmap.PeerDraft) string {
	message := ""
	for _, spec := range peerSessionSpecs {
		if value, stated := spec.staged(&change); stated {
			message += " " + spec.field + " " + value
		}
	}
	for _, field := range change.ClearOptions {
		message += " " + field + " removed"
	}
	return message
}

func adaptiveOnOffText(value bool) string {
	if value {
		return "on"
	}
	return "off"
}

// The query is ignored, so a link cannot turn a session option on.
func adaptivePeerSessionValues(r *http.Request) map[string]string {
	values := make(map[string]string, len(peerSessionSpecs))
	for _, spec := range peerSessionSpecs {
		values[spec.option.Input] = strings.TrimSpace(r.PostFormValue(spec.option.Input))
	}
	return values
}

// adaptivePeerSessionForm is the session part of the edit page. Values holds what the
// block itself states, Base what applies without that statement.
type adaptivePeerSessionForm struct {
	Values   map[string]string
	Base     map[string]string
	Notes    map[string]string
	Editable map[string]bool
	// Included marks a Base that an included file states, which no template changes.
	Included map[string]bool
}

func (f adaptivePeerSessionForm) effective(input string) string {
	if f.Values[input] != "" {
		return f.Values[input]
	}
	return f.Base[input]
}

const adaptiveStagedNote = "Staged in the pending draft."

func adaptivePeerSessionFormOf(peer configmap.BGPSession, templates []configmap.BGPSession, staged configmap.PeerDraft, canSave bool) adaptivePeerSessionForm {
	form := adaptivePeerSessionForm{
		Values:   map[string]string{},
		Base:     peerTemplateValues(templates, peer.Template),
		Notes:    map[string]string{},
		Editable: map[string]bool{},
		Included: map[string]bool{},
	}
	for _, spec := range peerSessionSpecs {
		input := spec.option.Input
		form.Editable[input] = canSave
		value := spec.model(peer)
		switch value.Origin {
		case configmap.OriginLocal:
			form.Values[input] = value.Value
		case configmap.OriginIncluded:
			form.Base[input] = value.Value
			form.Included[input] = true
			form.Notes[input] = "An included file sets " + value.Value + "."
		case configmap.OriginUnsupported:
			form.Values[input] = value.Value
			form.Notes[input] = "Read-only: " + value.Reason + "."
			form.Editable[input] = false
			continue
		}
		if held, stated := spec.staged(&staged); stated {
			form.Values[input], form.Notes[input] = held, adaptiveStagedNote
		} else if slices.Contains(staged.ClearOptions, spec.field) {
			form.Values[input], form.Notes[input] = "", adaptiveStagedNote
		}
	}
	return form
}

// peerTemplateValues are the options one template supplies, keyed by form input. A
// template the config declares twice or whose chain is unresolved supplies none, because
// the value BIRD would use is unknown.
func peerTemplateValues(templates []configmap.BGPSession, name string) map[string]string {
	values := map[string]string{}
	matches := adaptiveNewPeerTemplates(templates, name)
	if name == "" || len(matches) != 1 || matches[0].InheritanceProblem != "" {
		return values
	}
	for _, spec := range peerSessionSpecs {
		if value := spec.model(matches[0]); value.Origin != configmap.OriginUnsupported && value.Value != "" {
			values[spec.option.Input] = value.Value
		}
	}
	if hops := matches[0].Multihop; hops.Origin != configmap.OriginUnsupported && hops.Value != "" {
		values[multihopField] = hops.Value
	}
	if source := matches[0].SourceAddress; source.Origin != configmap.OriginUnsupported && source.Value != "" {
		values[sourceAddressInput] = source.Value
	}
	templateChannelValues(matches[0], values)
	return values
}

func adaptivePeerSessionChanges(r *http.Request, v *adaptivePeerFormView, change *configmap.PeerDraft) bool {
	posted := adaptivePeerSessionValues(r)
	valid := true
	for _, spec := range peerSessionSpecs {
		input := spec.option.Input
		value, shown := posted[input], v.Session.Values[input]
		if !v.Session.Editable[input] || !r.PostForm.Has(input) || adaptivePeerSessionSame(spec.option, value, shown) {
			continue
		}
		v.Session.Values[input] = value
		if value == "" {
			change.ClearOptions = append(change.ClearOptions, spec.field)
			continue
		}
		problem := spec.option.problem(value)
		if problem == "" {
			problem = spec.set(change, value)
		}
		if problem != "" {
			v.Errs[input] = problem
			valid = false
		}
	}
	for input, problem := range adaptivePeerSessionProblems(adaptiveEditSessionFacts(v, *change)) {
		if v.Errs[input] == "" {
			v.Errs[input] = problem
			valid = false
		}
	}
	return valid
}

// A number is compared by value, so another decimal spelling of a config number changes
// nothing.
func adaptivePeerSessionSame(option builderOption, posted, shown string) bool {
	if posted == shown {
		return true
	}
	if option.Kind != builderNumber {
		return false
	}
	postedNumber, err := strconv.ParseInt(posted, 10, 64)
	if err != nil {
		return false
	}
	shownNumber, err := strconv.ParseInt(shown, 10, 64)
	return err == nil && postedNumber == shownNumber
}

type adaptivePeerSessionFacts struct {
	// Kind is empty when the AS pair does not settle whether the session is internal.
	Kind string
	// Value is the value in force for one input: the block's own, or the template's.
	Value func(input string) string
	// RoleKnown is false when a template may supply a role the form does not read.
	RoleKnown bool
}

// adaptivePeerSessionProblems refuses what BIRD rejects for a combination of options.
func adaptivePeerSessionProblems(facts adaptivePeerSessionFacts) map[string]string {
	problems := map[string]string{}
	if facts.Value("requireRoles") == "on" && facts.RoleKnown && facts.Value("role") == "" {
		problems["requireRoles"] = "Require roles needs a BGP role."
	}
	if keep, hold, ok := adaptiveSessionTimers(facts); ok && keep > hold {
		problems["keepaliveTime"] = "A keepalive time cannot exceed the hold time."
	}
	for _, spec := range peerSessionSpecs {
		value := facts.Value(spec.option.Input)
		if spec.applies == "" || facts.Kind == "" || facts.Kind == spec.applies || value == "" || value == "off" {
			continue
		}
		if spec.applies == peerSessionExternal {
			problems[spec.option.Input] = spec.option.Label + " is valid on an eBGP session only, and this peer has the same local and remote AS."
		} else {
			problems[spec.option.Input] = spec.option.Label + " is valid on an iBGP session only, and this peer has different local and remote AS numbers."
		}
	}
	return problems
}

func adaptiveEditSessionFacts(v *adaptivePeerFormView, change configmap.PeerDraft) adaptivePeerSessionFacts {
	remote := v.RemoteAS
	if change.RemoteAS != nil {
		remote = strconv.FormatInt(*change.RemoteAS, 10)
	}
	return adaptivePeerSessionFacts{
		Kind:      peerSessionKind(v.LocalAS, remote, v.SessionContext.ASN),
		Value:     v.Session.effective,
		RoleKnown: v.Template == "" || v.Session.effective("role") != "",
	}
}

// peerSessionKind reads the AS pair through the config's defines. Two equal names are
// the same AS even when the config does not say which.
func peerSessionKind(local, remote string, defines map[string]int64) string {
	if local == "" || remote == "" {
		return ""
	}
	if local == remote {
		return peerSessionInternal
	}
	left, leftKnown := peerASNumber(local, defines)
	right, rightKnown := peerASNumber(remote, defines)
	switch {
	case !leftKnown || !rightKnown:
		return ""
	case left == right:
		return peerSessionInternal
	}
	return peerSessionExternal
}

func peerASNumber(text string, defines map[string]int64) (int64, bool) {
	if number, err := strconv.ParseInt(text, 10, 64); err == nil {
		return number, true
	}
	number, known := defines[text]
	return number, known
}

func adaptiveSessionTimers(facts adaptivePeerSessionFacts) (keep, hold int64, ok bool) {
	hold, err := strconv.ParseInt(facts.Value("holdTime"), 10, 64)
	if err != nil {
		return 0, 0, false
	}
	keep, err = strconv.ParseInt(facts.Value("keepaliveTime"), 10, 64)
	return keep, hold, err == nil
}
