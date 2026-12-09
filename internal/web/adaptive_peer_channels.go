package web

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

type adaptiveChannelFilterField struct {
	Family    string
	Direction string
	Input     string
	Value     string
	Origin    string
	Where     string
	Inherited string
	Editable  bool

	// ChannelOff is the initial state; an editable option can become active
	// when the form enables its family.
	ChannelOff bool

	// Removable is set for an option the channel states itself, the only kind a
	// draft can delete; Removed shows a deletion the pending draft already holds.
	Removable   bool
	RemoveInput string
	Removed     bool

	// Chain is the rows behind this direction's option, and ChainBody the inline body
	// they stand for: the rows a form stages are compared with it, so an untouched
	// chain stages nothing.
	Chain     chainRulesView
	ChainBody string
	// Inline reports an option that is a filter body written inside the channel, which
	// no option value can state.
	Inline bool
}

type adaptivePolicyChoice struct {
	Value  string
	Label  string
	Marker configmap.FilterChannelMarker
}

func adaptivePolicyChoices(names []string, markers map[string]configmap.FilterChannelMarker, pending configmap.Draft) []adaptivePolicyChoice {
	choices := []adaptivePolicyChoice{
		{Value: "all", Label: "all"},
		{Value: "none", Label: "none"},
		{Value: directionModeChain, Label: "Numbered chain"},
	}
	staged := stagedPolicies(pending)
	for _, name := range names {
		if staged[name].Kind != configmap.ChangeDelete {
			ref := configmap.ChannelFilterRef{Mode: configmap.FilterNamed, Name: name}
			choices = append(choices, adaptivePolicyChoice{Value: ref.CanonicalText(), Label: name, Marker: markers[name]})
		}
	}
	return choices
}

func (field adaptiveChannelFilterField) CustomPolicyChoice(choices []adaptivePolicyChoice) bool {
	return field.Value != "" && !slices.ContainsFunc(choices, func(choice adaptivePolicyChoice) bool {
		return choice.Value == field.Value
	})
}

// Choices drops the filters a body marker puts in another channel direction, so the
// select never offers an assignment the updater refuses. A value the file already
// carries still shows up: CustomPolicyChoice adds it, whatever marker it states.
func (field adaptiveChannelFilterField) Choices(choices []adaptivePolicyChoice) []adaptivePolicyChoice {
	return adaptivePolicyChoicesFor(choices, field.Family, field.Direction)
}

func adaptivePolicyChoicesFor(choices []adaptivePolicyChoice, family, direction string) []adaptivePolicyChoice {
	out := make([]adaptivePolicyChoice, 0, len(choices))
	for _, choice := range choices {
		if choice.Marker.Fits(family, direction) {
			out = append(out, choice)
		}
	}
	return out
}

// adaptiveFilterChannelProblem names why a generated policy filter cannot be assigned
// to a channel direction, or "" when it can.
func adaptiveFilterChannelProblem(marker configmap.FilterChannelMarker, family, direction string) string {
	if marker.Fits(family, direction) {
		return ""
	}
	if marker.Family == "" || marker.Direction == "" {
		return "The filter's body marker names no channel direction birdy can read, so it cannot be assigned here."
	}
	return "The filter belongs to the " + marker.Family + " " + marker.Direction + " channel."
}

const removeOverrideConflict = "Remove the statement or enter a new value, not both."

var adaptiveFilterDirections = []string{"import", "export"}

// adaptiveChannelFilterFields lists the options in a locked state before it reads
// the staged draft, so a pending draft can never make a blocked option editable.
func adaptiveChannelFilterFields(peer configmap.BGPSession, staged []configmap.ChannelDraft, canSave bool, chains *peerChainPage) []adaptiveChannelFilterField {
	var fields []adaptiveChannelFilterField
	for _, channel := range adaptivePeerFormChannels(peer) {
		if channel.Family != "ipv4" && channel.Family != "ipv6" {
			continue
		}
		stagedChannel := stagedChannelDraft(staged, channel.Family)
		off := !adaptiveChannelPresent(peer.Channels, channel.Family, stagedChannel)
		for _, direction := range adaptiveFilterDirections {
			filter, stagedRef, stagedRemoved := channel.Import, stagedChannel.Import, stagedChannel.RemoveImport
			stagedChain := stagedChannel.ImportChain
			if direction == "export" {
				filter, stagedRef, stagedRemoved = channel.Export, stagedChannel.Export, stagedChannel.RemoveExport
				stagedChain = stagedChannel.ExportChain
			}
			field := adaptiveChannelFilterField{
				Family: channel.Family, Direction: direction, Input: channel.Family + "_" + direction,
				RemoveInput: channel.Family + "_" + direction + "_remove", Removed: stagedRemoved, ChannelOff: off,
			}
			adaptiveChannelFilterValue(&field, channel, filter, stagedRef, stagedChain, peer.InheritanceProblem)
			if off {
				field.Origin = "The " + channel.Family + " channel is disabled, so this option applies nowhere. Enable the channel to set it."
			}
			if stagedRef == nil && !stagedRemoved {
				field.Inherited = filter.InheritedFrom
				if field.Inherited == "" {
					field.Inherited = channel.PolicyBlockFor(direction).Construct.InheritedFrom
				}
			}
			field.Editable = field.Editable && canSave
			field.Removable = field.Editable && filter.Origin == configmap.OriginLocal
			chains.chainField(&field, filter, stagedChain)
			fields = append(fields, field)
		}
	}
	return fields
}

// adaptiveChannelPolicyGroup pairs the two directions of one channel, so the form can
// show import and export beside each other.
type adaptiveChannelPolicyGroup struct {
	Family string
	Fields []adaptiveChannelFilterField
}

func (v adaptivePeerFormView) ChannelPolicyGroups() []adaptiveChannelPolicyGroup {
	var groups []adaptiveChannelPolicyGroup
	for _, field := range v.ChannelFilters {
		if len(groups) == 0 || groups[len(groups)-1].Family != field.Family {
			groups = append(groups, adaptiveChannelPolicyGroup{Family: field.Family})
		}
		groups[len(groups)-1].Fields = append(groups[len(groups)-1].Fields, field)
	}
	return groups
}

// adaptiveChannelPresent is the channel state the form shows: the files' channel
// unless the pending draft switches it on or off.
func adaptiveChannelPresent(channels []configmap.Channel, family string, staged configmap.ChannelDraft) bool {
	if staged.Present != nil {
		return *staged.Present
	}
	return slices.ContainsFunc(channels, func(channel configmap.Channel) bool { return channel.Family == family })
}

func stagedChannelDraft(staged []configmap.ChannelDraft, family string) configmap.ChannelDraft {
	at := slices.IndexFunc(staged, func(draft configmap.ChannelDraft) bool { return draft.Family == family })
	if at < 0 {
		return configmap.ChannelDraft{}
	}
	return staged[at]
}

func adaptiveChannelFilterValue(field *adaptiveChannelFilterField, channel configmap.Channel, filter configmap.ChannelFilter, staged *configmap.ChannelFilterRef, stagedChain *configmap.ChannelChainDraft, inheritanceProblem string) {
	policy := channel.PolicyBlockFor(field.Direction)
	filesText := chainOptionValue(filter)
	field.Inline = filter.Mode == configmap.FilterInline
	switch {
	case inheritanceProblem != "":
		field.Value = filesText
		field.Origin = "The peer's template inheritance is not resolved (" + inheritanceProblem +
			"), so the " + field.Direction + " option stays read-only."
		return
	case policy.Issue != configmap.PolicyIssueNone:
		field.Value = policy.Construct.Text
		field.Origin = policy.Construct.Reason
		field.Where = policy.Construct.Span.String()
		return
	}
	if field.Removed {
		field.Value = filesText
		field.Origin = "Pending removal. The template or BIRD default will apply."
		field.Editable = true
		return
	}
	if stagedChain != nil {
		field.Value = directionModeChain
		field.ChainBody = stagedChain.Body
		field.Origin = "Pending change."
		field.Editable = true
		return
	}
	if staged != nil {
		field.Value = staged.CanonicalText()
		field.Origin = "Pending change."
		field.Editable = true
		return
	}
	switch filter.Origin {
	case configmap.OriginLocal:
		field.Value = filesText
		field.Where = filter.Span.String()
	case configmap.OriginInherited:
		// The peer states nothing of its own here, so an inherited chain reads as the
		// empty option: its rows belong to the template, which this form never writes.
		if filter.Mode != configmap.FilterInline {
			field.Value = filesText
		}
		field.Origin = "Comes from template " + filter.InheritedFrom + "."
		field.Where = filter.Span.String()
	}
	field.Editable = true
}

// chainOptionValue is the option value a filter reads as: an inline filter birdy wrote
// is the chain option, whose rows the form edits instead of the statement text.
func chainOptionValue(filter configmap.ChannelFilter) string {
	if filter.Mode == configmap.FilterInline {
		return directionModeChain
	}
	return configmap.ChannelFilterRef{Mode: filter.Mode, Name: filter.Name}.CanonicalText()
}

// An empty field and the shown value yield no draft: saving an inherited filter
// must not turn it into a local override. Whether a filter name exists is left to
// the updater, which resolves it against the config.
func adaptiveChannelFilterDraft(shown, typed string) (*configmap.ChannelFilterRef, string) {
	words := strings.Fields(typed)
	if len(words) == 0 || strings.Join(words, " ") == shown {
		return nil, ""
	}
	switch {
	case len(words) == 1 && words[0] == "all":
		return &configmap.ChannelFilterRef{Mode: configmap.FilterAll}, ""
	case len(words) == 1 && words[0] == "none":
		return &configmap.ChannelFilterRef{Mode: configmap.FilterNone}, ""
	case len(words) == 2 && words[0] == "filter":
		return &configmap.ChannelFilterRef{Mode: configmap.FilterNamed, Name: words[1]}, ""
	}
	return nil, "Use all, none or filter NAME."
}

// A disabled input posts nothing and is skipped here anyway, so a hand-built request
// cannot rewrite an option the page showed as read-only.
func adaptiveChannelFilterChanges(r *http.Request, v *adaptivePeerFormView) ([]configmap.ChannelDraft, bool) {
	var changes []configmap.ChannelDraft
	valid := true
	for _, field := range v.ChannelFilters {
		if field.Editable && adaptiveChannelFormActive(r, v.ChannelToggles, field.Family) && r.FormValue(field.Input) == directionModeChain {
			draft, ok := v.chains.reader.chainDraft(r.Form, field.Family, field.Direction, field.ChainBody, v.Errs)
			if !ok {
				valid = false
			}
			if draft != nil {
				changes = addChannelChainDraft(changes, field, draft)
			}
			continue
		}
		if !field.Editable || !adaptiveChannelFormActive(r, v.ChannelToggles, field.Family) {
			continue
		}
		ref, problem := adaptiveChannelFilterDraft(field.Value, r.FormValue(field.Input))
		remove := field.Removable && r.FormValue(field.RemoveInput) != ""
		if remove && ref != nil {
			problem = removeOverrideConflict
		}
		if problem == "" && ref != nil && ref.Mode == configmap.FilterNamed {
			problem = adaptiveFilterChannelProblem(v.policyMarkers[ref.Name], field.Family, field.Direction)
		}
		if problem != "" {
			v.Errs[field.Input] = problem
			valid = false
		}
		if ref != nil || remove {
			changes = addChannelFilterDraft(changes, field, ref, remove)
		}
	}
	return changes, valid
}

// addChannelChainDraft writes one direction's chain into the draft of its channel. A
// chain replaces whatever the direction states there, so the reference beside it stays
// empty and the two never meet.
func addChannelChainDraft(changes []configmap.ChannelDraft, field adaptiveChannelFilterField, chain *configmap.ChannelChainDraft) []configmap.ChannelDraft {
	changes, draft := channelDraftFor(changes, field.Family)
	if field.Direction == "import" {
		draft.ImportChain = chain
	} else {
		draft.ExportChain = chain
	}
	return changes
}

func addChannelFilterDraft(changes []configmap.ChannelDraft, field adaptiveChannelFilterField, ref *configmap.ChannelFilterRef, remove bool) []configmap.ChannelDraft {
	changes, draft := channelDraftFor(changes, field.Family)
	if field.Direction == "import" {
		draft.Import, draft.RemoveImport = ref, remove
	} else {
		draft.Export, draft.RemoveExport = ref, remove
	}
	return changes
}

// channelDraftFor returns the draft of one family, appended when changes has none.
// The pointer is valid until the next append to changes.
func channelDraftFor(changes []configmap.ChannelDraft, family string) ([]configmap.ChannelDraft, *configmap.ChannelDraft) {
	at := slices.IndexFunc(changes, func(draft configmap.ChannelDraft) bool { return draft.Family == family })
	if at < 0 {
		changes = append(changes, configmap.ChannelDraft{Family: family})
		at = len(changes) - 1
	}
	return changes, &changes[at]
}

// adaptiveChannelPostedFields hands a refused save the options and rule rows that were
// posted, so a page redrawn from the files does not drop what the operator entered. A
// direction the page showed as read-only keeps the files' state, and ChainBody stays the
// body on disk: the next save compares the rows against that one, not against the post.
func adaptiveChannelPostedFields(r *http.Request, v *adaptivePeerFormView) {
	for at := range v.ChannelFilters {
		field := &v.ChannelFilters[at]
		if !field.Editable || !r.Form.Has(field.Input) || !adaptiveChannelFormActive(r, v.ChannelToggles, field.Family) {
			continue
		}
		field.Value = strings.TrimSpace(r.FormValue(field.Input))
		// An option of the operator's own decides the select, not the statement the
		// template still supplies beside it.
		if field.Value != "" {
			field.Inherited = ""
		}
		spec := parseChainFields(r.Form, field.Input)
		field.Chain = v.chains.reader.chainRules(chainRulesRequest{
			Prefix: field.Input, Family: field.Family, Direction: field.Direction,
			Spec: spec, Hidden: field.Value != directionModeChain,
		})
		field.Chain.Off = field.ChannelOff
	}
}

// Filter names are not secrets, so the audit row says which option was staged.
func adaptiveChannelAudit(drafts []configmap.ChannelDraft) string {
	var message string
	for _, draft := range drafts {
		if draft.Present != nil && !*draft.Present {
			message += " " + draft.Family + " disabled"
			continue
		}
		if draft.Present != nil {
			message += " " + draft.Family + " enabled"
		}
		for _, option := range []struct {
			direction string
			ref       *configmap.ChannelFilterRef
			chain     *configmap.ChannelChainDraft
			removed   bool
		}{{"import", draft.Import, draft.ImportChain, draft.RemoveImport}, {"export", draft.Export, draft.ExportChain, draft.RemoveExport}} {
			if option.ref != nil {
				message += " " + draft.Family + " " + option.direction + " " + option.ref.CanonicalText()
			}
			if option.chain != nil {
				message += " " + draft.Family + " " + option.direction + " chain"
			}
			if option.removed {
				message += " " + draft.Family + " " + option.direction + " removed"
			}
		}
		for _, direction := range adaptiveLimitDirections {
			limit := draft.LimitDraft(direction)
			if limit.Off {
				message += " " + draft.Family + " " + direction + " limit off"
			} else if limit.Value != nil {
				message += fmt.Sprintf(" %s %s limit %d", draft.Family, direction, *limit.Value)
			}
			if limit.Action != nil {
				message += " action " + *limit.Action
			}
			if draft.LimitRemoved(direction) {
				message += " " + draft.Family + " " + direction + " limit removed"
			}
		}
		if draft.NextHopSelf != nil {
			message += " " + draft.Family + " next hop self " + *draft.NextHopSelf
		}
		if draft.RemoveNextHopSelf {
			message += " " + draft.Family + " next hop self removed"
		}
		if draft.SetImportKeepFiltered != nil {
			message += fmt.Sprintf(" %s keep filtered %t", draft.Family, *draft.SetImportKeepFiltered)
		}
	}
	return message
}
