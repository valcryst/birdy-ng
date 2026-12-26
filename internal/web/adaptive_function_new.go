package web

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

const (
	adaptiveFunctionBuilderPath        = "/policies/functions/new/builder"
	adaptiveFunctionBuilderPreviewPath = adaptiveFunctionBuilderPath + "/preview"
	defaultFunctionBuilderSignature    = "() -> bool"
)

func (s *Server) newFunctionEditor(form adaptiveFunctionFormView, withScope bool) adaptivePolicyEditView {
	form.Signature, form.Block = defaultFunctionBuilderSignature, ""
	v := s.functionEdit(form)
	v.BlockName = "new"
	v.FormAction, v.PreviewURL = adaptiveFunctionBuilderPath, adaptiveFunctionBuilderPreviewPath
	v.PreviewFile = v.targetFileLabel()
	if !v.CanSave {
		return v
	}
	v.loadFunctionRuleBody()
	if withScope && v.Rule != nil {
		v.Rule.Scope = s.newFunctionRuleScope(form)
	}
	return v
}

// Probe the updater's insertion points so includes and pending declarations affect
// the pickers in exactly the same order as they do in the staged config.
func (s *Server) newFunctionRuleScope(form adaptiveFunctionFormView) map[string]functionRuleScope {
	source := form.editSource
	draft := source.pending
	draft.Functions = slices.Clone(draft.Functions)
	used := configmap.ConfigDeclarationCounts(source.config.parsed.Files)
	probes := make(map[string]string, len(form.Files))
	body, signature := "", defaultFunctionSignature
	for i, n := 0, 0; i < len(form.Files); n++ {
		name := fmt.Sprintf("birdy_function_position_%d", n)
		if used[name] != 0 || form.staged[name].Name != "" {
			continue
		}
		file := form.Files[i].Path
		probes[name] = file
		draft.Functions = append(draft.Functions, configmap.FunctionDraft{
			Name: name, File: file, Kind: configmap.ChangeCreate, Body: &body, Signature: &signature,
		})
		i++
	}
	candidate, blockers, err := s.adaptiveEdits(source.config.parsed, draft)
	if err != nil || len(blockers) != 0 {
		return nil
	}
	parsed := &birdcfg.ParsedConfig{Files: candidate.parsed.Files, Root: candidate.parsed.Files[0]}
	catalog := newFunctionRuleCatalog(parsed)
	scope := make(map[string]functionRuleScope, len(probes))
	for _, f := range catalog.projection.Functions {
		if file, ok := probes[f.Name]; ok {
			scope[file] = catalog.before(f.Span)
		}
	}
	return scope
}

func (s *Server) handleAdaptiveFunctionBuilder(w http.ResponseWriter, r *http.Request) {
	if adaptive, ok := s.localAdaptiveObjectMode(w, r); !ok {
		return
	} else if !adaptive {
		http.NotFound(w, r)
		return
	}
	form, err := s.adaptiveFunctionForm("", "")
	if err != nil {
		s.serverError(w, "read the config for a new function", err)
		return
	}
	form.Flash = s.flashMsg(w, r)
	s.renderAdaptivePolicyEdit(w, s.newFunctionEditor(form, true))
}

func (s *Server) handleAdaptiveFunctionBuilderSave(w http.ResponseWriter, r *http.Request) {
	if s.refuseRemotePinOnLocalSelection(w, r, adaptiveFunctionsPath) {
		return
	}
	if !adaptiveObjectFormMarked(r) || selectedInstanceID(r) != 0 {
		http.Error(w, staleAdaptiveFormRefusal, http.StatusConflict)
		return
	}
	finish, shown, ok := s.beginAdaptiveObjectWrite(w, r, "the policies page")
	if !ok {
		return
	}
	defer finish()
	form, err := s.adaptiveFunctionForm("", "")
	if err != nil {
		s.serverError(w, "read the config for a new function", err)
		return
	}
	v := s.newFunctionEditor(form, true)
	if !v.ShowForm() {
		s.renderAdaptivePolicyEdit(w, v)
		return
	}
	s.stageAdaptivePolicyEdit(w, r, v, shown)
}

func (v adaptivePolicyEditView) Signature() string {
	return v.functionCreate.Signature
}

func (v *adaptivePolicyEditView) readNewFunction(form url.Values) {
	v.functionCreate.readNewFunctionFields(form.Get("name"), form.Get("file"), form.Get("signature"))
	v.Name, v.File = v.functionCreate.Name, v.functionCreate.File
	v.PreviewFile = v.targetFileLabel()
}
