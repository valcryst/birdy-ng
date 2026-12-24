package web

import (
	"net/http"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

type adaptiveRPKIASPASummary struct {
	Present bool
	Table   string
	Where   string
	Problem string
}

type adaptiveRPKIChannelField struct {
	Family         string
	Table          string
	Choices        []string
	Where          string
	Note           string
	Problem        string
	RemovalProblem string
	Unlisted       bool
	Present        bool
}

func (v *adaptiveRPKIFormView) fillExistingRPKIChannels(parsed *birdcfg.ParsedConfig, server configmap.RPKIServer, staged configmap.RPKIServerDraft) {
	roa4, roa6, problems := adaptiveRPKIChannelChoices(parsed)
	v.ROATableProblems = problems
	visible := configmap.TableDeclarationsBefore(parsed, server.Span)
	v.ROAChannels = []adaptiveRPKIChannelField{
		rpkiEditChannel("roa4", server.ROA4, staged.ROA4Table, roa4, visible),
		rpkiEditChannel("roa6", server.ROA6, staged.ROA6Table, roa6, visible),
	}
	if problem := rpkiHeadReason(server.Unsupported); problem != "" {
		for i := range v.ROAChannels {
			v.ROAChannels[i].Problem = problem
		}
	}
	v.ASPA = rpkiASPASummary(server)
}

func rpkiASPASummary(server configmap.RPKIServer) adaptiveRPKIASPASummary {
	channel := server.ASPA
	summary := adaptiveRPKIASPASummary{
		Present: channel.Span.File != "", Table: channel.Table.Value, Where: channel.Span.String(),
		Problem: channel.Problem,
	}
	if inherited := rpkiHeadReason(server.Unsupported); inherited != "" {
		summary.Problem = inherited
	}
	return summary
}

func rpkiEditChannel(family string, channel configmap.RPKIChannel, staged *string, choices []string,
	visible []configmap.TableDeclaration) adaptiveRPKIChannelField {
	field := adaptiveRPKIChannelField{
		Family: family, Problem: channel.Problem, RemovalProblem: channel.RemovalProblem,
		Present: channel.Span.File != "", Where: channel.Span.String(),
	}
	for _, table := range visible {
		if table.Family == family && slices.Contains(choices, table.Name) {
			field.Choices = append(field.Choices, table.Name)
		}
	}
	switch {
	case staged != nil:
		field.Table, field.Present = *staged, *staged != ""
		field.Note = "Staged in the pending draft."
	case channel.Table.Origin != 0:
		field.Table, field.Where = channel.Table.Value, channel.Table.Span.String()
	case field.Present && field.Problem == "":
		for _, table := range visible {
			if table.Family == family {
				field.Table = table.Name
				break
			}
		}
		field.Note = "The channel names no table, so BIRD fills the first " + family + " table the config declares."
	}
	if field.Present && field.Table == "" {
		field.Problem = "The current table binding could not be determined."
	}
	field.Unlisted = field.Table != "" && !slices.Contains(field.Choices, field.Table)
	return field
}

func adaptiveRPKIChannelChanges(r *http.Request, v *adaptiveRPKIFormView, change *configmap.RPKIServerDraft) bool {
	changed, hasChannel := false, v.ASPA.Present
	for i := range v.ROAChannels {
		field := &v.ROAChannels[i]
		present := field.Present
		if r.PostForm.Has(field.Family) && field.Problem == "" {
			value := strings.TrimSpace(r.PostForm.Get(field.Family))
			switch {
			case value == field.Table:
			case value == "" && field.RemovalProblem != "":
				v.Errs[field.Family] = "This channel cannot be removed: " + field.RemovalProblem + "."
			case value != "" && !slices.Contains(field.Choices, value):
				v.Errs[field.Family] = adaptiveRPKITableChoiceProblem
			default:
				field.Table, field.Unlisted = value, false
				present = value != ""
				setRPKIChannel(change, field.Family, &value)
				changed = true
			}
		}
		hasChannel = hasChannel || present
	}
	if changed && !hasChannel && len(v.Errs) == 0 {
		v.Errs["roa4"] = adaptiveRPKIChannelMissing
	}
	return changed
}

func setRPKIChannel(change *configmap.RPKIServerDraft, family string, value *string) {
	if family == "roa4" {
		change.ROA4Table = value
	} else {
		change.ROA6Table = value
	}
}
