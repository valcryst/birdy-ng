package web

import (
	"net/http"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
	"github.com/valcryst/birdy-ng/internal/store"
)

// Preview uses the same candidate as staging but never writes files or a draft.
func (s *Server) handleAdaptivePeerPreview(w http.ResponseWriter, r *http.Request) {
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
		s.log.Error("read the config mode for the peer preview", "error", err)
		writeJSON(w, previewResp{Err: "The config mode cannot be read, so the block cannot be previewed."})
		return
	}
	if mode != store.ConfigModeAdaptive {
		writeJSON(w, previewResp{Err: "This form stages a block only in adaptive mode."})
		return
	}
	preview, err := s.adaptivePeerPreview(r)
	if err != nil {
		s.log.Error("preview the adaptive peer block", "peer", r.PathValue("name"), "error", err)
		writeJSON(w, previewResp{Err: "The block cannot be previewed: the config cannot be read."})
		return
	}
	writeJSON(w, preview)
}

func (s *Server) adaptivePeerCreatePreviewChange(r *http.Request) (configmap.PeerDraft, previewResp) {
	v := s.adaptivePeerNewForm()
	switch {
	case v.Err != "":
		return configmap.PeerDraft{}, previewResp{Err: v.Err}
	case !v.CanSave:
		return configmap.PeerDraft{}, previewResp{Err: v.Why}
	}
	change, valid := adaptiveNewPeerChangeFromForm(&v, r)
	if !valid {
		return configmap.PeerDraft{}, previewResp{Err: adaptiveNewPeerFirstFieldError(v)}
	}
	return change, previewResp{}
}

func (s *Server) adaptivePeerPreview(r *http.Request) (adaptivePeerPreviewResp, error) {
	shown, valid := adaptiveShownView(r)
	if !valid {
		return adaptivePeerPreviewResp{previewResp: previewResp{Err: "Reload the page: the form does not name the draft view it was loaded with."}}, nil
	}
	if name := r.PathValue("name"); name != "" {
		preview, err := s.adaptivePeerEditPreview(r, name, shown)
		return adaptivePeerPreviewResp{previewResp: preview}, err
	}
	change, refusal := s.adaptivePeerCreatePreviewChange(r)
	if refusal.Err != "" {
		return adaptivePeerPreviewResp{previewResp: refusal}, nil
	}
	preview, staged, err := s.previewStagedPeer(r, change, shown)
	if err != nil {
		return adaptivePeerPreviewResp{}, err
	}
	resp := adaptivePeerPreviewResp{previewResp: preview}
	if body, ok := adaptivePeerSeedBody(staged, change.Name); ok {
		resp.Body = &body
	}
	return resp, nil
}

// previewStagedPeer renders the block a stage would write, without storing it. A
// change that states the whole block runs the apply's checker too, so the pane names a
// block BIRD refuses before the save does.
func (s *Server) previewStagedPeer(r *http.Request, change configmap.PeerDraft, shown string) (previewResp, adaptiveStagedChange, error) {
	staged, outcome, err := s.stagePeerPreview(change, shown)
	if err != nil {
		return previewResp{}, adaptiveStagedChange{}, err
	}
	if stagedConfigRefused(outcome) {
		return previewResp{Err: adaptiveOutcomeText(outcome)}, adaptiveStagedChange{}, nil
	}
	name := change.Name
	if held := stagedPeerDrafts(staged.changes)[name]; held.SetName != nil {
		name = *held.SetName
	}
	preview := adaptivePeerBlockPreview(staged.candidate, name)
	if change.RawBody != nil {
		if refusal := s.adaptiveCandidateCheckRefusal(r.Context(), staged); refusal != "" {
			preview.Err = refusal
		}
	}
	return preview, staged, nil
}

func adaptivePeerBlockPreview(candidate adaptiveCandidate, name string) previewResp {
	// The pending draft may also change other objects, even in the same file.
	projection := configmap.ProjectConfig(&birdcfg.ParsedConfig{Files: candidate.parsed.Files})
	peer, found, problem := adaptiveProjectedPeer(projection, name)
	if problem != "" {
		return previewResp{Err: problem}
	}
	if found {
		for i, file := range candidate.parsed.Files {
			if file.Source.Path == peer.Span.File {
				if code := maskedStructureCode(file.Source.Text, peer.Span); code != "" {
					return previewResp{Preview: code, File: candidate.set.Files[i].Path}
				}
				break
			}
		}
	}
	return previewResp{Err: "The peer block cannot be shown safely."}
}
