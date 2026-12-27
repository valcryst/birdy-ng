package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
	birdconf "github.com/valcryst/birdy-ng/internal/render"
)

const (
	adaptiveFilterNewPath = "/policies/new"
	newFilterDefaultBody  = "  reject;"

	// newFilterPlaceholder stands where the name goes in the block an empty form shows.
	newFilterPlaceholder = "FILTER_NAME"
)

func (s *Server) newFilterEditor(form adaptivePolicyFormView, raw, withScope bool) adaptivePolicyEditView {
	v := adaptivePolicyEditView{
		adaptivePolicyBuilderView: adaptivePolicyBuilderView{
			adaptivePolicyFormView: form, ListPath: adaptivePoliciesPath,
			FormAction: adaptiveFilterNewPath, PreviewURL: adaptiveFilterNewPath + "/preview",
		},
		BlockName: "new", editPath: adaptiveFilterNewPath,
	}
	v.PreviewFile = v.targetFileLabel()
	v.Preview = configmap.FilterBlockText(newFilterPlaceholder, newFilterDefaultBody)
	if !v.CanSave {
		v.Preview = ""
		return v
	}
	if raw {
		v.Block = v.Preview
	} else {
		parsed := form.editSource.config.parsed
		if pending := form.editSource.pending; !draftStagesNothing(pending) {
			candidate, blockers, err := s.adaptiveEdits(parsed, pending)
			if err != nil || len(blockers) != 0 {
				v.Err = "The pending draft could not be projected."
				v.CanSave = false
				return v
			}
			parsed = &birdcfg.ParsedConfig{Files: candidate.parsed.Files, Root: candidate.parsed.Files[0]}
		}
		catalog := newBGPTemplateCatalog(parsed.Files)
		order := newReadOrder(parsed.Files)
		reader := peerChainReader{catalog: catalog, file: v.File, symbols: catalog.chainSymbolsBefore(order, len(order.position))}
		codec := reader.codec("", "")
		codec.namedFilter = true
		for _, table := range configmap.TableDeclarations(parsed) {
			if table.Family == "roa4" || table.Family == "roa6" || table.Family == "aspa" {
				codec.validationTables = append(codec.validationTables, table)
			}
		}
		v.Filter = &adaptiveFilterEdit{reader: reader, codec: codec, create: true}
		v.Filter.show(chainSpec{Default: chainDefault{Decision: chainReject}})
		if withScope {
			v.FilterScope = s.newFilterScope(form, parsed.Files)
		}
	}
	return v
}

// Use the updater’s insertion point, including pending declarations at the same anchor.
func (s *Server) newFilterScope(form adaptivePolicyFormView, effective []*birdcfg.File) string {
	saved, draft := form.editSource.config.parsed, form.editSource.pending
	if len(form.Files) == 0 {
		return ""
	}
	savedNames := configmap.ConfigDeclarationCounts(saved.Files)
	effectiveNames := configmap.ConfigDeclarationCounts(effective)
	probes := make(map[string]string, len(form.Files))
	draft.Policies = slices.Clone(draft.Policies)
	body := newFilterDefaultBody
	for i, n := 0, 0; i < len(form.Files); n++ {
		name := fmt.Sprintf("birdy_filter_position_%d", n)
		if savedNames[name] != 0 || effectiveNames[name] != 0 || form.staged[name].Name != "" {
			continue
		}
		file := form.Files[i].Path
		probes[name] = file
		draft.Policies = append(draft.Policies, configmap.PolicyDraft{Name: name, File: file, Kind: configmap.ChangeCreate, Body: &body})
		i++
	}
	candidate, blockers, err := s.adaptiveEdits(saved, draft)
	if err != nil || len(blockers) != 0 {
		return ""
	}
	parsed := &birdcfg.ParsedConfig{Files: candidate.parsed.Files, Root: candidate.parsed.Files[0]}
	order := newReadOrder(parsed.Files)
	projection := configmap.ProjectConfig(parsed)
	files := make(map[string]int, len(probes))
	for _, policy := range projection.Policies {
		if file, ok := probes[policy.Name]; ok {
			if at, ok := order.at(policy.Span); ok {
				files[file] = at
			}
		}
	}
	symbols := make(map[string]int)
	note := func(name string, span birdcfg.Span) {
		if at, ok := order.at(span); ok {
			symbols[name] = at
		}
	}
	for _, f := range projection.Functions {
		note(f.Name, f.Span)
	}
	for _, set := range projection.PrefixSets {
		note(set.Name, set.Span)
	}
	for _, set := range projection.ASSets {
		note(set.Name, set.Span)
	}
	for _, c := range communityDefines(parsed.Files, projection) {
		note(c.Name, c.span)
	}
	for _, define := range operandDefines(parsed.Files) {
		note(define.Name, define.span)
	}
	for _, table := range configmap.TableDeclarations(parsed) {
		note(table.Name, table.Span)
	}
	for _, define := range numericASNDefines(parsed.Files, configmap.ConfigDeclarationCounts(parsed.Files)) {
		note(define.Name, define.span)
	}
	encoded, _ := json.Marshal(struct {
		Files   map[string]int `json:"files"`
		Symbols map[string]int `json:"symbols"`
	}{files, symbols})
	return string(encoded)
}

func (v adaptivePolicyEditView) targetFileLabel() string {
	if at := slices.IndexFunc(v.Files, func(f adaptivePolicyFile) bool { return f.Path == v.File }); at >= 0 {
		return v.Files[at].Label
	}
	return ""
}

func (s *Server) handleAdaptiveFilterNew(w http.ResponseWriter, r *http.Request) {
	form, err := s.adaptivePolicyForm("", "")
	if err != nil {
		s.serverError(w, "read the config for a new filter", err)
		return
	}
	form.Flash = s.flashMsg(w, r)
	v := s.newFilterEditor(form, r.URL.Query().Get("mode") == "code" || r.URL.Query().Get("custom") == "1", true)
	s.renderAdaptivePolicyEdit(w, v)
}

func (v *adaptivePolicyEditView) readNewFilter(form url.Values, preview bool) configmap.PolicyDraft {
	v.File = strings.TrimSpace(form.Get("file"))
	v.PreviewFile = v.targetFileLabel()
	nameField := "name"
	if v.Filter != nil {
		v.Name = strings.TrimSpace(form.Get("name"))
	} else {
		nameField = "block"
		if _, ok := readFilterEditorBlock(form, &v.adaptivePolicyFormView); ok {
			v.Name = v.FilterName
		}
	}
	if len(v.Errs) == 0 && (v.Name != "" || !preview) {
		recordFieldProblem(v.Errs, nameField, newFilterNameProblem(&v.adaptivePolicyFormView))
	}
	if problem := filterTargetFileProblem(&v.adaptivePolicyFormView); problem != "" {
		v.Errs["file"] = problem
	}
	if v.Filter != nil {
		body, err := v.Filter.read(form)
		for field, problem := range v.Filter.Fields {
			v.Errs[field] = problem
		}
		if err == nil {
			v.Body = body
		} else if len(v.Filter.Fields) == 0 || v.Filter.Error != "" {
			v.Err = err.Error()
		}
	} else if len(v.Block) > maxRawConfig {
		v.Errs["block"] = "The filter exceeds the config editor’s size limit."
	} else if v.Name != "" && strings.TrimSpace(v.Body) == "" {
		v.Errs["block"] = "A filter needs at least one statement."
	}
	body := configmap.TrimFilterBody(v.Body)
	name := v.Name
	if name == "" {
		name = newFilterPlaceholder
	}
	if v.Err == "" && len(v.Errs) == 0 {
		v.Preview = birdconf.MaskPasswords(v.declaration(name))
	}
	return configmap.PolicyDraft{Name: v.Name, File: v.File, Body: &body, Kind: configmap.ChangeCreate, Head: v.draftHead(v.Name)}
}

func (s *Server) checkNewFilter(ctx context.Context, change configmap.PolicyDraft, shown string) (adaptiveStagedChange, string, error) {
	staged, outcome, err := s.stagedConfigChange(configmap.Draft{Policies: []configmap.PolicyDraft{change}},
		func(pending configmap.Draft) configmap.Draft { return mergePolicyDraft(pending, change) }, &shown)
	if err != nil {
		return staged, "", err
	}
	if stagedConfigRefused(outcome) {
		return staged, adaptiveOutcomeText(outcome), nil
	}
	return staged, s.requiredCandidateCheck(ctx, staged, "the filter"), nil
}

func (s *Server) stageAdaptiveFilterNew(w http.ResponseWriter, r *http.Request, form adaptivePolicyFormView, shown string) {
	v := s.newFilterEditor(form, r.PostForm.Get("editMode") != "chain", true)
	if !v.CanSave {
		s.renderAdaptivePolicyEdit(w, v)
		return
	}
	change := v.readNewFilter(r.PostForm, false)
	if shown != v.DraftView {
		v.Err = staleDraftViewRefusal
	}
	if v.Err != "" || len(v.Errs) != 0 {
		s.renderAdaptivePolicyEdit(w, v)
		return
	}
	staged, refusal, err := s.checkNewFilter(r.Context(), change, shown)
	if err != nil {
		s.serverError(w, "stage the new filter", err)
		return
	}
	if refusal != "" {
		v.Err = refusal
		s.renderAdaptivePolicyEdit(w, v)
		return
	}
	outcome, err := s.saveStagedConfigChange(r, staged, func(revision int64) string { return adaptivePolicyAudit(revision, change) })
	if err != nil {
		s.serverError(w, "save the config draft", err)
		return
	}
	if outcome.Revision == 0 {
		v.Err = adaptiveOutcomeText(outcome)
		s.renderAdaptivePolicyEdit(w, v)
		return
	}
	s.flashRedirect(w, r, adaptivePoliciesPath, fmt.Sprintf("Staged a new filter %s (draft revision %d).", change.Name, outcome.Revision), false)
}

func (s *Server) handleAdaptiveFilterNewPreview(w http.ResponseWriter, r *http.Request) {
	if adaptive, ok := s.localAdaptiveObjectMode(w, r); !ok {
		return
	} else if !adaptive {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		writeJSON(w, previewResp{Err: "Invalid filter form."})
		return
	}
	form, err := s.adaptivePolicyForm("", "")
	if err != nil {
		s.log.Error("read the config for a filter preview", "error", err)
		writeJSON(w, previewResp{Err: "Could not read the config for the filter preview."})
		return
	}
	v := s.newFilterEditor(form, r.PostForm.Get("editMode") != "chain", false)
	if !v.CanSave {
		writeJSON(w, previewResp{Err: v.refusal()})
		return
	}
	if r.PostForm.Get("draftView") != v.DraftView {
		writeJSON(w, previewResp{Err: staleDraftViewRefusal})
		return
	}
	change := v.readNewFilter(r.PostForm, true)
	if v.Err != "" || len(v.Errs) != 0 {
		writeJSON(w, previewResp{Err: v.Err, Fields: v.Errs})
		return
	}
	if change.Name == "" {
		writeJSON(w, previewResp{Preview: v.Preview, File: v.PreviewFile})
		return
	}
	staged, refusal, err := s.checkNewFilter(r.Context(), change, v.DraftView)
	if err != nil {
		s.log.Error("build new filter preview", "error", err)
		writeJSON(w, previewResp{Err: "Could not build the filter preview."})
		return
	}
	if refusal != "" {
		writeJSON(w, previewResp{Err: refusal})
		return
	}
	writeJSON(w, previewResp{Preview: filterCandidateBlock(staged.candidate.parsed.Files, change.Name), File: v.PreviewFile})
}
