package web

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

// Use the builder's order for validation and statement generation.
var adaptivePeerSessionInputs = []string{
	"role", "requireRoles", "enforceFirstAS", "gracefulRestart", "deterministicMed", "holdTime", "keepaliveTime",
}

// Both forms offer the statement, bounds and hint the template builder defines for one
// BIRD option.
func adaptivePeerSessionOptions() []builderOption {
	var options []builderOption
	for _, option := range bgpTemplateSessionOptions {
		if slices.Contains(adaptivePeerSessionInputs, option.Input) {
			options = append(options, option)
		}
	}
	return options
}

func adaptivePeerSessionValues(r *http.Request) map[string]string {
	values := make(map[string]string, len(adaptivePeerSessionInputs))
	for _, input := range adaptivePeerSessionInputs {
		values[input] = strings.TrimSpace(r.FormValue(input))
	}
	return values
}

func adaptivePeerSessionField(change *configmap.PeerDraft, input, value string) string {
	switch input {
	case "role":
		change.Role = &value
	case "gracefulRestart":
		change.GracefulRestart = &value
	case "requireRoles":
		change.RequireRoles = adaptiveOnOffSwitch(value)
	case "enforceFirstAS":
		change.EnforceFirstAS = adaptiveOnOffSwitch(value)
	case "deterministicMed":
		change.DeterministicMED = adaptiveOnOffSwitch(value)
	case "holdTime", "keepaliveTime":
		seconds, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return "Enter a whole number."
		}
		if input == "holdTime" {
			change.HoldTime = &seconds
		} else {
			change.KeepaliveTime = &seconds
		}
	}
	return ""
}

// The option's own check refused every other value.
func adaptiveOnOffSwitch(value string) *bool {
	on := value == "on"
	return &on
}

func adaptiveOnOffText(value bool) string {
	if value {
		return "on"
	}
	return "off"
}

// adaptivePeerSessionForm is the session part of the edit page: the value each control
// shows, whether a draft may state it, and the note that names where it comes from.
type adaptivePeerSessionForm struct {
	Values   map[string]string
	Notes    map[string]string
	Editable map[string]bool
}

// An empty control leaves the statement to the template, or to BIRD's default.
func (v adaptivePeerNewView) SessionHint() string {
	return "Empty leaves the statement to the template, or to BIRD's default."
}

// An empty control writes no statement, so a statement the block already carries stays
// as written.
func (v adaptivePeerFormView) SessionHint() string {
	return "An empty control writes no statement. A value different from the one shown states the option in this block; to remove a statement, edit the BIRD block."
}

// SessionControls shows the value in force and where it comes from.
func (v adaptivePeerFormView) SessionControls() map[string]builderControl {
	controls := make(map[string]builderControl, len(adaptivePeerSessionInputs))
	for _, option := range adaptivePeerSessionOptions() {
		control := builderControlFor(option, option.Input, v.Session.Values[option.Input],
			v.Errs[option.Input], !v.Session.Editable[option.Input])
		control.EmptyLabel = "Keep as it is"
		control.Hint = adaptivePeerSessionHint(option.Hint, v.Session.Notes[option.Input])
		controls[option.Input] = control
	}
	return controls
}

func adaptivePeerSessionHint(hint, note string) string {
	switch {
	case hint == "":
		return note
	case note == "":
		return hint
	}
	return hint + " " + note
}

// A staged value wins over the effective one, so the page shows what the next save
// keeps.
func adaptivePeerSessionFormOf(peer configmap.BGPSession, staged configmap.PeerDraft, canSave bool) adaptivePeerSessionForm {
	form := adaptivePeerSessionForm{
		Values:   map[string]string{},
		Notes:    map[string]string{},
		Editable: map[string]bool{},
	}
	effective := map[string]configmap.ModelValue{
		"role":             peer.Role,
		"requireRoles":     peer.RequireRoles,
		"enforceFirstAS":   peer.EnforceFirstAS,
		"gracefulRestart":  peer.GracefulRestart,
		"deterministicMed": peer.DeterministicMED,
		"holdTime":         peer.HoldTime,
		"keepaliveTime":    peer.KeepaliveTime,
	}
	stagedValues := adaptivePeerSessionStagedValues(staged)
	for _, option := range adaptivePeerSessionOptions() {
		if value, ok := stagedValues[option.Input]; ok {
			form.Values[option.Input] = value
			form.Notes[option.Input] = "Staged in the pending draft; the same value or an empty control changes nothing."
			form.Editable[option.Input] = canSave
			continue
		}
		value := effective[option.Input]
		switch value.Origin {
		case configmap.OriginLocal:
			form.Values[option.Input] = value.Value
			form.Editable[option.Input] = canSave
		case configmap.OriginIncluded:
			form.Values[option.Input] = value.Value
			form.Notes[option.Input] = adaptiveIncludedNote
			form.Editable[option.Input] = canSave
		case configmap.OriginInherited:
			form.Values[option.Input] = value.Value
			form.Notes[option.Input] = "Comes from template " + value.InheritedFrom + "."
			form.Editable[option.Input] = canSave
		case configmap.OriginUnsupported:
			form.Notes[option.Input] = "Read-only: " + value.Reason
		default:
			form.Editable[option.Input] = canSave
		}
	}
	return form
}

// Only a stated pointer enters the map, so an option the draft leaves alone keeps the
// value the files carry.
func adaptivePeerSessionStagedValues(staged configmap.PeerDraft) map[string]string {
	values := map[string]string{}
	if staged.Role != nil {
		values["role"] = *staged.Role
	}
	if staged.RequireRoles != nil {
		values["requireRoles"] = adaptiveOnOffText(*staged.RequireRoles)
	}
	if staged.EnforceFirstAS != nil {
		values["enforceFirstAS"] = adaptiveOnOffText(*staged.EnforceFirstAS)
	}
	if staged.GracefulRestart != nil {
		values["gracefulRestart"] = *staged.GracefulRestart
	}
	if staged.DeterministicMED != nil {
		values["deterministicMed"] = adaptiveOnOffText(*staged.DeterministicMED)
	}
	if staged.HoldTime != nil {
		values["holdTime"] = strconv.FormatInt(*staged.HoldTime, 10)
	}
	if staged.KeepaliveTime != nil {
		values["keepaliveTime"] = strconv.FormatInt(*staged.KeepaliveTime, 10)
	}
	return values
}

// A control that still shows the value the page read writes nothing, so an untouched
// form never copies a template's value into the peer.
func adaptivePeerSessionChanges(r *http.Request, v *adaptivePeerFormView, change *configmap.PeerDraft) bool {
	posted := adaptivePeerSessionValues(r)
	valid := true
	for _, option := range adaptivePeerSessionOptions() {
		if !v.Session.Editable[option.Input] {
			continue
		}
		value := posted[option.Input]
		if value == "" || adaptivePeerSessionSame(option, value, v.Session.Values[option.Input]) {
			continue
		}
		if problem := option.problem(value); problem != "" {
			v.Errs[option.Input] = problem
			valid = false
			continue
		}
		if problem := adaptivePeerSessionField(change, option.Input, value); problem != "" {
			v.Errs[option.Input] = problem
			valid = false
			continue
		}
		v.Session.Values[option.Input] = value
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

// An empty string is a value the form cannot see, so that check stays with the candidate
// BIRD parses.
type adaptivePeerSessionFacts struct {
	LocalAS, RemoteAS, Role, HoldTime, KeepaliveTime string
	RequireRoles, EnforceFirstAS                     bool
	// RoleKnown is false when a template may supply a role the form does not read.
	RoleKnown bool
}

// BIRD validates a local role, require roles and enforce first as on eBGP only, needs a
// role for require roles, and refuses a keepalive time above the hold time.
func adaptivePeerSessionProblems(facts adaptivePeerSessionFacts) map[string]string {
	problems := map[string]string{}
	if facts.RequireRoles && facts.RoleKnown && facts.Role == "" {
		problems["requireRoles"] = "Require roles needs a BGP role."
	}
	if keep, hold, ok := adaptiveSessionTimers(facts); ok && keep > hold {
		problems["keepaliveTime"] = "A keepalive time cannot exceed the hold time."
	}
	if !adaptiveSameAS(facts.LocalAS, facts.RemoteAS) {
		return problems
	}
	if facts.Role != "" {
		problems["role"] = "A local role is valid on an eBGP session only, and this block states the same local and remote AS."
	}
	if facts.RequireRoles {
		problems["requireRoles"] = "Require roles is valid on an eBGP session only, and this block states the same local and remote AS."
	}
	if facts.EnforceFirstAS {
		problems["enforceFirstAS"] = "Enforce first AS is valid on an eBGP session only, and this block states the same local and remote AS."
	}
	return problems
}

// The draft's own value wins where it states one, the effective value the page read
// otherwise.
func adaptiveEditSessionFacts(v *adaptivePeerFormView, change configmap.PeerDraft) adaptivePeerSessionFacts {
	facts := adaptivePeerSessionFacts{
		LocalAS:        v.LocalAS,
		RemoteAS:       v.RemoteAS,
		Role:           v.Session.Values["role"],
		RoleKnown:      v.Template == "" || v.Session.Values["role"] != "",
		RequireRoles:   v.Session.Values["requireRoles"] == "on",
		EnforceFirstAS: v.Session.Values["enforceFirstAS"] == "on",
		HoldTime:       v.Session.Values["holdTime"],
		KeepaliveTime:  v.Session.Values["keepaliveTime"],
	}
	if change.RemoteAS != nil {
		facts.RemoteAS = strconv.FormatInt(*change.RemoteAS, 10)
	}
	if change.Role != nil {
		facts.Role = *change.Role
	}
	if change.RequireRoles != nil {
		facts.RequireRoles = *change.RequireRoles
	}
	if change.EnforceFirstAS != nil {
		facts.EnforceFirstAS = *change.EnforceFirstAS
	}
	if change.HoldTime != nil {
		facts.HoldTime = strconv.FormatInt(*change.HoldTime, 10)
	}
	if change.KeepaliveTime != nil {
		facts.KeepaliveTime = strconv.FormatInt(*change.KeepaliveTime, 10)
	}
	return facts
}

// A symbol or a define leaves the pair unknown, so the iBGP checks stay with BIRD.
func adaptiveSameAS(local, remote string) bool {
	left, err := strconv.ParseInt(local, 10, 64)
	if err != nil {
		return false
	}
	right, err := strconv.ParseInt(remote, 10, 64)
	return err == nil && left == right
}

func adaptiveSessionTimers(facts adaptivePeerSessionFacts) (keep, hold int64, ok bool) {
	if facts.HoldTime == "" || facts.KeepaliveTime == "" {
		return 0, 0, false
	}
	hold, err := strconv.ParseInt(facts.HoldTime, 10, 64)
	if err != nil {
		return 0, 0, false
	}
	keep, err = strconv.ParseInt(facts.KeepaliveTime, 10, 64)
	if err != nil {
		return 0, 0, false
	}
	return keep, hold, true
}

func adaptiveSessionNumber(value *int64) string {
	if value == nil {
		return ""
	}
	return strconv.FormatInt(*value, 10)
}

func adaptiveSessionWord(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func adaptivePeerSessionAudit(change configmap.PeerDraft) string {
	var parts []string
	if change.Role != nil {
		parts = append(parts, "role "+*change.Role)
	}
	if change.RequireRoles != nil {
		parts = append(parts, "require roles "+adaptiveOnOffText(*change.RequireRoles))
	}
	if change.EnforceFirstAS != nil {
		parts = append(parts, "enforce first as "+adaptiveOnOffText(*change.EnforceFirstAS))
	}
	if change.GracefulRestart != nil {
		parts = append(parts, "graceful restart "+*change.GracefulRestart)
	}
	if change.DeterministicMED != nil {
		parts = append(parts, "deterministic med "+adaptiveOnOffText(*change.DeterministicMED))
	}
	if change.HoldTime != nil {
		parts = append(parts, "hold time "+strconv.FormatInt(*change.HoldTime, 10))
	}
	if change.KeepaliveTime != nil {
		parts = append(parts, "keepalive time "+strconv.FormatInt(*change.KeepaliveTime, 10))
	}
	if len(parts) == 0 {
		return ""
	}
	return " " + strings.Join(parts, " ")
}
