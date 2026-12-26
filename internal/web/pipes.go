package web

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
	birdconf "github.com/valcryst/birdy-ng/internal/render"
)

const pipesPath = "/policies/pipes"

type pipePage struct {
	Active, Flash, Err, Why, DraftView string
	ReadOnly, Adaptive, CanWrite       bool
	Rows                               []pipeRow
	Configured                         []pipeConfigRow
	PendingCreates                     []string
	Config                             *pipeConfigRow
	Detail                             *protoRow
	Output, Primary, Secondary, Tab    string
	Block, EditLabel                   string
	ImportFilter, ExportFilter         string
	New, ConfirmDelete                 bool
	Form                               pipeForm
	RawBlock                           string
	Edit                               *pipeEditBuilder
	pipeSource                         adaptiveConfig
	pipePending                        configmap.Draft
	pipePreviewPartial                 bool
	Tables, Filters                    []string
	// kernelFamily turns the page into the channel of a kernel protocol, which takes
	// the same table and policies as a pipe but no peer table.
	kernelFamily string
}

type pipeConfigRow struct {
	configmap.Pipe
	ID, Pending, Inherited string
	pendingName            *string
	pendingHead            bool
}

func (p pipeConfigRow) editName() string {
	if p.pendingName != nil {
		return *p.pendingName
	}
	return p.Name
}

func (p pipeConfigRow) Label() string {
	if p.Name != "" {
		return p.Name
	}
	return "Anonymous pipe"
}

type pipeRow struct {
	Live   *protoRow
	Config *pipeConfigRow
	Tables string
}

func (r pipeRow) Label() string {
	if r.Config != nil && r.Config.Name != "" {
		return r.Config.Name
	}
	if r.Live != nil {
		return r.Live.Name
	}
	if r.Config != nil {
		return r.Config.Label()
	}
	return ""
}

type pipeTables struct{ primary, peer string }

func (p pipeTables) complete() bool { return p.primary != "" && p.peer != "" }

func livePipeTables(live protoRow) pipeTables {
	primary, peer, _ := strings.Cut(live.Info, " <=> ")
	return pipeTables{primary, peer}
}

func autoPipeName(name string) bool {
	suffix, ok := strings.CutPrefix(name, "pipe")
	return ok && suffix != "" && suffix[0] != '0' && strings.Trim(suffix, "0123456789") == ""
}

func pipeRows(live []protoRow, config []pipeConfigRow) []pipeRow {
	rows := make([]pipeRow, len(live))
	named := make(map[string]int)
	for i := range live {
		rows[i] = pipeRow{Live: &live[i], Tables: live[i].Info}
		named[live[i].Name] = i
	}
	matched := make([]bool, len(config))
	anonymous := make(map[pipeTables][]int)
	for i, p := range config {
		if p.Name != "" {
			if j, ok := named[p.Name]; ok {
				rows[j].Config = &config[i]
				matched[i] = true
			}
		} else if tables := (pipeTables{p.Table, p.PeerTable}); tables.complete() {
			anonymous[tables] = append(anonymous[tables], i)
		}
	}
	// Auto names depend on parse order. Link only an unambiguous ordered table pair.
	candidates := make(map[pipeTables][]int)
	for i, row := range rows {
		if row.Config == nil && autoPipeName(row.Live.Name) {
			tables := livePipeTables(*row.Live)
			candidates[tables] = append(candidates[tables], i)
		}
	}
	for tables, indices := range anonymous {
		if live := candidates[tables]; len(indices) == 1 && len(live) == 1 {
			i := indices[0]
			rows[live[0]].Config = &config[i]
			matched[i] = true
		}
	}
	for i, p := range config {
		if !matched[i] {
			tables := p.Table
			if p.PeerTable != "" {
				if tables == "" {
					tables = "?"
				}
				tables += " <=> " + p.PeerTable
			}
			rows = append(rows, pipeRow{Config: &config[i], Tables: tables})
		}
	}
	return rows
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
	v.pipeSource, v.pipePending = source, held.Pending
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
		row := pipeConfigRow{Pipe: pipe, ID: hashBytes([]byte(key + "\x00" + pipe.FileHash))}
		if change, ok := staged[key]; ok {
			if change.Kind == configmap.ChangeDelete {
				row.Pending = "pending removal"
			} else {
				row.Pending = "pending edit"
				row.Body = change.Body
				row.pendingName = change.SetName
				if change.Head != nil {
					row.Head, row.pendingHead = *change.Head, true
					if block, err := configmap.ReadDeclaredBlock(configmap.PipeBlock, row.Head+"\n}"); err == nil {
						row.Template = block.Template
					}
				}
			}
		}
		row.Body = birdconf.MaskPasswords(row.Body)
		v.Configured = append(v.Configured, row)
	}
	resolvePipeRowTables(source.parsed, v.Configured)
}

func livePipes(protocols []birdc.ProtocolSummary) []protoRow {
	var rows []protoRow
	for _, protocol := range protocols {
		if row := protoRowFromSummary(protocol); row.IsPipe() {
			row.Up = row.State == "up"
			rows = append(rows, row)
		}
	}
	return rows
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
	v.Rows = pipeRows(livePipes(snap.Protocols), v.Configured)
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
	live := livePipes(s.poller.Snapshot().Protocols)
	i := slices.IndexFunc(live, func(row protoRow) bool { return row.Name == name })
	if i < 0 {
		http.NotFound(w, r)
		return
	}
	v.Detail = &live[i]
	v.Tab = tabParam(r, "general", "bird")
	tables := livePipeTables(*v.Detail)
	v.Primary, v.Secondary = tables.primary, tables.peer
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
		v.Config = pipeRows(live, v.Configured)[i].Config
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
	if v.New && v.Err == "" {
		v.Config = &pipeConfigRow{}
	} else if !v.New {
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
	if v.Config != nil {
		s.preparePipeEditor(&v)
		v.EditLabel = v.Config.Label()
		if !v.New && v.Config.Name == "" {
			for _, row := range pipeRows(livePipes(s.poller.Snapshot().Protocols), v.Configured) {
				if row.Config == v.Config && row.Live != nil {
					v.EditLabel = row.Live.Name
					break
				}
			}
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

func (s *Server) handlePipeDelete(w http.ResponseWriter, r *http.Request) {
	v, ok := s.pipePage(w)
	if !ok {
		return
	}
	if !v.Adaptive {
		http.NotFound(w, r)
		return
	}
	if !s.writeGuard(w) || s.refuseRemotePinOnLocalSelection(w, r, pipesPath) {
		return
	}
	finish, shown, ok := s.beginAdaptiveObjectWrite(w, r, "Pipes")
	if !ok {
		return
	}
	defer finish()
	s.loadPipeConfig(&v)
	if v.Err != "" {
		s.flashRedirect(w, r, pipesPath, v.Err, true)
		return
	}
	i := slices.IndexFunc(v.Configured, func(row pipeConfigRow) bool { return row.ID == r.PathValue("id") })
	if i < 0 {
		http.NotFound(w, r)
		return
	}
	if !v.CanWrite {
		s.flashRedirect(w, r, pipesPath, v.Why, true)
		return
	}
	row := v.Configured[i]
	if row.Pending == "pending removal" {
		http.Error(w, "The pending draft already removes this pipe.", http.StatusConflict)
		return
	}
	change := configmap.PipeDraft{Kind: configmap.ChangeDelete, File: row.File, FileHash: row.FileHash, Offset: row.Offset}
	outcome, err := s.savePipeChange(r, change, shown, "Pipe removal staged.")
	if err != nil {
		s.serverError(w, "save the pipe draft", err)
		return
	}
	if outcome.Revision == 0 {
		s.flashRedirect(w, r, pipesPath, adaptiveOutcomeText(outcome), true)
		return
	}
	s.flashRedirect(w, r, pipesPath, "Pipe removal staged.", false)
}

func (s *Server) stagePipe(w http.ResponseWriter, r *http.Request, v pipePage, shown string) {
	row := v.Config
	change := configmap.PipeDraft{File: row.File, FileHash: row.FileHash, Offset: row.Offset}
	message := "Pipe change staged."
	switch action := r.PostForm.Get("action"); {
	case v.New && action == "save":
		change.Kind = configmap.ChangeCreate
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
	if change.Kind != configmap.ChangeDelete && !fillPipeBlockChange(r, &v, &change, false) {
		render(w, s.log, "pipes.html", v)
		return
	}
	outcome, err := s.savePipeChange(r, change, shown, message)
	if err != nil {
		s.serverError(w, "save the pipe draft", err)
		return
	}
	if outcome.Revision != 0 {
		s.flashRedirect(w, r, pipesPath, message, false)
		return
	}
	v.Err = adaptiveOutcomeText(outcome)
	if v.New {
		v.Block = ""
	}
	render(w, s.log, "pipes.html", v)
}

func (v *pipePage) shownBlock() string {
	shown := v.Config.Pipe
	shown.Name = v.Config.editName()
	return normalizePolicyEditorText(shown.BlockText())
}

func fillPipeBlockChange(r *http.Request, v *pipePage, change *configmap.PipeDraft, preview bool) bool {
	row := v.Config
	block := strings.ReplaceAll(r.PostForm.Get("block"), "\r\n", "\n")
	if r.PostForm.Get("mode") == pipeModeFields {
		if v.Form.Problem != "" {
			v.Err = "The fields cannot edit this pipe. Use BIRD block."
			return false
		}
		if v.New && len(block) <= maxRawConfig && block != "" {
			if raw, err := birdcfg.MaskConfigSecrets(block); err == nil {
				v.RawBlock = raw
			}
		}
		generated, err := v.postPipeBuilder(r, v.New && preview)
		if err != nil {
			v.Err = err.Error()
			return false
		}
		block = generated
	} else {
		if v.New && !preview {
			// Preserve the inactive builder fields if staging the raw block fails.
			_, _ = v.postPipeBuilder(r, false)
		}
		v.Form.Raw = true
	}
	if len(block) > maxRawConfig {
		v.Err = "The pipe block is too large."
		return false
	}
	masked, err := birdcfg.MaskConfigSecrets(block)
	if err != nil {
		v.Err = "The pipe block contains an invalid token."
		return false
	}
	if !v.New {
		v.Block = masked
	}
	if v.Form.Raw {
		v.RawBlock = masked
	}
	submitted, ok := configmap.ParsePipeBlock(block)
	shown, _ := configmap.ParsePipeBlock(v.shownBlock())
	headChanged := submitted.Head != shown.Head
	switch {
	case !ok:
		v.Err = "Enter exactly one complete protocol pipe block."
	case v.New && submitted.Name == "":
		v.Err = "Give the new pipe a name."
	case v.New && slices.Contains(v.PendingCreates, submitted.Name):
		v.Err = "A pending draft already creates this pipe. Apply or discard it under Changes first."
	case !v.New && !preview && !headChanged && submitted.Name == row.editName() && submitted.Body == strings.ReplaceAll(row.Body, "\r\n", "\n"):
		v.Err = "The pipe did not change."
	}
	if v.Err != "" {
		return false
	}
	change.Body = submitted.Body
	if headChanged || row.pendingHead {
		change.Head = &submitted.Head
	}
	if v.New {
		change.Name = submitted.Name
		if display, ok := configmap.ParsePipeBlock(masked); ok {
			v.Block = display.BlockText()
		}
	} else if submitted.Name != row.Name {
		change.SetName = &submitted.Name
	}
	return true
}

// savePipeChange stages and stores one pipe change after BIRD accepts the candidate.
func (s *Server) savePipeChange(r *http.Request, change configmap.PipeDraft, shown, message string) (adaptiveSaveOutcome, error) {
	staged, outcome, err := s.stagePipeCandidate(change, shown)
	if err != nil || stagedConfigRefused(outcome) {
		return outcome, err
	}
	if refusal := s.checkPipeCandidate(r, staged); refusal != "" {
		return adaptiveSaveOutcome{Err: refusal}, nil
	}
	return s.saveStagedConfigChange(r, staged, func(revision int64) string {
		return fmt.Sprintf("%s Draft revision %d.", message, revision)
	})
}

func (s *Server) stagePipeCandidate(change configmap.PipeDraft, shown string) (adaptiveStagedChange, adaptiveSaveOutcome, error) {
	fresh := configmap.Draft{Pipes: []configmap.PipeDraft{change}}
	return s.stagedConfigChange(fresh, func(pending configmap.Draft) configmap.Draft {
		pending.Pipes = mergeNamedDraft(pending.Pipes, change, pipeDraftKey, func(_, next configmap.PipeDraft) configmap.PipeDraft { return next })
		return pending
	}, &shown)
}

func (s *Server) checkPipeCandidate(r *http.Request, staged adaptiveStagedChange) string {
	masked, err := birdcfg.MaskConfigSecrets(staged.candidate.parsed.Logical)
	if err != nil {
		return "Could not prepare the candidate for validation."
	}
	if result := birdconf.Check(r.Context(), s.birdBinary, masked); !result.OK || result.Skipped != "" {
		return "BIRD could not validate the candidate: " + strings.TrimSpace(result.Output+" "+result.Skipped)
	}
	return ""
}

func pipeDraftKey(change configmap.PipeDraft) string {
	if change.Kind == configmap.ChangeCreate {
		return "name:" + change.Name
	}
	return fmt.Sprintf("%s\x00%d", change.File, change.Offset)
}
