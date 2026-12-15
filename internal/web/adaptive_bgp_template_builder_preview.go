package web

import (
	"net/http"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
	"github.com/valcryst/birdy-ng/internal/store"
)

const bgpTemplatePreviewName = "new_template"

// bgpTemplatePreviewResp carries the generated body beside the preview. Body is a
// pointer because an empty template is a valid result the page must still load.
type bgpTemplatePreviewResp struct {
	previewResp
	Body *string `json:"body,omitempty"`
}

// handleBGPTemplateBuilderPreview stages nothing: it runs the candidate the save would
// write, including the BIRD check, and shows the block the updater leaves in the file.
func (s *Server) handleBGPTemplateBuilderPreview(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeJSON(w, previewResp{Err: "bad form"})
		return
	}
	if selectedInstanceID(r) != 0 {
		writeJSON(w, previewResp{Err: "This preview is only available for the local adaptive config."})
		return
	}
	mode, err := s.configMode()
	if err != nil {
		s.log.Error("read the config mode for the template preview", "error", err)
		writeJSON(w, previewResp{Err: "The config mode cannot be read, so the block cannot be previewed."})
		return
	}
	if mode != store.ConfigModeAdaptive {
		writeJSON(w, previewResp{Err: "This form stages a block only in adaptive mode."})
		return
	}
	preview, err := s.bgpTemplateBuilderPreview(r)
	if err != nil {
		s.log.Error("preview the BGP template block", "error", err)
		writeJSON(w, previewResp{Err: "The block cannot be previewed: the config cannot be read."})
		return
	}
	writeJSON(w, preview)
}

func (s *Server) bgpTemplateBuilderPreview(r *http.Request) (bgpTemplatePreviewResp, error) {
	shown, valid := adaptiveShownView(r)
	if !valid {
		return bgpTemplatePreviewResp{previewResp: previewResp{Err: "Reload the page: the form does not name the draft view it was loaded with."}}, nil
	}
	namePath := r.PathValue("name")
	v, found := s.adaptiveBGPTemplateFormView(namePath, "")
	if !found {
		return bgpTemplatePreviewResp{previewResp: previewResp{Err: "This BGP template no longer exists."}}, nil
	}
	if v.Err != "" {
		return bgpTemplatePreviewResp{previewResp: previewResp{Err: v.Err}}, nil
	}
	if v.IsNew {
		v.chooseDestination(r)
	}
	s.loadBuilderCatalog(&v, v.File)
	body, ok := v.postedBody(r)
	if !ok {
		fields := v.Builder.Errs
		err := v.Err
		if len(fields) != 0 {
			err = ""
		}
		return bgpTemplatePreviewResp{previewResp: previewResp{Fields: fields, Err: err}}, nil
	}
	name, kind, targetName := namePath, configmap.ChangeUpdate, namePath
	if v.IsNew {
		name, kind = strings.TrimSpace(r.PostFormValue("name")), configmap.ChangeCreate
		if name == "" {
			name = bgpTemplatePreviewName
		}
		targetName = name
	}
	change := configmap.BGPTemplateDraft{Name: name, File: v.File, Kind: kind, Body: body, ExactBody: !v.IsNew}
	if !v.IsNew {
		postedName := strings.TrimSpace(r.PostFormValue("name"))
		if postedName == "" {
			postedName = v.SetName
		}
		if postedName != name {
			change.SetName = &postedName
			targetName = postedName
		}
		if refusal := v.restoreEditSecrets(&change); refusal != "" {
			return bgpTemplatePreviewResp{previewResp: previewResp{Err: refusal}}, nil
		}
	}
	result := body
	if !v.IsNew {
		result = renamedTemplateHead(v.Head, targetName) + result + v.Tail
	}
	result = birdcfg.RedactConfigSecrets(result)
	staged, outcome, err := s.stagedBGPTemplateChange(change, shown)
	if err != nil {
		return bgpTemplatePreviewResp{}, err
	}
	if stagedConfigRefused(outcome) {
		return bgpTemplatePreviewResp{previewResp: previewResp{Err: adaptiveOutcomeText(outcome)}, Body: &result}, nil
	}
	resp := bgpTemplatePreviewResp{previewResp: adaptiveTemplateBlockPreview(staged.candidate, targetName), Body: &result}
	if refusal := s.adaptiveCandidateCheckRefusal(r.Context(), staged); refusal != "" {
		resp.Err = refusal
	}
	return resp, nil
}

func adaptiveTemplateBlockPreview(candidate adaptiveCandidate, name string) previewResp {
	projection := configmap.ProjectConfig(&birdcfg.ParsedConfig{Files: candidate.parsed.Files})
	for _, template := range projection.PeerTemplates {
		if template.Name != name {
			continue
		}
		for at, file := range candidate.parsed.Files {
			if file.Source.Path == template.Span.File {
				return previewResp{Preview: maskedStructureCode(file.Source.Text, template.Span), File: candidate.set.Files[at].Path}
			}
		}
	}
	return previewResp{Err: "The template block cannot be shown safely."}
}
