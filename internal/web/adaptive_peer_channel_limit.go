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

// limitOff is BIRD's own word for a limit that counts nothing; the template builder
// writes the same.
const limitOff = builderLimitOff

type adaptiveChannelLimitField struct {
	Family      string
	Direction   string
	Input       string
	ActionInput string
	Value       string
	Action      string
	Actions     []builderChoiceView
	Origin      string
	Editable    bool
	ChannelOff  bool

	// Base and Removed work as on adaptiveChannelFilterField.
	Base    string
	Removed bool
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
				Family: channel.Family, Direction: direction, Actions: choiceViews(configmap.LimitActions()),
				Input:       adaptiveLimitInputName(channel.Family, direction),
				ActionInput: adaptiveLimitActionInputName(channel.Family, direction),
				ChannelOff:  !adaptiveChannelPresent(peer.Channels, channel.Family, stagedChannel),
				Removed:     stagedChannel.LimitRemoved(direction),
			}
			adaptiveChannelLimitValue(&field, peer, channel, stagedChannel.LimitDraft(direction))
			field.Editable = field.Editable && canSave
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
		field.Origin = adaptiveStagedNote
	case !staged.Empty():
		field.Value, field.Action = stagedLimitText(staged)
		field.Origin = adaptiveStagedNote
	case limit.Value.Origin == configmap.OriginLocal:
		field.Value = limit.Value.Value
	case limit.Value.Origin == configmap.OriginInherited:
		field.Base = limit.Value.Value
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
		return configmap.LimitActionDefault
	}
	return limit.Action.Value
}

// shownValue and shownAction are what the controls displayed, so a resubmitted form
// yields no draft; an action changed on its own keeps the number it belongs to.
func adaptiveLimitDraft(shownValue, shownAction, typedValue, typedAction string) (configmap.ChannelLimitDraft, string) {
	typedValue, typedAction = strings.TrimSpace(typedValue), strings.TrimSpace(typedAction)
	draft := configmap.ChannelLimitDraft{}
	// The action control is hidden without a number, so what it still holds is no intent.
	if typedValue == "" || typedValue == limitOff {
		draft.Off = typedValue == limitOff && shownValue != limitOff
		return draft, ""
	}
	if typedValue != shownValue {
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
		if !slices.Contains(configmap.LimitActions(), typedAction) {
			return configmap.ChannelLimitDraft{}, "Choose one of BIRD's limit actions, warn, block, restart or disable."
		}
		draft.Action = &typedAction
	}
	if draft.Action != nil && draft.Value == nil {
		value, problem := adaptiveLimitNumber(shownValue)
		if problem != "" {
			return configmap.ChannelLimitDraft{}, problem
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
		remove := clearsOption(r, field.Input, field.Value)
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
