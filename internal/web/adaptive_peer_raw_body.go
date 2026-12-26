package web

import (
	"errors"
	"fmt"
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

// newPeerPlaceholder stands where the name goes in the block an empty form shows.
const newPeerPlaceholder = "PEER_NAME"

type peerRawBody struct {
	Mode  string
	Block string
	// Head and Body are the shown block, split where a draft stores it.
	Head        string
	Body        string
	Edited      bool
	pendingBody *string
}

func newPeerRawBody(head, body string) peerRawBody {
	body = birdconf.MaskPasswords(body)
	return peerRawBody{Mode: adaptivePeerModeFields, Head: head, Body: body, Block: configmap.DeclaredBlockText(head, body)}
}

func (b peerRawBody) Source() bool {
	return b.Mode == adaptivePeerModeSource
}

// Keep submitted secrets for the draft, but never echo them back to the editor.
func adaptivePeerRawBodyPosted(r *http.Request) (view peerRawBody, posted string) {
	posted = normalizePolicyEditorText(r.PostFormValue("block"))
	view = peerRawBody{
		Mode:   adaptivePeerModeFields,
		Block:  birdconf.MaskPasswords(posted),
		Edited: r.PostFormValue("rawEdited") == "1",
	}
	if r.PostFormValue("mode") == adaptivePeerModeSource {
		view.Mode, view.Edited = adaptivePeerModeSource, true
	}
	return view, posted
}

func readPostedBlock(kind configmap.BlockKind, text, placeholder string) (configmap.DeclaredBlock, error) {
	block, err := configmap.ReadDeclaredBlock(kind, text)
	if err == nil && placeholder != "" && block.Name == placeholder {
		err = errors.New("replace " + placeholder + " with a name of your own")
	}
	if err != nil {
		return block, fmt.Errorf("Cannot read the block: %w.", err) //nolint:staticcheck // Shown to the operator as a sentence.
	}
	return block, nil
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
	head, body, _, ok = configmap.BGPTemplateParts(src, node)
	return normalizePolicyEditorText(head), strings.Trim(body, "\r\n"), ok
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
	if staged.SetName != nil {
		name = *staged.SetName
	}
	draftHead, draftBody, found := adaptivePeerBlockText(&birdcfg.ParsedConfig{Files: candidate.parsed.Files}, name)
	if !found {
		return head, body, ok
	}
	if staged.Head != nil {
		// The candidate block starts at its keyword, so a comment typed above it is only here.
		draftHead = *staged.Head
	}
	return draftHead, draftBody, true
}

type adaptivePeerPreviewResp struct {
	previewResp
	Block *string `json:"block,omitempty"`
}

func adaptivePeerSeedBlock(staged adaptiveStagedChange, name string) (string, bool) {
	if staged.candidate.parsed == nil {
		return "", false
	}
	head, body, ok := adaptivePeerBlockText(&birdcfg.ParsedConfig{Files: staged.candidate.parsed.Files}, name)
	return newPeerRawBody(head, body).Block, ok
}
