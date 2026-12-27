package web

import (
	"net/url"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// bgpTemplateBuilder holds a posted builder form as typed. Values stay strings so a
// refused save shows exactly what the operator entered.
type bgpTemplateBuilder struct {
	Mode     string
	Session  map[string]string
	Channels []bgpTemplateChannel
	// HopsMissing is multihop turned on without a hop count.
	HopsMissing bool

	// RawEdited is true once the operator typed into the BIRD block, so generated
	// code never replaces it.
	RawEdited bool
}

type bgpTemplateChannel struct {
	Family   string
	Ticked   bool
	Remove   bool
	Options  map[string]string
	Import   bgpTemplateDirection
	Export   bgpTemplateDirection
	Declared bool
}

type bgpTemplateDirection struct {
	Mode   string
	Filter string
	Rules  chainSpec
}

// chainSpec is one channel direction as an ordered list of rules and the default that
// decides for everything no rule matches. The first matching rule wins.
type chainSpec struct {
	Rules   []chainRule
	Default chainDefault
}

type chainRule struct {
	Match      chainMatch
	Decision   chainRuleDecision
	Message    string
	LogText    *string
	Conditions []chainCondition
	Actions    []chainAction
}

type chainMatch string

// One connector per rule: mixing them would leave the reader guessing which one binds.
const (
	chainMatchAll chainMatch = "all"
	chainMatchAny chainMatch = "any"
)

type chainRuleDecision string

const (
	chainAccept chainRuleDecision = "accept"
	chainReject chainRuleDecision = "reject"
	// A continuing rule runs its actions and leaves the decision to the rules after it.
	chainContinue chainRuleDecision = "continue"
)

type chainConditionKind string

const (
	chainConditionFunction     chainConditionKind = "function"
	chainConditionPrefixSet    chainConditionKind = "prefix-set"
	chainConditionPrefix       chainConditionKind = "prefix"
	chainConditionPathPattern  chainConditionKind = "path-pattern"
	chainConditionPathSet      chainConditionKind = "path-set"
	chainConditionASPosition   chainConditionKind = "as-position"
	chainConditionPrefixLength chainConditionKind = "prefix-length"
	chainConditionPathLength   chainConditionKind = "path-length"
	chainConditionCommunity    chainConditionKind = "community"
	chainConditionSource       chainConditionKind = "source"
	chainConditionExpression   chainConditionKind = "expression"
	chainConditionROA          chainConditionKind = "roa"
	chainConditionASPA         chainConditionKind = "aspa"
)

type chainActionKind string

const (
	chainActionLocalPref     chainActionKind = "local-pref"
	chainActionPreference    chainActionKind = "preference"
	chainActionMED           chainActionKind = "med"
	chainActionIGPMetric     chainActionKind = "igp-metric"
	chainActionPrepend       chainActionKind = "prepend"
	chainActionCall          chainActionKind = "call"
	chainActionSourceAddress chainActionKind = "source-address"
	chainActionNextHop       chainActionKind = "next-hop"
	chainActionOrigin        chainActionKind = "origin"
	chainActionUnset         chainActionKind = "unset"
	chainActionBlackhole     chainActionKind = "blackhole"
	chainActionPathDelete    chainActionKind = "path-delete"
)

type chainCondition struct {
	Kind     chainConditionKind
	Not      bool
	Op       string
	Position string
	Mode     string
	Text     string
	Sources  []string
}

type chainAction struct {
	Kind chainActionKind
	// Text of an attribute like MED is a relative value and wins over Number.
	Text string
	// The full unsigned BIRD range fits in int64, leaving negative values for invalid form input.
	Number int64
}

type chainDefault struct {
	Decision chainRuleDecision
	Message  string
	LogText  *string
	Actions  []chainAction
}

func (d chainDefault) empty() bool {
	return d.Decision == "" && len(d.Actions) == 0
}

func (s chainSpec) empty() bool {
	return len(s.Rules) == 0 && s.Default.empty()
}

func chainConditionKindChoices() []chainConditionKind {
	return []chainConditionKind{
		chainConditionFunction,
		chainConditionPrefixSet,
		chainConditionPathPattern,
		chainConditionPathSet,
		chainConditionASPosition,
		chainConditionPrefixLength,
		chainConditionPathLength,
		chainConditionCommunity,
		chainConditionSource,
		chainConditionExpression,
	}
}

func chainConditionOpChoices() []string {
	return []string{">", ">=", "<", "<=", "=", "!="}
}

// The prefix bounds are editor limits; BIRD also accepts comparisons beyond them.
func chainConditionLengthLimit(kind chainConditionKind, family string) (int64, bool) {
	switch kind {
	case chainConditionPrefixLength:
		switch family {
		case "ipv4":
			return 32, true
		case "ipv6":
			return 128, true
		}
	case chainConditionPathLength:
		return 65535, true
	}
	return 0, false
}

// A kernel route carries no BGP path to change, but krt_* attributes only exist there.
const (
	kernelImportActions = "kernel import"
	kernelExportActions = "kernel export"
)

func chainActionKindChoices(direction string) []chainActionKind {
	kinds := communityActionKinds()
	switch direction {
	case "import", "pipe", filterRulesPrefix:
		return append(kinds, chainActionLocalPref, chainActionPreference, chainActionMED, chainActionIGPMetric,
			chainActionNextHop, chainActionOrigin, chainActionUnset, chainActionBlackhole,
			chainActionPrepend, chainActionPathDelete, chainActionCall)
	case "export":
		// What only decides about our own choice of routes means nothing to a neighbor.
		return append(kinds, chainActionLocalPref, chainActionMED, chainActionNextHop, chainActionOrigin,
			chainActionUnset, chainActionPrepend, chainActionPathDelete, chainActionCall)
	case kernelImportActions:
		return append([]chainActionKind{chainActionPreference}, communityActionKinds("add")...)
	case kernelExportActions:
		return []chainActionKind{chainActionSourceAddress}
	}
	return kinds
}

// needsText tells which actions say nothing without their operand.
func (kind chainActionKind) needsText() bool {
	if community, ok := filterCommunityKind(kind); ok {
		return community.method != "empty"
	}
	return slices.Contains([]chainActionKind{chainActionPrepend, chainActionSourceAddress, chainActionNextHop,
		chainActionOrigin, chainActionUnset, chainActionPathDelete}, kind)
}

// repeatable actions add up. A second value for the same attribute would only undo the first.
func (kind chainActionKind) repeatable() bool {
	if community, ok := filterCommunityKind(kind); ok {
		return community.method != "empty"
	}
	return slices.Contains([]chainActionKind{chainActionCall, chainActionUnset, chainActionPathDelete}, kind)
}

func (kind chainActionKind) scalarAttribute() string {
	switch kind {
	case chainActionLocalPref:
		return "bgp_local_pref"
	case chainActionPreference:
		return "preference"
	case chainActionMED:
		return "bgp_med"
	case chainActionIGPMetric:
		return "igp_metric"
	}
	return ""
}

func builderChannelInput(family string, parts ...string) string {
	return strings.ReplaceAll(family, " ", "_") + "_" + strings.Join(parts, "_")
}

func parseBGPTemplateBuilder(form url.Values) bgpTemplateBuilder {
	builder := bgpTemplateBuilder{
		Mode:    builderModeSource,
		Session: make(map[string]string, len(bgpTemplateSessionOptions)),
	}
	if form.Get("mode") == builderModeBuilder {
		builder.Mode = builderModeBuilder
	}
	builder.RawEdited = builder.Mode == builderModeSource || form.Get("rawEdited") == "1"
	for _, option := range bgpTemplateSessionOptions {
		builder.Session[option.Input] = strings.TrimSpace(form.Get(option.Input))
	}
	if form.Has("multihopMode") {
		switch mode := form.Get("multihopMode"); mode {
		case "on":
			builder.HopsMissing = builder.Session[multihopField] == ""
		default:
			builder.Session[multihopField] = mode
		}
	}
	for _, family := range birdcfg.BGPChannelNames() {
		builder.Channels = append(builder.Channels, parseBGPTemplateChannel(form, family))
	}
	return builder
}

func parseBGPTemplateChannel(form url.Values, family string) bgpTemplateChannel {
	channel := bgpTemplateChannel{
		Family:  family,
		Ticked:  form.Get(builderChannelInput(family, "channel")) == "1",
		Remove:  form.Get(builderChannelInput(family, "remove")) == "1",
		Options: make(map[string]string),
		Import:  parseBGPTemplateDirection(form, family, "import"),
		Export:  parseBGPTemplateDirection(form, family, "export"),
	}
	for _, option := range bgpTemplateChannelOptions {
		channel.Options[option.Input] = strings.TrimSpace(form.Get(builderChannelInput(family, option.Input)))
	}
	for _, limit := range bgpTemplateLimitOptions {
		input := builderChannelInput(family, limit.Input)
		channel.Options[limit.Input] = strings.TrimSpace(form.Get(input))
		// The action control is hidden without a number, so what it still holds is no intent.
		if value := channel.Options[limit.Input]; value != "" && value != builderLimitOff {
			channel.Options[limit.Input+"_action"] = strings.TrimSpace(form.Get(builderChannelInput(family, limit.Input, "action")))
		}
	}
	if form.Has(builderChannelInput(family, "existing")) && !channel.Ticked {
		channel.Remove = true
	}
	channel.Declared = !channel.Remove && (channel.Ticked || channel.hasValues())
	return channel
}

func parseBGPTemplateDirection(form url.Values, family, direction string) bgpTemplateDirection {
	prefix := builderChannelInput(family, direction)
	directionValue := strings.TrimSpace(form.Get(prefix + "_mode"))
	filter := strings.TrimSpace(form.Get(prefix + "_filter"))
	mode := directionValue
	if strings.HasPrefix(directionValue, directionModeFilter+" ") {
		filter = strings.TrimSpace(strings.TrimPrefix(directionValue, directionModeFilter+" "))
		mode = directionModeFilter
	}
	return bgpTemplateDirection{
		Mode:   mode,
		Filter: filter,
		Rules:  parseChainFields(form, prefix),
	}
}

func (d bgpTemplateDirection) empty() bool {
	return d.Mode == "" && d.Filter == "" && d.Rules.empty()
}

// hasValues is what declares a channel without its box: a channel option can only
// live inside its channel, so a typed value is never dropped for want of a tick.
func (c bgpTemplateChannel) hasValues() bool {
	for _, value := range c.Options {
		if value != "" {
			return true
		}
	}
	return !c.Import.empty() || !c.Export.empty()
}

func (b *bgpTemplateBuilder) maskEditSources() {
	for key, value := range b.Session {
		b.Session[key] = birdcfg.RedactConfigSecrets(value)
	}
}
