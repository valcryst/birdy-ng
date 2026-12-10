package web

import (
	"net/http"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
	birdconf "github.com/valcryst/birdy-ng/internal/render"
)

const (
	adaptivePeerModeFields = "fields"
	adaptivePeerModeSource = builderModeSource
)

type peerRawBody struct {
	Mode        string
	Head        string
	Body        string
	Edited      bool
	pendingBody *string
}

func (b peerRawBody) Source() bool {
	return b.Mode == adaptivePeerModeSource
}

// Keep submitted secrets for the draft, but never echo them back to the editor.
func adaptivePeerRawBodyPosted(r *http.Request, shown peerRawBody) (view peerRawBody, posted string) {
	posted = strings.ReplaceAll(r.PostFormValue("body"), "\r\n", "\n")
	view = peerRawBody{
		Mode:   adaptivePeerModeFields,
		Head:   shown.Head,
		Body:   birdconf.MaskPasswords(posted),
		Edited: r.PostFormValue("rawEdited") == "1",
	}
	if r.PostFormValue("mode") == adaptivePeerModeSource {
		view.Mode, view.Edited = adaptivePeerModeSource, true
	}
	return view, posted
}

func adaptivePeerBlockText(parsed *birdcfg.ParsedConfig, name string) (head, body string, ok bool) {
	peer, found, problem := adaptiveProjectedPeer(configmap.ProjectConfig(parsed), name)
	if problem != "" || !found {
		return "", "", false
	}
	src, node, ok := adaptiveConfigBlockSource(parsed, peer.Span)
	if !ok {
		return "", "", false
	}
	body, ok = configmap.PeerBodyText(src, node)
	if !ok {
		return "", "", false
	}
	head, ok = configmap.BGPTemplateHead(src, node)
	if !ok {
		return "", "", false
	}
	return head, body, true
}

// Seed from the pending candidate so switching to source does not undo staged fields.
func (s *Server) adaptivePeerBlockForEdit(source adaptiveConfig, pending configmap.Draft, staged configmap.PeerDraft, name string) (head, body string, ok bool) {
	head, body, ok = adaptivePeerBlockText(source.parsed, name)
	if !ok || staged.Kind != configmap.ChangeUpdate {
		return head, body, ok
	}
	candidate, blockers, err := s.adaptiveEdits(source.parsed, pending)
	if err != nil {
		s.log.Error("read the block the pending peer draft leaves", "peer", name, "error", err)
		return head, body, ok
	}
	if len(blockers) != 0 {
		// The draft no longer applies to these files; the page shows what stands.
		return head, body, ok
	}
	if draftHead, draftBody, found := adaptivePeerBlockText(&birdcfg.ParsedConfig{Files: candidate.parsed.Files}, name); found {
		return draftHead, draftBody, true
	}
	return head, body, ok
}

type adaptivePeerPreviewResp struct {
	previewResp
	Body     *string `json:"body,omitempty"`
	Channels *string `json:"channels,omitempty"`
}

func adaptivePeerSeedBody(staged adaptiveStagedChange, name string) (string, bool) {
	if staged.candidate.parsed == nil {
		return "", false
	}
	_, body, ok := adaptivePeerBlockText(&birdcfg.ParsedConfig{Files: staged.candidate.parsed.Files}, name)
	return birdconf.MaskPasswords(body), ok
}
