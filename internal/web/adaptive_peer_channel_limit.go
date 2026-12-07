package web

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

// maxRouteLimit is the largest route limit the form accepts. Zero is left out because
// BIRD then counts no route at all, which no operator means to state.
const maxRouteLimit = 2147483647

const limitRangeProblem = "Enter a route limit between 1 and 2147483647, or off."

// adaptiveLimitDirections is the order the form offers the three route limits in.
var adaptiveLimitDirections = []string{"import", "receive", "export"}

// limitOff and limitActionDefault are BIRD's own words for a limit that counts nothing
// and for the action a number without one takes; the template builder writes the same.
const (
	limitOff           = builderLimitOff
	limitActionDefault = "disable"
)

// limitActions keeps the builder's list, so both forms offer the same choices.
var limitActions = builderLimitActions

type adaptiveChannelLimitField struct {
	Family      string
	Direction   string
	Input       string
	ActionInput string
	Value       string
	Action      string
	Actions     []builderChoiceView
	Origin      string
	Where       string
	Editable    bool
	ChannelOff  bool

	// Removable and Removed work as on adaptiveChannelFilterField.
	Removable   bool
	RemoveInput string
	Removed     bool
}

// A limit stays read-only when a rewrite could change a number or an action the page
// cannot show: one the config states in another form, an include, or an unresolved
// template.
func adaptiveChannelLimitFields(peer configmap.BGPSession, staged []configmap.ChannelDraft, canSave bool) []adaptiveChannelLimitField {
	var fields []adaptiveChannelLimitField
	for _, channel := range adaptivePeerFormChannels(peer) {
		if channel.Family != "ipv4" && channel.Family != "ipv6" {
			continue
		}
		stagedChannel := stagedChannelDraft(staged, channel.Family)
		for _, direction := range adaptiveLimitDirections {
			field := adaptiveChannelLimitField{
				Family: channel.Family, Direction: direction, Actions: choiceViews(builderLimitActions),
				Input:       adaptiveLimitInputName(channel.Family, direction),
				ActionInput: adaptiveLimitActionInputName(channel.Family, direction),
				ChannelOff:  !adaptiveChannelPresent(peer.Channels, channel.Family, stagedChannel),
				RemoveInput: adaptiveLimitInputName(channel.Family, direction) + "_remove",
				Removed:     stagedChannel.LimitRemoved(direction),
			}
			adaptiveChannelLimitValue(&field, peer, channel, stagedChannel.LimitDraft(direction))
			field.Editable = field.Editable && canSave
			field.Removable = field.Editable && channel.LimitFor(direction).Value.Origin == configmap.OriginLocal
			fields = append(fields, field)
		}
	}
	return fields
}

func adaptiveChannelLimitValue(field *adaptiveChannelLimitField, peer configmap.BGPSession, channel configmap.Channel, staged configmap.ChannelLimitDraft) {
	limit := channel.LimitFor(field.Direction)
	field.Action = adaptiveLimitAction(limit)
	if reason, _ := peer.LimitProblem(channel.Family, field.Direction); reason != "" {
		field.Value = limit.Value.Value
		field.Origin = "The " + field.Direction + " limit stays read-only: " + reason
		return
	}
	field.Editable = true
	switch {
	case field.Removed:
		field.Value = limit.Value.Value
		field.Origin = "The pending draft removes the " + field.Direction + " limit statement of this channel; the template's limit or BIRD's default, no limit, then applies."
	case !staged.Empty():
		field.Value, field.Action = stagedLimitText(staged)
		field.Origin = "Staged in the pending draft; the same value or an empty field keeps it."
	case limit.Value.Origin == configmap.OriginLocal:
		field.Value = limit.Value.Value
		field.Origin = adaptiveLimitHitText(limit)
		field.Where = limit.Value.Span.String()
	case limit.Value.Origin == configmap.OriginInherited:
		field.Value = limit.Value.Value
		field.Origin = "Comes from template " + limit.Value.InheritedFrom + ". " + adaptiveLimitHitText(limit)
		field.Where = limit.Value.Span.String()
	default:
		field.Origin = "The channel states no " + field.Direction + " limit; a number typed here adds one, and off states that the template's limit does not apply."
	}
}

func stagedLimitText(staged configmap.ChannelLimitDraft) (string, string) {
	value, action := "", ""
	if staged.Off {
		value = limitOff
	} else if staged.Value != nil {
		value = strconv.FormatInt(*staged.Value, 10)
	}
	if staged.Action != nil {
		action = *staged.Action
	}
	return value, action
}

// adaptiveLimitAction falls back to BIRD's default, disable, when the statement names no
// action.
func adaptiveLimitAction(limit configmap.ChannelLimit) string {
	if limit.Action.Value == "" {
		return limitActionDefault
	}
	return limit.Action.Value
}

func adaptiveLimitHitText(limit configmap.ChannelLimit) string {
	return "Hitting it applies " + adaptiveLimitAction(limit) + "."
}

// shownValue and shownAction are what the controls displayed, so a resubmitted form
// yields no draft; an action changed on its own keeps the number it belongs to.
func adaptiveLimitDraft(shownValue, shownAction, typedValue, typedAction string) (configmap.ChannelLimitDraft, string) {
	typedValue, typedAction = strings.TrimSpace(typedValue), strings.TrimSpace(typedAction)
	draft := configmap.ChannelLimitDraft{}
	switch {
	case typedValue == limitOff:
		draft.Off = true
	case typedValue != "" && typedValue != shownValue:
		value, problem := adaptiveLimitNumber(typedValue)
		if problem != "" {
			return configmap.ChannelLimitDraft{}, problem
		}
		// The config may write the same number in hex, so compare the values and not
		// the text: a resubmitted form that only normalizes the spelling changes nothing.
		if shown, err := parseLimitNumber(shownValue); err != nil || shown != value {
			draft.Value = &value
		}
	}
	if typedAction != "" && typedAction != shownAction {
		if !slices.Contains(limitActions, typedAction) {
			return configmap.ChannelLimitDraft{}, "Choose one of BIRD's limit actions, warn, block, restart or disable."
		}
		draft.Action = &typedAction
	}
	switch {
	case draft.Off && draft.Action != nil:
		return configmap.ChannelLimitDraft{}, "A limit that is off takes no action."
	case draft.Action != nil && draft.Value == nil && !draft.Off:
		value, problem := adaptiveLimitNumber(shownValue)
		if problem != "" {
			return configmap.ChannelLimitDraft{}, "Enter the limit this action belongs to, or clear the action."
		}
		draft.Value = &value
	}
	return draft, ""
}

func adaptiveLimitNumber(text string) (int64, string) {
	value, err := parseLimitNumber(text)
	if err != nil || value < 1 || value > maxRouteLimit {
		return 0, limitRangeProblem
	}
	return value, ""
}

// parseLimitNumber reads decimal, or hex with a 0x prefix, the way the config lexer does.
func parseLimitNumber(text string) (int64, error) {
	text, base := strings.TrimSpace(text), 10
	if len(text) > 2 && (strings.HasPrefix(text, "0x") || strings.HasPrefix(text, "0X")) {
		text, base = text[2:], 16
	}
	return strconv.ParseInt(text, base, 64)
}

// adaptiveChannelLimitChanges adds the limits the form changed to the channel drafts.
// A disabled input posts nothing and is skipped here as well, so a hand-built request
// cannot rewrite a limit the page showed as read-only.
func adaptiveChannelLimitChanges(r *http.Request, v *adaptivePeerFormView, changes []configmap.ChannelDraft) ([]configmap.ChannelDraft, bool) {
	valid := true
	for _, field := range v.ChannelLimits {
		if !field.Editable || !adaptiveChannelFormActive(r, v.ChannelToggles, field.Family) {
			continue
		}
		limit, problem := adaptiveLimitDraft(field.Value, field.Action, r.FormValue(field.Input), r.PostFormValue(field.ActionInput))
		remove := field.Removable && r.FormValue(field.RemoveInput) != ""
		if remove && !limit.Empty() {
			problem = removeOverrideConflict
		}
		if problem != "" {
			v.Errs[field.Input] = problem
			valid = false
			continue
		}
		if limit.Empty() && !remove {
			continue
		}
		var draft *configmap.ChannelDraft
		changes, draft = channelDraftFor(changes, field.Family)
		draft.SetLimitDraft(field.Direction, limit)
		draft.SetLimitRemoved(field.Direction, remove)
	}
	return changes, valid
}
