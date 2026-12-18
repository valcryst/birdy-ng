package web

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
	birdconf "github.com/valcryst/birdy-ng/internal/render"
)

const adaptiveStaticRoutesPath = "/library/static-routes"

var errStaticBlockMissing = errors.New("static block not found")

type staticBlockRow struct {
	configmap.StaticBlock
	ID, Label, Storage, Pending string
	savedCode, pendingCode      string
}

func (b staticBlockRow) EffectiveTable() string {
	if b.Table != "" {
		return b.Table
	}
	switch b.Family {
	case "ipv4":
		return "master4"
	case "ipv6":
		return "master6"
	}
	return ""
}

type staticBlocksPage struct {
	Active, Flash, Err, Why, DraftView, Ownership string
	ReadOnly, CanEdit                             bool
	Rows                                          []staticBlockRow
	PendingCreates                                []string
	Pager                                         Pager
}

func (s *Server) staticBlocksPage() (staticBlocksPage, adaptiveConfig) {
	v := staticBlocksPage{Active: "library/static-routes", ReadOnly: s.readOnly}
	source, err := s.readAdaptiveConfig()
	if err != nil {
		v.Err = err.Error()
		return v, source
	}
	v.Ownership = adaptiveAuthorship(source).String()
	held, err := s.readAdaptiveObjectDraft(source)
	switch {
	case err != nil:
		v.Why = "The pending draft could not be read."
	case held.Status.Stale:
		v.Why = "The config files changed. Discard the stale draft under Changes before editing."
	case held.Present:
		v.Why = adaptiveObjectRefusal(&held.Status)
	}
	v.DraftView = held.Status.ViewToken
	v.CanEdit = !s.readOnly && v.Why == ""
	staged := make(map[string]configmap.StaticBlockDraft, len(held.Pending.StaticBlocks))
	for _, change := range held.Pending.StaticBlocks {
		if change.Kind == configmap.ChangeCreate {
			v.PendingCreates = append(v.PendingCreates, change.Name)
		} else {
			staged[staticBlockDraftKey(change)] = change
		}
	}
	for _, block := range configmap.StaticBlocks(source.parsed) {
		key := staticBlockDraftKey(configmap.StaticBlockDraft{File: block.File, Offset: block.Offset})
		row := staticBlockRow{StaticBlock: block, ID: hashBytes([]byte(key + "\x00" + block.FileHash)), Storage: staticBlockFilename(source.entry, block.File)}
		row.savedCode = block.Code
		row.Code = birdcfg.RedactConfigSecrets(block.Code)
		for i := range row.Routes {
			row.Routes[i].Clause = birdcfg.RedactConfigSecrets(row.Routes[i].Clause)
		}
		if change, ok := staged[key]; ok {
			if change.Kind == configmap.ChangeDelete {
				row.Pending = "Pending removal"
			} else if pending, ok := configmap.ParseStaticBlock(birdcfg.RedactConfigSecrets(change.Block)); ok {
				row.Name, row.Code = pending.Name, pending.Code
				row.Family, row.Table, row.IGPTable, row.CheckLink = pending.Family, pending.Table, pending.IGPTable, pending.CheckLink
				row.Routes, row.FormProblem = pending.Routes, pending.FormProblem
				row.ReadOnly = pending.ReadOnly
				row.Pending, row.pendingCode = "Pending edit", change.Block
			}
		}
		row.Label = row.Name
		if row.Label == "" {
			row.Label = "Unnamed static protocol"
		}
		v.Rows = append(v.Rows, row)
	}
	return v, source
}

func staticBlockFilename(entry, file string) string {
	if name, err := filepath.Rel(filepath.Dir(entry), file); err == nil {
		return name
	}
	return file
}

func (s *Server) handleAdaptiveStaticRoutesList(w http.ResponseWriter, r *http.Request) {
	v, _ := s.staticBlocksPage()
	v.Flash = s.flashMsg(w, r)
	v.Rows = pageModelRows(r, v.Rows, &v.Pager)
	render(w, s.log, "adaptive_statics.html", v)
}

func staticBlockDraftKey(change configmap.StaticBlockDraft) string {
	if change.Kind == configmap.ChangeCreate {
		return "name:" + change.Name
	}
	return fmt.Sprintf("%s\x00%d", change.File, change.Offset)
}

func (s *Server) stageStaticBlock(change configmap.StaticBlockDraft, shown string) (adaptiveStagedChange, adaptiveSaveOutcome, error) {
	return s.stagedConfigChange(configmap.Draft{StaticBlocks: []configmap.StaticBlockDraft{change}}, func(pending configmap.Draft) configmap.Draft {
		pending.StaticBlocks = mergeNamedDraft(pending.StaticBlocks, change, staticBlockDraftKey,
			func(_, next configmap.StaticBlockDraft) configmap.StaticBlockDraft { return next })
		return pending
	}, &shown)
}

func (s *Server) checkStaticBlock(r *http.Request, staged adaptiveStagedChange) string {
	masked, err := birdcfg.MaskConfigSecrets(staged.candidate.parsed.Logical)
	if err != nil {
		return "Could not prepare the candidate for BIRD validation."
	}
	result := birdconf.Check(r.Context(), s.birdBinary, masked)
	if !result.OK || result.Skipped != "" {
		return "BIRD could not validate the candidate: " + strings.TrimSpace(result.Output+" "+result.Skipped)
	}
	return ""
}

func (s *Server) handleAdaptiveStaticRouteDelete(w http.ResponseWriter, r *http.Request) {
	if !s.writeGuard(w) || s.refuseRemotePinOnLocalSelection(w, r, adaptiveStaticRoutesPath) {
		return
	}
	finish, shown, ok := s.beginAdaptiveObjectWrite(w, r, "Static routes")
	if !ok {
		return
	}
	defer finish()
	v, _ := s.staticBlocksPage()
	if v.Err != "" || !v.CanEdit {
		s.flashRedirect(w, r, adaptiveStaticRoutesPath, v.Err+v.Why, true)
		return
	}
	i := slices.IndexFunc(v.Rows, func(row staticBlockRow) bool { return row.ID == r.PathValue("id") })
	if i < 0 {
		http.NotFound(w, r)
		return
	}
	if shown != v.DraftView {
		http.Error(w, staleDraftViewRefusal, http.StatusConflict)
		return
	}
	row := v.Rows[i]
	if row.ReadOnly || row.Pending == "Pending removal" {
		http.Error(w, "This static protocol cannot be removed here.", http.StatusConflict)
		return
	}
	change := configmap.StaticBlockDraft{Kind: configmap.ChangeDelete, File: row.File, FileHash: row.FileHash, Offset: row.Offset}
	message, err := s.saveStaticBlock(r, change, shown, row.Label)
	if err != nil {
		s.serverError(w, "stage static protocol removal", err)
		return
	}
	if message != "" {
		s.flashRedirect(w, r, adaptiveStaticRoutesPath, message, true)
		return
	}
	s.flashRedirect(w, r, adaptiveStaticRoutesPath, "Static protocol removal staged.", false)
}

func (s *Server) saveStaticBlock(r *http.Request, change configmap.StaticBlockDraft, shown, label string) (string, error) {
	staged, outcome, err := s.stageStaticBlock(change, shown)
	if err != nil || stagedConfigRefused(outcome) {
		return adaptiveOutcomeText(outcome), err
	}
	if refusal := s.checkStaticBlock(r, staged); refusal != "" {
		return refusal, nil
	}
	outcome, err = s.saveStagedConfigChange(r, staged, func(revision int64) string {
		verb := "updated"
		switch change.Kind {
		case configmap.ChangeCreate:
			verb = "created"
		case configmap.ChangeDelete:
			verb = "removed"
		}
		return fmt.Sprintf("saved pending config draft revision %d: static protocol %s %s", revision, label, verb)
	})
	return adaptiveOutcomeText(outcome), err
}
