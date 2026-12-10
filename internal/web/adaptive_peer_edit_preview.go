package web

import (
	"errors"
	"net/http"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func (s *Server) adaptivePeerEditPreview(r *http.Request, name, shown string) (adaptivePeerPreviewResp, error) {
	var preview adaptivePeerPreviewResp
	v, err := s.adaptivePeerForm(name)
	switch {
	case errors.Is(err, errAdaptivePeerMissing):
		preview.Err = "The config no longer declares this peer."
	case err != nil:
		return preview, err
	case v.Err != "":
		preview.Err = v.Err
	case !v.CanSave:
		preview.Err = v.Why
	case v.DraftView != shown:
		preview.Err = staleDraftViewRefusal
	default:
		change, valid := adaptivePeerChangeFromForm(r, &v)
		if valid {
			preview, _, err = s.previewStagedPeer(r, change, shown)
			return preview, err
		}
		preview.Fields = v.Errs
	}
	return preview, nil
}

func (s *Server) stagePeerPreview(change configmap.PeerDraft, shown string) (adaptiveStagedChange, adaptiveSaveOutcome, error) {
	if change.Kind == configmap.ChangeUpdate && adaptivePeerFormChangesNothing(change) {
		return s.stagedConfigChange(configmap.Draft{}, func(pending configmap.Draft) configmap.Draft {
			return pending
		}, &shown)
	}
	return s.stagedPeerChange(change, &shown)
}
