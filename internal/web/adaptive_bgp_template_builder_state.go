package web

import (
	"net/url"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// bgpTemplateBuilder holds a posted builder form as typed. Values stay strings so a
// refused save shows exactly what the operator entered.
type bgpTemplateBuilder struct {
	Mode       string
	Session    map[string]string
	Extra      string
	Statements map[string]string
	Channels   []bgpTemplateChannel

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
	Extra    string
	Declared bool
}

type bgpTemplateDirection struct {
	Mode   string
	Filter string
	Rules  chainSpec
	Source string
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
)

type chainConditionKind string

const (
	chainConditionFunction     chainConditionKind = "function"
	chainConditionPrefixSet    chainConditionKind = "prefix-set"
	chainConditionPathPattern  chainConditionKind = "path-pattern"
	chainConditionPathSet      chainConditionKind = "path-set"
	chainConditionASPosition   chainConditionKind = "as-position"
	chainConditionPrefixLength chainConditionKind = "prefix-length"
	chainConditionPathLength   chainConditionKind = "path-length"
	chainConditionCommunity    chainConditionKind = "community"
	chainConditionSource       chainConditionKind = "source"
	chainConditionExpression   chainConditionKind = "expression"
)

type chainActionKind string

const (
	chainActionAddCommunity        chainActionKind = "add-community"
	chainActionDeleteCommunity     chainActionKind = "delete-community"
	chainActionClearCommunity      chainActionKind = "clear-community"
	chainActionClearLargeCommunity chainActionKind = "clear-large-community"
	chainActionLocalPref           chainActionKind = "local-pref"
	chainActionPreference          chainActionKind = "preference"
	chainActionMED                 chainActionKind = "med"
	chainActionPrepend             chainActionKind = "prepend"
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
	Text string
	// The full unsigned BIRD range fits in int64, leaving negative values for invalid form input.
	Number int64
}

type chainDefault struct {
	Decision chainRuleDecision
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

func chainActionKindChoices(direction string) []chainActionKind {
	kinds := []chainActionKind{chainActionAddCommunity, chainActionDeleteCommunity, chainActionClearCommunity, chainActionClearLargeCommunity}
	switch direction {
	case "import":
		return append(kinds, chainActionLocalPref, chainActionPreference)
	case "export":
		return append(kinds, chainActionMED, chainActionPrepend)
	}
	return kinds
}

func (kind chainActionKind) scalarAttribute() string {
	switch kind {
	case chainActionLocalPref:
		return "bgp_local_pref"
	case chainActionPreference:
		return "preference"
	case chainActionMED:
		return "bgp_med"
	}
	return ""
}

func (kind chainActionKind) communityMethod() string {
	switch kind {
	case chainActionAddCommunity:
		return "add"
	case chainActionDeleteCommunity:
		return "delete"
	}
	return ""
}

func builderChannelInput(family string, parts ...string) string {
	return strings.ReplaceAll(family, " ", "_") + "_" + strings.Join(parts, "_")
}

func parseBGPTemplateBuilder(form url.Values) bgpTemplateBuilder {
	builder := bgpTemplateBuilder{
		Mode:       builderModeSource,
		Session:    make(map[string]string, len(bgpTemplateSessionOptions)),
		Extra:      builderTextarea(form.Get("extra")),
		Statements: make(map[string]string),
	}
	if form.Get("mode") == builderModeBuilder {
		builder.Mode = builderModeBuilder
	}
	builder.RawEdited = builder.Mode == builderModeSource || form.Get("rawEdited") == "1"
	for _, option := range bgpTemplateSessionOptions {
		builder.Session[option.Input] = strings.TrimSpace(form.Get(option.Input))
	}
	for key := range form {
		if strings.HasPrefix(key, "statement_") {
			builder.Statements[key] = strings.ReplaceAll(form.Get(key), "\r\n", "\n")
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
		Extra:   builderTextarea(form.Get(builderChannelInput(family, "extra"))),
	}
	for _, option := range bgpTemplateChannelOptions {
		channel.Options[option.Input] = strings.TrimSpace(form.Get(builderChannelInput(family, option.Input)))
	}
	for _, limit := range bgpTemplateLimitOptions {
		input := builderChannelInput(family, limit.Input)
		channel.Options[limit.Input] = strings.TrimSpace(form.Get(input))
		channel.Options[limit.Input+"_action"] = strings.TrimSpace(form.Get(builderChannelInput(family, limit.Input, "action")))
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
		Source: strings.ReplaceAll(form.Get(prefix+"_source"), "\r\n", "\n"),
	}
}

func (d bgpTemplateDirection) empty() bool {
	return d.Mode == "" && d.Filter == "" && d.Rules.empty() && d.Source == ""
}

// hasValues is what declares a channel without its box: a channel option can only
// live inside its channel, so a typed value is never dropped for want of a tick.
func (c bgpTemplateChannel) hasValues() bool {
	for _, value := range c.Options {
		if value != "" {
			return true
		}
	}
	return !c.Import.empty() || !c.Export.empty() || c.Extra != ""
}

func (b *bgpTemplateBuilder) maskEditSources() {
	b.Extra = birdcfg.RedactConfigSecrets(b.Extra)
	for key, value := range b.Statements {
		b.Statements[key] = birdcfg.RedactConfigSecrets(value)
	}
	for key, value := range b.Session {
		b.Session[key] = birdcfg.RedactConfigSecrets(value)
	}
	for i := range b.Channels {
		channel := &b.Channels[i]
		channel.Extra = birdcfg.RedactConfigSecrets(channel.Extra)
		channel.Import.Source = birdcfg.RedactConfigSecrets(channel.Import.Source)
		channel.Export.Source = birdcfg.RedactConfigSecrets(channel.Export.Source)
	}
}

func builderTextarea(text string) string {
	return strings.TrimRight(strings.TrimLeft(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), " \t\n")
}
