package web

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

const pipeModeFields = "fields"

type pipeForm struct {
	Name    string
	Fields  configmap.PipeFields
	Raw     bool
	Problem string
}

func pipeFormFromBody(body string) pipeForm {
	fields, err := configmap.ParsePipeFields(body)
	if err != nil {
		return pipeForm{Raw: true, Problem: "The fields cannot show this pipe (" + err.Error() + "). Edit it as BIRD code."}
	}
	return pipeForm{Fields: fields}
}

// BIRD provides the master tables without a declaration.
func pipeTableChoices(declared []configmap.TableDeclaration) []string {
	names := []string{"master4", "master6"}
	for _, table := range declared {
		if !slices.Contains(names, table.Name) && birdc.SymbolName(table.Name) {
			names = append(names, table.Name)
		}
	}
	return names
}

func pipeFilterChoices(markers map[string]configmap.FilterChannelMarker) []string {
	var names []string
	for _, name := range sortedFilterNames(markers) {
		if birdc.SymbolName(name) {
			names = append(names, name)
		}
	}
	return names
}

func pipeFormPosted(r *http.Request, base pipeForm) pipeForm {
	posted := base
	posted.Name = strings.TrimSpace(r.PostForm.Get("name"))
	posted.Fields.Table = strings.TrimSpace(r.PostForm.Get("table"))
	posted.Fields.PeerTable = strings.TrimSpace(r.PostForm.Get("peerTable"))
	posted.Fields.Import = pipeFilterPosted(r, "import", base.Fields.Import)
	posted.Fields.Export = pipeFilterPosted(r, "export", base.Fields.Export)
	posted.Raw = false
	return posted
}

func pipeFilterPosted(r *http.Request, direction string, base configmap.PipeFilter) configmap.PipeFilter {
	filter := configmap.PipeFilter{Kind: configmap.PipeFilterKind(r.PostForm.Get(direction + "Mode")), Written: base.Written}
	if filter.Kind == configmap.PipeFilterNamed {
		filter.Name = strings.TrimSpace(r.PostForm.Get(direction + "Filter"))
	}
	return filter
}

// A table or filter the operator did not pick from the config would only fail later at BIRD with a less useful message.
func (v pipePage) checkPipeFormFields(form pipeForm, stored configmap.PipeFields) error {
	fields := form.Fields
	for _, table := range []struct{ label, value, stored string }{
		{"table", fields.Table, stored.Table},
		{"peer table", fields.PeerTable, stored.PeerTable},
	} {
		if table.value != "" && table.value != table.stored && !slices.Contains(v.Tables, table.value) {
			return errors.New("Choose a " + table.label + " the config declares.")
		}
	}
	for _, filter := range []struct{ now, stored configmap.PipeFilter }{
		{fields.Import, stored.Import}, {fields.Export, stored.Export},
	} {
		switch filter.now.Kind {
		case configmap.PipeFilterUnset, configmap.PipeFilterAll, configmap.PipeFilterNone, configmap.PipeFilterKeep:
		case configmap.PipeFilterNamed:
			if filter.now.Name == "" || (filter.now.Name != filter.stored.Name && !slices.Contains(v.Filters, filter.now.Name)) {
				return errors.New("Choose a filter the config declares.")
			}
		default:
			return errors.New("Choose how the pipe imports and exports routes.")
		}
	}
	if fields.Table != "" && fields.Table == fields.PeerTable {
		return errors.New("A pipe connects two different tables.")
	}
	return nil
}

func (v *pipePage) buildPipeFieldsBlock(form pipeForm) (string, error) {
	row := v.Config
	body, name := strings.ReplaceAll(row.Body, "\r\n", "\n"), row.Name
	stored := configmap.PipeFields{}
	if !v.New {
		var err error
		if stored, err = configmap.ParsePipeFields(body); err != nil {
			return "", errors.New("The fields cannot edit this pipe. Use BIRD code.")
		}
	} else {
		name = form.Name
		if !birdc.SymbolName(name) {
			return "", errors.New("Give the new pipe a name made of letters, digits and underscores.")
		}
		if form.Fields.Table == "" || form.Fields.PeerTable == "" {
			return "", errors.New("Choose the table and the peer table the new pipe connects.")
		}
	}
	if err := v.checkPipeFormFields(form, stored); err != nil {
		return "", err
	}
	body, err := configmap.ApplyPipeFields(body, form.Fields)
	if err != nil {
		return "", errors.New("The fields could not be applied: " + err.Error() + ".")
	}
	return configmap.Pipe{Name: name, Template: row.Template, Body: body}.BlockText(), nil
}

type pipeFilterView struct {
	Direction, Label, Hint string
	Filter                 configmap.PipeFilter
	Names                  []string
	Disabled               bool
}

func (v pipePage) FilterView(direction string) pipeFilterView {
	view := pipeFilterView{
		Direction: direction, Label: "Import filter", Hint: "Routes passing from the peer table into the table.",
		Filter: v.Form.Fields.Import, Names: v.Filters, Disabled: !v.CanWrite || v.Config.Pending == "pending removal",
	}
	if direction == "export" {
		view.Label, view.Hint, view.Filter = "Export filter", "Routes passing from the table into the peer table.", v.Form.Fields.Export
	}
	if name := view.Filter.Name; name != "" && !slices.Contains(view.Names, name) {
		view.Names = append(slices.Clone(view.Names), name)
	}
	return view
}

// TableNames adds a stored table the config no longer declares, so an edit does not silently rebind it.
func (v pipePage) TableNames(current string) []string {
	if current == "" || slices.Contains(v.Tables, current) {
		return v.Tables
	}
	return append(slices.Clone(v.Tables), current)
}
