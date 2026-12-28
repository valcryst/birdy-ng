package web

import (
	"cmp"
	"strings"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

type peerOptionRow struct {
	Input, Label, Hint, Help, Value string
	// Base is the value that applies while the block states none.
	Base string
	Note string
	// NoteFixed keeps the form script from replacing the note when the template changes.
	NoteFixed      bool
	Err            string
	Choices        []builderChoiceView
	Segmented      bool
	Applies, Needs string
	Disabled       bool
	// Channel names the family switch that turns an editable control on and off.
	Channel string
	// Empty is what an empty field means when no template supplies a value.
	Empty string
	// EmptyChoice replaces "Default" where leaving the option out does not fall back to one.
	EmptyChoice string
	List        string
	Width       string
}

type peerPasswordRow struct {
	Hint, Help string
	Disabled   bool
}

func (r peerOptionRow) Placeholder() string {
	if r.Base != "" {
		return r.Base
	}
	return cmp.Or(r.Empty, "Default")
}

type peerOptionState struct {
	value, base, note, err string
	disabled               bool
	channel                string
}

func peerOptionRows(group, template string, state func(input string) peerOptionState) []peerOptionRow {
	var rows []peerOptionRow
	for _, spec := range peerSessionSpecs {
		if spec.group == group {
			rows = append(rows, spec.row(template, state(spec.option.Input)))
		}
	}
	return rows
}

func (s peerSessionSpec) row(template string, state peerOptionState) peerOptionRow {
	row := peerOptionRow{
		Input: s.option.Input, Label: s.option.Label, Hint: s.hint, Help: s.help, Value: state.value, Base: state.base,
		Note: state.note, NoteFixed: state.note != "", Err: state.err,
		Applies: s.applies, Needs: s.needs, Disabled: state.disabled, Channel: state.channel,
	}
	if row.Note == "" {
		row.Note = peerTemplateNote(template, state.base)
	}
	switch s.option.Kind {
	case builderNumber:
		row.Width = "control-number"
	case builderText, builderAddress, builderRouterID, builderASCount:
		row.Width = "control-symbol"
	case builderSwitch:
		row.Segmented = true
		row.Choices = peerOptionChoices(builderSwitchChoices)
	case builderEnum:
		row.Segmented = len(s.option.Choices) <= 3
		row.Choices = s.choices()
	}
	return row
}

// choices keeps BIRD's own words in a menu, where they name what the config will say.
func (s peerSessionSpec) choices() []builderChoiceView {
	if len(s.option.Choices) <= 3 {
		return peerOptionChoices(s.option.Choices)
	}
	return choiceViews(s.option.Choices)
}

func peerOptionChoices(values []string) []builderChoiceView {
	views := make([]builderChoiceView, 0, len(values))
	for _, value := range values {
		views = append(views, builderChoiceView{Value: value, Label: strings.ToUpper(value[:1]) + value[1:]})
	}
	return views
}

func peerTemplateNote(template, value string) string {
	if template == "" || value == "" {
		return ""
	}
	return "Template " + template + " sets " + value + "."
}

// peerSessionContext lets the form script follow the AS fields and the template without
// asking the server.
type peerSessionContext struct {
	ASN       map[string]int64               `json:"asn"`
	Templates map[string]peerTemplateContext `json:"templates"`
}

type peerTemplateContext struct {
	LocalAS string `json:"localAS"`
	// LocalASFrom is the template of the chain that states the AS.
	LocalASFrom string            `json:"localASFrom"`
	Values      map[string]string `json:"values"`
	Channels    []string          `json:"channels"`
}

func newPeerSessionContext(defines map[string]int64, templates []configmap.BGPSession) peerSessionContext {
	context := peerSessionContext{ASN: defines, Templates: make(map[string]peerTemplateContext, len(templates))}
	for _, template := range templates {
		entry := peerTemplateContext{Values: peerTemplateValues(templates, template.Name)}
		for _, channel := range template.Channels {
			entry.Channels = append(entry.Channels, channel.Family)
		}
		if !template.LocalASAmbiguous() {
			entry.LocalAS = template.LocalAS.Value
			entry.LocalASFrom = cmp.Or(template.LocalAS.InheritedFrom, template.Name)
		}
		context.Templates[template.Name] = entry
	}
	return context
}

func (v adaptivePeerFormView) OptionRows(group string) []peerOptionRow {
	return peerOptionRows(group, v.Template, func(input string) peerOptionState {
		return peerOptionState{
			value: v.Session.Values[input], base: v.Session.Base[input], note: v.Session.Notes[input],
			err: v.Errs[input], disabled: !v.Session.Editable[input],
		}
	})
}

func (v adaptivePeerNewView) OptionRows(group string) []peerOptionRow {
	base := peerTemplateValues(v.templateSessions, v.Template)
	return peerOptionRows(group, v.Template, func(input string) peerOptionState {
		return peerOptionState{value: v.Session[input], base: base[input], err: v.Errs[input], disabled: !v.CanSave}
	})
}

// SourceAddressRow is nil on a peer, whose form has the address among its endpoints.
func (v adaptivePeerFormView) SourceAddressRow() *peerOptionRow { return nil }

func (v adaptivePeerNewView) SourceAddressRow() *peerOptionRow { return nil }

func (v adaptivePeerFormView) MultihopRow() peerOptionRow {
	return multihopRow(v.Template, peerOptionState{
		value: v.Multihop, base: v.MultihopBase, note: v.MultihopNote, err: v.Errs[multihopField], disabled: !v.MultihopEditable,
	})
}

func (v adaptivePeerNewView) MultihopRow() peerOptionRow {
	base := peerTemplateValues(v.templateSessions, v.Template)[multihopField]
	return multihopRow(v.Template, peerOptionState{value: v.Multihop, base: base, err: v.Errs[multihopField], disabled: !v.CanSave})
}

func multihopRow(template string, state peerOptionState) peerOptionRow {
	row := peerSessionSpec{
		option: builderOption{Input: multihopField, Label: "Multihop", Kind: builderNumber},
		hint:   "Default: direct for eBGP, multihop for iBGP.",
		help:   "Direct requires the neighbor address to fall in a directly connected subnet; otherwise the session waits for that interface. Multihop (1 to 255) is for a neighbor reached through other routers; BIRD counts networks, so one router in between is 2 hops. Set a source address for a stable session.",
	}.row(template, state)
	row.Segmented = true
	return row
}

func (v adaptivePeerFormView) PasswordRow() *peerPasswordRow {
	return &peerPasswordRow{Hint: "TCP MD5. Blank keeps the current one.", Help: v.PasswordOrigin, Disabled: !v.CanSave}
}

func (v adaptivePeerNewView) PasswordRow() *peerPasswordRow {
	return &peerPasswordRow{Hint: "TCP MD5, optional.", Disabled: !v.CanSave}
}
