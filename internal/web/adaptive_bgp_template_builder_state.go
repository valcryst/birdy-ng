package web

import (
	"net/url"
	"strings"
)

// bgpTemplateBuilder holds a posted builder form as typed. Values stay strings so a
// refused save shows exactly what the operator entered.
type bgpTemplateBuilder struct {
	Mode     string
	Session  map[string]string
	Extra    string
	Channels []bgpTemplateChannel

	// RawEdited is true once the operator typed into the BIRD block, so generated
	// code never replaces it.
	RawEdited bool
}

type bgpTemplateChannel struct {
	Family   string
	Ticked   bool
	Options  map[string]string
	Import   bgpTemplateDirection
	Export   bgpTemplateDirection
	Extra    string
	Declared bool
}

type bgpTemplateDirection struct {
	Mode      string
	Filter    string
	Entries   []bgpTemplateChainEntry
	Tags      []string
	Prepend   string
	PrependAS string

	ClearCommunities      bool
	ClearLargeCommunities bool
}

type bgpTemplateChainEntry struct {
	Choice string
	Expr   string
}

func builderChannelInput(family string, parts ...string) string {
	return family + "_" + strings.Join(parts, "_")
}

func parseBGPTemplateBuilder(form url.Values) bgpTemplateBuilder {
	builder := bgpTemplateBuilder{
		Mode:    builderModeSource,
		Session: make(map[string]string, len(bgpTemplateSessionOptions)),
		Extra:   builderTextarea(form.Get("extra")),
	}
	if form.Get("mode") == builderModeBuilder {
		builder.Mode = builderModeBuilder
	}
	builder.RawEdited = builder.Mode == builderModeSource || form.Get("rawEdited") == "1"
	for _, option := range bgpTemplateSessionOptions {
		builder.Session[option.Input] = strings.TrimSpace(form.Get(option.Input))
	}
	for _, family := range adaptiveNewPeerFamilies {
		builder.Channels = append(builder.Channels, parseBGPTemplateChannel(form, family))
	}
	return builder
}

func parseBGPTemplateChannel(form url.Values, family string) bgpTemplateChannel {
	channel := bgpTemplateChannel{
		Family:  family,
		Ticked:  form.Get(builderChannelInput(family, "channel")) == "1",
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
	channel.Declared = channel.Ticked || channel.hasValues()
	return channel
}

func parseBGPTemplateDirection(form url.Values, family, direction string) bgpTemplateDirection {
	choices := form[builderChannelInput(family, direction, "chain")]
	expressions := form[builderChannelInput(family, direction, "chain_expr")]
	parsed := bgpTemplateDirection{
		Mode:                  strings.TrimSpace(form.Get(builderChannelInput(family, direction, "mode"))),
		Filter:                strings.TrimSpace(form.Get(builderChannelInput(family, direction, "filter"))),
		Tags:                  builderLines(form.Get(builderChannelInput(family, direction, "tags"))),
		Prepend:               strings.TrimSpace(form.Get(builderChannelInput(family, direction, "prepend"))),
		PrependAS:             strings.TrimSpace(form.Get(builderChannelInput(family, direction, "prepend_as"))),
		ClearCommunities:      form.Get(builderChannelInput(family, direction, "clear_communities")) == "1",
		ClearLargeCommunities: form.Get(builderChannelInput(family, direction, "clear_large_communities")) == "1",
	}
	for at, choice := range choices {
		entry := bgpTemplateChainEntry{Choice: strings.TrimSpace(choice)}
		if at < len(expressions) {
			entry.Expr = strings.TrimSpace(expressions[at])
		}
		parsed.Entries = append(parsed.Entries, entry)
	}
	return parsed
}

func (d bgpTemplateDirection) empty() bool {
	return d.Mode == "" && d.Filter == "" && len(d.Entries) == 0 && len(d.Tags) == 0 &&
		d.Prepend == "" && d.PrependAS == "" && !d.ClearCommunities && !d.ClearLargeCommunities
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

func (b bgpTemplateBuilder) channel(family string) bgpTemplateChannel {
	for _, channel := range b.Channels {
		if channel.Family == family {
			return channel
		}
	}
	return bgpTemplateChannel{Family: family}
}

func builderLines(text string) []string {
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func builderTextarea(text string) string {
	return strings.TrimRight(strings.TrimLeft(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), " \t\n")
}
