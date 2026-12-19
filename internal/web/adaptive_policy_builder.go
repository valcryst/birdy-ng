package web

import (
	"fmt"
	"net/http"

	"github.com/valcryst/birdy-ng/internal/configmap"
	"github.com/valcryst/birdy-ng/internal/store"
)

const adaptivePolicyBuilderTemplate = "adaptive_policy_new.html"

const (
	adaptiveFilterBuilderPath          = "/policies/new"
	adaptiveFilterBuilderPreviewPath   = "/policies/preview"
	adaptiveFunctionBuilderPath        = "/policies/functions/new/builder"
	adaptiveFunctionBuilderPreviewPath = adaptiveFunctionBuilderPath + "/preview"
)

// Keep the declaration type tied to the route, not to form input.
func (s *Server) adaptivePolicyBuilder(callable bool) adaptivePolicyBuilderView {
	v := adaptivePolicyBuilderView{adaptivePolicyFormView: adaptivePolicyFormView{
		Active: "policies/filters", ReadOnly: s.readOnly, IsNew: true, Errs: make(map[string]string),
	}, Callable: callable, FormAction: adaptiveFilterBuilderPath, PreviewURL: adaptiveFilterBuilderPreviewPath,
		ListPath: adaptivePoliciesPath}
	if callable {
		v.Active, v.FormAction, v.PreviewURL = "policies/functions", adaptiveFunctionBuilderPath, adaptiveFunctionBuilderPreviewPath
		v.ListPath = adaptiveFunctionsPath
	}
	v.Direction = store.DirImport
	source, err := s.readAdaptiveConfig()
	if err != nil {
		v.Err = err.Error()
		return v
	}
	v.Files, v.File = adaptivePolicyFiles(source)
	held, err := s.readAdaptiveObjectDraft(source)
	if held.Present {
		v.Draft = &held.Status
	}
	v.DraftView = held.Status.ViewToken
	if err != nil {
		v.Why = "The pending config draft cannot be read: " + err.Error()
		return v
	}
	v.Why = adaptiveObjectRefusal(v.Draft)
	v.CanSave = v.Why == "" && !v.ReadOnly
	populateAdaptivePolicyBuilder(&v, source, held.Pending)
	return v
}

func (s *Server) handleAdaptivePolicyBuilder(w http.ResponseWriter, r *http.Request) {
	s.renderAdaptivePolicyBuilder(w, r, false)
}

func (s *Server) handleAdaptiveFunctionBuilder(w http.ResponseWriter, r *http.Request) {
	if adaptive, ok := s.localAdaptiveObjectMode(w, r); !ok {
		return
	} else if !adaptive {
		http.NotFound(w, r)
		return
	}
	s.renderAdaptivePolicyBuilder(w, r, true)
}

func (s *Server) renderAdaptivePolicyBuilder(w http.ResponseWriter, r *http.Request, callable bool) {
	v := s.adaptivePolicyBuilder(callable)
	if !callable && r.URL.Query().Get("direction") == store.DirExport {
		v.Direction = store.DirExport
	}
	v.loadStructuredPolicyPresets(r.URL.Query().Get("preset"), true)
	v.Flash = s.flashMsg(w, r)
	render(w, s.log, adaptivePolicyBuilderTemplate, v)
}

func (s *Server) handleAdaptiveFunctionBuilderPreview(w http.ResponseWriter, r *http.Request) {
	if adaptive, ok := s.localAdaptiveObjectMode(w, r); !ok {
		return
	} else if !adaptive {
		writeJSON(w, previewResp{Err: "Function preview is only available for the local Adaptive config."})
		return
	}
	s.previewAdaptivePolicyBuilder(w, r, true)
}

func (s *Server) handleAdaptivePolicyBuilderPreview(w http.ResponseWriter, r *http.Request) {
	s.previewAdaptivePolicyBuilder(w, r, false)
}

func (s *Server) previewAdaptivePolicyBuilder(w http.ResponseWriter, r *http.Request, callable bool) {
	v := s.adaptivePolicyBuilder(callable)
	if !v.CanSave {
		writeJSON(w, previewResp{Err: v.refusal()})
		return
	}
	if err := r.ParseForm(); err != nil {
		writeJSON(w, previewResp{Err: "Invalid " + v.objectKind() + " form."})
		return
	}
	if _, err := v.previewStructuredPolicy(r.PostForm); err != nil {
		writeJSON(w, previewResp{Err: err.Error(), Fields: v.Errs})
		return
	}
	writeJSON(w, previewResp{Preview: v.Preview})
}

func (v adaptivePolicyBuilderView) refusal() string {
	if v.Err != "" {
		return v.Err
	}
	if v.Why != "" {
		return v.Why
	}
	if v.Callable {
		return "Function editing is read-only."
	}
	return "Policy editing is read-only."
}

func (s *Server) handleAdaptivePolicyBuilderSave(w http.ResponseWriter, r *http.Request) {
	s.saveAdaptivePolicyBuilderForm(w, r, false)
}

func (s *Server) handleAdaptiveFunctionBuilderSave(w http.ResponseWriter, r *http.Request) {
	s.saveAdaptivePolicyBuilderForm(w, r, true)
}

func (s *Server) saveAdaptivePolicyBuilderForm(w http.ResponseWriter, r *http.Request, callable bool) {
	returnPath := adaptivePoliciesPath
	if callable {
		returnPath = adaptiveFunctionsPath
	}
	if s.refuseRemotePinOnLocalSelection(w, r, returnPath) {
		return
	}
	if selectedInstanceID(r) != 0 {
		http.Error(w, staleAdaptiveFormRefusal, http.StatusConflict)
		return
	}
	finish, shown, ok := s.beginAdaptiveObjectWrite(w, r, "the policies page")
	if !ok {
		return
	}
	defer finish()
	v := s.adaptivePolicyBuilder(callable)
	if !v.CanSave {
		render(w, s.log, adaptivePolicyBuilderTemplate, v)
		return
	}
	change, err := v.structuredPolicyDraft(r.PostForm)
	v.loadStructuredPolicyPresets(r.PostForm.Get("preset"), false)
	v.PresetNotice = v.structuredPresetGap(v.Preset)
	if err != nil {
		v.Err = err.Error()
	} else if v.PresetNotice != "" && r.PostForm.Get("reviewPreset") != "on" {
		v.Err = "Review the changes from the preset before staging this " + v.objectKind() + "."
	}
	if v.Err != "" {
		render(w, s.log, adaptivePolicyBuilderTemplate, v)
		return
	}
	s.stageAdaptivePolicyBuilder(w, r, v, change, shown)
}

func (s *Server) stageAdaptivePolicyBuilder(w http.ResponseWriter, r *http.Request, v adaptivePolicyBuilderView, change configmap.Draft, shown string) {
	staged, outcome, err := s.stagedConfigChange(change, func(pending configmap.Draft) configmap.Draft {
		pending.Policies = append(pending.Policies, change.Policies...)
		pending.Functions = append(pending.Functions, change.Functions...)
		pending.Communities = append(pending.Communities, change.Communities...)
		return pending
	}, &shown)
	if err != nil {
		s.serverError(w, "stage the structured "+v.objectKind(), err)
		return
	}
	if stagedConfigRefused(outcome) {
		v.Err = adaptiveOutcomeText(outcome)
		render(w, s.log, adaptivePolicyBuilderTemplate, v)
		return
	}
	if problem := s.requiredCandidateCheck(r.Context(), staged, "the structured "+v.objectKind()); problem != "" {
		v.Err = problem
		render(w, s.log, adaptivePolicyBuilderTemplate, v)
		return
	}
	s.saveAdaptivePolicyBuilder(w, r, v, staged)
}

func (s *Server) saveAdaptivePolicyBuilder(w http.ResponseWriter, r *http.Request, v adaptivePolicyBuilderView, staged adaptiveStagedChange) {
	outcome, err := s.saveStagedConfigChange(r, staged, func(revision int64) string {
		return fmt.Sprintf("saved pending config draft revision %d: structured %s %s created", revision, v.objectKind(), v.Name)
	})
	if err != nil {
		s.serverError(w, "save the structured "+v.objectKind(), err)
		return
	}
	if outcome.Revision == 0 {
		v.Err = adaptiveOutcomeText(outcome)
		render(w, s.log, adaptivePolicyBuilderTemplate, v)
		return
	}
	s.flashRedirect(w, r, v.ListPath, fmt.Sprintf("Staged %s %s (draft revision %d).", v.objectKind(), v.Name, outcome.Revision), false)
}
