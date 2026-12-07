package web

import (
	"errors"
	"net/http"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func (s *Server) adaptivePeerEditPreview(r *http.Request, name, shown string) (previewResp, error) {
	v, err := s.adaptivePeerForm(name)
	if errors.Is(err, errAdaptivePeerMissing) {
		return previewResp{Err: "The config no longer declares this peer."}, nil
	}
	if err != nil {
		return previewResp{}, err
	}
	if v.Err != "" {
		return previewResp{Err: v.Err}, nil
	}
	if !v.CanSave {
		return previewResp{Err: v.Why}, nil
	}
	if v.DraftView != shown {
		return previewResp{Err: staleDraftViewRefusal}, nil
	}
	change, valid := adaptivePeerChangeFromForm(r, &v)
	if !valid {
		return previewResp{Fields: v.Errs}, nil
	}
	preview, _, err := s.previewStagedPeer(r, change, shown)
	return preview, err
}

func (s *Server) stagePeerPreview(change configmap.PeerDraft, shown string) (adaptiveStagedChange, adaptiveSaveOutcome, error) {
	if change.Kind == configmap.ChangeUpdate && adaptivePeerFormChangesNothing(change) {
		return s.stagedConfigChange(configmap.Draft{}, func(pending configmap.Draft) configmap.Draft {
			return pending
		}, &shown)
	}
	return s.stagedPeerChange(change, &shown)
}
