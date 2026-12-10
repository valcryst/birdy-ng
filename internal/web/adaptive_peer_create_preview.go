package web

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"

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
		return s.adaptivePeerEditPreview(r, name, shown)
	}
	change, refusal := s.adaptivePeerCreatePreviewChange(r)
	if refusal.Err != "" {
		return adaptivePeerPreviewResp{previewResp: refusal}, nil
	}
	preview, staged, err := s.previewStagedPeer(r, change, shown)
	if err != nil {
		return adaptivePeerPreviewResp{}, err
	}
	if body, ok := adaptivePeerSeedBody(staged, change.Name); ok {
		preview.Body = &body
	}
	return preview, nil
}

// previewStagedPeer renders the block a stage would write, without storing it. A
// change that states the whole block runs the apply's checker too, so the pane names a
// block BIRD refuses before the save does.
func (s *Server) previewStagedPeer(r *http.Request, change configmap.PeerDraft, shown string) (adaptivePeerPreviewResp, adaptiveStagedChange, error) {
	staged, outcome, err := s.stagePeerPreview(change, shown)
	if err != nil {
		return adaptivePeerPreviewResp{}, adaptiveStagedChange{}, err
	}
	if stagedConfigRefused(outcome) {
		return adaptivePeerPreviewResp{previewResp: previewResp{Err: adaptiveOutcomeText(outcome)}}, adaptiveStagedChange{}, nil
	}
	name := change.Name
	if held := stagedPeerDrafts(staged.changes)[name]; held.SetName != nil {
		name = *held.SetName
	}
	preview, err := s.adaptivePeerBlockPreview(staged.candidate, name, change.Kind == configmap.ChangeUpdate)
	if err != nil {
		return adaptivePeerPreviewResp{}, adaptiveStagedChange{}, err
	}
	if change.RawBody != nil {
		if refusal := s.adaptiveCandidateCheckRefusal(r.Context(), staged); refusal != "" {
			preview.Err = refusal
		}
	}
	return preview, staged, nil
}

func (s *Server) adaptivePeerBlockPreview(candidate adaptiveCandidate, name string, includeChannels bool) (adaptivePeerPreviewResp, error) {
	// The pending draft may also change other objects, even in the same file.
	parsed := &birdcfg.ParsedConfig{Files: candidate.parsed.Files}
	projection := configmap.ProjectConfig(parsed)
	peer, found, problem := adaptiveProjectedPeer(projection, name)
	var preview adaptivePeerPreviewResp
	if !found {
		preview.Err = problem
		if preview.Err == "" {
			preview.Err = "The peer block cannot be shown safely."
		}
		return preview, nil
	}
	for i, file := range candidate.parsed.Files {
		if file.Source.Path == peer.Span.File {
			preview.Preview = maskedStructureCode(file.Source.Text, peer.Span)
			preview.File = candidate.set.Files[i].Path
			break
		}
	}
	if preview.Preview == "" {
		preview.Err = "The peer block cannot be shown safely."
	} else if includeChannels {
		var html bytes.Buffer
		chains := s.peerEditChainPage(parsed, configmap.Draft{}, peer.Span.File, peer.Name, peer.LocalAS.Value)
		if err := tmpl.ExecuteTemplate(&html, "peer-channel-summary", adaptiveChannelOptionsOf(peer, chains)); err != nil {
			return adaptivePeerPreviewResp{}, fmt.Errorf("render peer preview channel details: %w", err)
		}
		channels := strings.TrimSpace(html.String())
		preview.Channels = &channels
	}
	return preview, nil
}
