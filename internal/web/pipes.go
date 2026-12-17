package web

import (
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
	birdconf "github.com/valcryst/birdy-ng/internal/render"
)

const pipesPath = "/policies/pipes"

type pipePage struct {
	Active, Flash, Err, Why, DraftView string
	ReadOnly, Adaptive, CanWrite       bool
	Live                               []protoRow
	Configured                         []pipeConfigRow
	PendingCreates                     []string
	Config                             *pipeConfigRow
	Detail                             *protoRow
	Output, Primary, Secondary, Tab    string
	ImportFilter, ExportFilter         string
	New, ConfirmDelete                 bool
}

type pipeConfigRow struct {
	configmap.Pipe
	ID, Location, Pending string
}

func (p pipeConfigRow) Label() string {
	if p.Name != "" {
		return p.Name
	}
	return "Anonymous pipe"
}

func (s *Server) pipePage(w http.ResponseWriter) (pipePage, bool) {
	adaptive, ok := s.adaptiveConfigMode(w)
	return pipePage{Active: "policies/pipes", ReadOnly: s.readOnly, Adaptive: adaptive}, ok
}

func (s *Server) loadPipeConfig(v *pipePage) {
	source, err := s.readAdaptiveConfig()
	if err != nil {
		v.Err = err.Error()
		return
	}
	held, err := s.readAdaptiveObjectDraft(source)
	switch {
	case err != nil:
		v.Why = "The config draft could not be read."
	case held.Status.Stale:
		v.Why = "The config files changed. Discard the stale draft under Changes before editing."
	case held.Present:
		v.Why = adaptiveObjectRefusal(&held.Status)
	}
	v.DraftView = held.Status.ViewToken
	v.CanWrite = !s.readOnly && v.Why == ""
	staged := make(map[string]configmap.PipeDraft, len(held.Pending.Pipes))
	for _, change := range held.Pending.Pipes {
		if change.Kind == configmap.ChangeCreate {
			v.PendingCreates = append(v.PendingCreates, change.Name)
		} else {
			staged[pipeDraftKey(change)] = change
		}
	}
	for _, pipe := range configmap.Pipes(source.parsed) {
		key := pipeDraftKey(configmap.PipeDraft{File: pipe.File, Offset: pipe.Offset})
		path, err := filepath.Rel(s.configDir(), pipe.File)
		if err != nil {
			path = pipe.File
		}
		row := pipeConfigRow{Pipe: pipe, ID: hashBytes([]byte(key + "\x00" + pipe.FileHash)), Location: fmt.Sprintf("%s:%d", path, pipe.Line)}
		if change, ok := staged[key]; ok {
			if change.Kind == configmap.ChangeDelete {
				row.Pending = "pending removal"
			} else {
				row.Pending = "pending edit"
				row.Body = change.Body
			}
		}
		row.Body = birdconf.MaskPasswords(row.Body)
		v.Configured = append(v.Configured, row)
	}
}

func (s *Server) handlePipes(w http.ResponseWriter, r *http.Request) {
	v, ok := s.pipePage(w)
	if !ok {
		return
	}
	v.Flash = s.flashMsg(w, r)
	if v.Adaptive {
		s.loadPipeConfig(&v)
	}
	snap := s.poller.Snapshot()
	rows, _, _ := buildProtoRows(snap)
	for _, row := range rows {
		if row.IsPipe() {
			v.Live = append(v.Live, row)
		}
	}
	if snap.Err != nil {
		v.Why = strings.TrimSpace(v.Why + " BIRD poll failed: " + snap.Err.Error())
	}
	render(w, s.log, "pipes.html", v)
}

func (s *Server) handlePipeLive(w http.ResponseWriter, r *http.Request) {
	v, ok := s.pipePage(w)
	if !ok {
		return
	}
	name := r.PathValue("name")
	live, found := s.liveStates()[name]
	if !found || !live.IsPipe() {
		http.NotFound(w, r)
		return
	}
	v.Detail = &live
	v.Tab = tabParam(r, "general", "bird")
	v.Primary, v.Secondary, _ = strings.Cut(live.Info, " <=> ")
	if detail, err := s.client.ProtocolDetail(r.Context(), name); err != nil {
		v.Err = "BIRD could not provide pipe details: " + err.Error()
	} else if detail.Summary.Name == name && strings.EqualFold(detail.Summary.Proto, "Pipe") {
		v.Detail = &protoRow{Name: name, State: detail.Summary.State, Since: detail.Summary.Since, Up: detail.Summary.State == "up"}
		v.Output = birdconf.MaskPasswords(strings.Join(detail.RawLines, "\n"))
		for _, channel := range detail.Channels {
			if channel.Table != "" && channel.PeerTable != "" {
				v.Primary, v.Secondary = channel.Table, channel.PeerTable
				v.ImportFilter, v.ExportFilter = channel.ImportFilter, channel.ExportFilter
				break
			}
		}
	} else {
		v.Err = "BIRD did not return details for this pipe."
	}
	if v.Adaptive {
		s.loadPipeConfig(&v)
		for i := range v.Configured {
			if v.Configured[i].Name == name {
				v.Config = &v.Configured[i]
				break
			}
		}
	}
	render(w, s.log, "pipes.html", v)
}

func (s *Server) handlePipeConfig(w http.ResponseWriter, r *http.Request) {
	v, ok := s.pipePage(w)
	if !ok {
		return
	}
	if !v.Adaptive {
		http.NotFound(w, r)
		return
	}
	var shown string
	if r.Method == http.MethodPost {
		if !s.writeGuard(w) || s.refuseRemotePinOnLocalSelection(w, r, pipesPath) {
			return
		}
		finish, view, ok := s.beginAdaptiveObjectWrite(w, r, "Pipes")
		if !ok {
			return
		}
		defer finish()
		shown = view
	}
	s.loadPipeConfig(&v)
	id := r.PathValue("id")
	v.New = id == ""
	if v.New {
		v.Config = &pipeConfigRow{}
	} else {
		for i := range v.Configured {
			if v.Configured[i].ID == id {
				v.Config = &v.Configured[i]
				break
			}
		}
		if v.Config == nil && v.Err == "" {
			if r.Method == http.MethodPost {
				http.Error(w, staleDraftViewRefusal, http.StatusConflict)
			} else {
				http.NotFound(w, r)
			}
			return
		}
	}
	if r.Method == http.MethodPost && v.CanWrite && shown != v.DraftView {
		v.Err = staleDraftViewRefusal
		v.CanWrite = false
	}
	v.ConfirmDelete = !v.New && r.URL.Query().Get("delete") == "1"
	switch {
	case r.Method != http.MethodPost, !v.CanWrite:
		render(w, s.log, "pipes.html", v)
	case v.Config.Pending == "pending removal":
		http.Error(w, "The pending draft already removes this pipe.", http.StatusConflict)
	default:
		s.stagePipe(w, r, v, shown)
	}
}

func (s *Server) stagePipe(w http.ResponseWriter, r *http.Request, v pipePage, shown string) {
	row := v.Config
	change := configmap.PipeDraft{File: row.File, FileHash: row.FileHash, Offset: row.Offset}
	message := "Pipe change staged."
	switch action := r.PostForm.Get("action"); {
	case v.New && action == "save":
		change.Kind = configmap.ChangeCreate
		change.Name = strings.TrimSpace(r.PostForm.Get("name"))
		row.Name = change.Name
		if slices.Contains(v.PendingCreates, change.Name) {
			v.Err = "A pending draft already creates this pipe. Apply or discard it under Changes first."
			render(w, s.log, "pipes.html", v)
			return
		}
		message = "New pipe staged."
	case !v.New && action == "save":
		change.Kind = configmap.ChangeUpdate
	case !v.New && action == "delete":
		change.Kind = configmap.ChangeDelete
		v.ConfirmDelete = true
		message = "Pipe removal staged."
	default:
		http.Error(w, "Unknown pipe action.", http.StatusBadRequest)
		return
	}
	if change.Kind != configmap.ChangeDelete {
		body := strings.ReplaceAll(r.PostForm.Get("body"), "\r\n", "\n")
		if len(body) > maxRawConfig {
			v.Err = "The pipe block is too large."
			render(w, s.log, "pipes.html", v)
			return
		}
		masked, err := birdcfg.MaskConfigSecrets(body)
		if err != nil {
			v.Err = "The pipe body contains an invalid token."
			render(w, s.log, "pipes.html", v)
			return
		}
		if change.Kind == configmap.ChangeUpdate && body == row.Body {
			v.Err = "The pipe did not change."
			render(w, s.log, "pipes.html", v)
			return
		}
		change.Body, row.Body = body, masked
	}
	fresh := configmap.Draft{Pipes: []configmap.PipeDraft{change}}
	staged, outcome, err := s.stagedConfigChange(fresh, func(pending configmap.Draft) configmap.Draft {
		pending.Pipes = mergeNamedDraft(pending.Pipes, change, pipeDraftKey, func(_, next configmap.PipeDraft) configmap.PipeDraft { return next })
		return pending
	}, &shown)
	if err != nil {
		s.serverError(w, "build the pipe draft", err)
		return
	}
	if stagedConfigRefused(outcome) {
		v.Err = adaptiveOutcomeText(outcome)
	} else if masked, err := birdcfg.MaskConfigSecrets(staged.candidate.parsed.Logical); err != nil {
		v.Err = "Could not prepare the candidate for validation."
	} else if result := birdconf.Check(r.Context(), s.birdBinary, masked); !result.OK || result.Skipped != "" {
		v.Err = "BIRD could not validate the candidate: " + strings.TrimSpace(result.Output+" "+result.Skipped)
	} else {
		outcome, err = s.saveStagedConfigChange(r, staged, func(revision int64) string {
			return fmt.Sprintf("%s Draft revision %d.", message, revision)
		})
		if err != nil {
			s.serverError(w, "save the pipe draft", err)
			return
		}
		if outcome.Revision != 0 {
			s.flashRedirect(w, r, pipesPath, message, false)
			return
		}
		v.Err = adaptiveOutcomeText(outcome)
	}
	render(w, s.log, "pipes.html", v)
}

func pipeDraftKey(change configmap.PipeDraft) string {
	if change.Kind == configmap.ChangeCreate {
		return "name:" + change.Name
	}
	return fmt.Sprintf("%s\x00%d", change.File, change.Offset)
}
