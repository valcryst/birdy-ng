package web

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
	birdconf "github.com/valcryst/birdy-ng/internal/render"
)

const (
	internalPendingRemoval = "pending removal"
	internalPendingEdit    = "pending edit"
)

type internalEditor struct {
	New, ConfirmDelete, CanWrite bool
	Protocol, URL, File, Label   string
	Pending                      string
	Name                         string
	// Raw is the BIRD block editor; Problem says why the form is not offered.
	Raw            bool
	Problem        string
	RawBlock, Code string

	Description *internalOptionView
	KernelTable *internalOptionView
	Options     []*internalOptionView
	Other       []string

	Interfaces        []internalInterfaceView
	InterfacesWritten string

	Family     string
	FamilyOpen bool
	Channel    *pipePage
	Families   []*internalFamilyView

	// declared is the block as the files state it, block the one the form shows.
	declared configmap.InternalBlock
	block    configmap.InternalBlock
	fields   configmap.InternalFields
	options  []*internalOptionView
	partial  bool
}

type internalFamilyView struct {
	Family, Table, Default string
	On, Disabled           bool
	Tables                 []string
}

func (e internalEditor) Template() string    { return e.block.Template }
func (e internalEditor) WithPreferred() bool { return e.Protocol == "device" }

func (e internalEditor) BlankInterface() internalInterfaceView {
	return internalInterfaceView{WithPreferred: e.WithPreferred(), Disabled: !e.CanWrite}
}

func internalDraftKey(change configmap.InternalDraft) string {
	return change.Protocol + "\x00" + pipeDraftKey(change.PipeDraft)
}

func internalBlockID(block configmap.InternalBlock) string {
	return hashBytes([]byte(block.Protocol + "\x00" + block.File + "\x00" + strconv.Itoa(block.Offset) + "\x00" + block.FileHash))
}

func (s *Server) loadInternalDraft(v *internalPage) {
	held, err := s.readAdaptiveObjectDraft(v.source)
	switch {
	case err != nil:
		v.Why = "The config draft could not be read."
	case held.Status.Stale:
		v.Why = "The config files changed. Discard the stale draft under Changes before editing."
	case held.Present:
		v.Why = adaptiveObjectRefusal(&held.Status)
	}
	v.DraftView, v.pending = held.Status.ViewToken, held.Pending
	v.CanWrite = !s.readOnly && v.Why == ""
	pendingDevice := false
	for _, change := range held.Pending.Internal {
		if change.Kind != configmap.ChangeCreate {
			continue
		}
		pendingDevice = pendingDevice || change.Protocol == "device"
		if change.Protocol == v.Kind.Key {
			v.PendingCreates = append(v.PendingCreates, change.Name)
		}
	}
	v.NoDevice = !pendingDevice && len(configmap.DeviceProtocols(v.source.parsed)) == 0
	for _, block := range configmap.InternalBlocks(v.source.parsed, v.Kind.Key) {
		at := slices.IndexFunc(v.Rows, func(row internalRow) bool {
			return row.span.File == block.File && row.span.Start.Offset == block.Offset
		})
		if at < 0 {
			continue
		}
		v.Rows[at].EditHref = "/internal/" + v.Kind.Key + "/config/" + internalBlockID(block)
		if change, staged := v.stagedChange(block); staged {
			v.Rows[at].Pending = internalPendingEdit
			if change.Kind == configmap.ChangeDelete {
				v.Rows[at].Pending = internalPendingRemoval
			}
		}
	}
	if v.Kind.Key != "kernel" {
		return
	}
	for _, conflict := range kernelTableConflicts(v.source.parsed) {
		for at := range v.Rows {
			if slices.Contains(conflict.spans, v.Rows[at].span) {
				v.Rows[at].Conflict = conflict.String()
			}
		}
	}
}

func (v internalPage) stagedChange(block configmap.InternalBlock) (configmap.InternalDraft, bool) {
	at := slices.IndexFunc(v.pending.Internal, func(change configmap.InternalDraft) bool {
		return change.Protocol == block.Protocol && change.Kind != configmap.ChangeCreate && change.File == block.File && change.Offset == block.Offset
	})
	if at < 0 {
		return configmap.InternalDraft{}, false
	}
	return v.pending.Internal[at], true
}

type kernelTableConflict struct {
	table, family string
	spans         []birdcfg.Span
}

func (c kernelTableConflict) String() string {
	return "More than one kernel protocol uses " + c.family + " kernel table " + c.table + ". BIRD starts only the first one."
}

// kernelTableConflicts finds what "bird -p" does not: BIRD accepts two kernel
// protocols on one Linux table and only logs an error when it starts the second.
func kernelTableConflicts(parsed *birdcfg.ParsedConfig) []kernelTableConflict {
	var tables []kernelTableConflict
	for _, protocol := range configmap.KernelProtocols(parsed) {
		disabled := protocol.Setting("disabled")
		if protocol.IsTemplate || protocol.Problem != "" || disabled.Origin != 0 && switchedOn(disabled) {
			continue
		}
		table := protocol.Setting("kernel table").Value
		if table == "" {
			table = "254"
		}
		family, _, _ := strings.Cut(protocol.MainChannel, " ")
		at := slices.IndexFunc(tables, func(t kernelTableConflict) bool { return t.table == table && t.family == family })
		if at < 0 {
			at = len(tables)
			tables = append(tables, kernelTableConflict{table: table, family: family})
		}
		tables[at].spans = append(tables[at].spans, protocol.Span)
	}
	return slices.DeleteFunc(tables, func(t kernelTableConflict) bool { return len(t.spans) < 2 })
}

// newKernelConflict ignores a conflict the files already have, so it cannot block an
// unrelated change.
func newKernelConflict(before, after *birdcfg.ParsedConfig) string {
	known := kernelTableConflicts(before)
	for _, conflict := range kernelTableConflicts(after) {
		if !slices.ContainsFunc(known, func(k kernelTableConflict) bool { return k.String() == conflict.String() }) {
			return conflict.String()
		}
	}
	return ""
}

var errInternalMissing = errors.New("internal protocol not found")

func (s *Server) internalEditPage(kind internalKind, id string) (internalPage, error) {
	v := s.internalPage(kind)
	if v.Err != "" {
		return v, nil
	}
	e := &internalEditor{New: id == "", CanWrite: v.CanWrite, Protocol: kind.Key, Family: "ipv4", FamilyOpen: true}
	v.Edit = e
	if e.New {
		e.URL, e.Label = "/internal/"+kind.Key+"/new", "new"
		e.block.Protocol = kind.Key
		if kind.Key == "direct" {
			e.block.Body = "  ipv4;\n  ipv6;"
		}
	} else {
		blocks := configmap.InternalBlocks(v.source.parsed, kind.Key)
		at := slices.IndexFunc(blocks, func(b configmap.InternalBlock) bool { return internalBlockID(b) == id })
		if at < 0 {
			return v, errInternalMissing
		}
		e.declared, e.block = blocks[at], blocks[at]
		e.URL = "/internal/" + kind.Key + "/config/" + id
		row := slices.IndexFunc(v.Rows, func(r internalRow) bool { return r.EditHref == e.URL })
		e.Label, e.Pending = v.Rows[row].Label(), v.Rows[row].Pending
		if change, staged := v.stagedChange(e.declared); staged && change.Kind != configmap.ChangeDelete {
			e.showStaged(change)
		}
		e.CanWrite = v.CanWrite && e.Pending != internalPendingRemoval
	}
	e.Name = e.block.Name
	masked, err := birdcfg.MaskConfigSecrets(e.block.Body)
	if err != nil {
		v.Err = "Birdy withholds this declaration: its secrets could not be masked."
		v.Edit = nil
		return v, nil
	}
	e.block.Body = strings.ReplaceAll(masked, "\r\n", "\n")
	if !e.New {
		e.Code = normalizePolicyEditorText(e.block.BlockText())
		e.RawBlock = e.Code
	}
	s.loadInternalForm(&v)
	return v, nil
}

func (e *internalEditor) showStaged(change configmap.InternalDraft) {
	e.block.Body = change.Body
	if change.SetName != nil {
		e.block.Name = *change.SetName
	}
	if change.Head != nil {
		e.block.Head = *change.Head
		if shown, err := configmap.ParseInternalBlock(e.Protocol, *change.Head+"\n}"); err == nil {
			e.block.Template = shown.Template
		}
	}
}

func (s *Server) loadInternalForm(v *internalPage) {
	e := v.Edit
	fields, err := configmap.ParseInternalFields(e.Protocol, e.block.Body)
	if err != nil {
		e.Raw, e.Problem = true, "The form cannot show this protocol ("+err.Error()+"). Edit it as BIRD block."
		return
	}
	e.fields, e.Other = fields, fields.Other
	e.options = readInternalOptions(e.Protocol, fields, !e.CanWrite)
	for _, option := range e.options {
		switch option.Key {
		case "description":
			e.Description = option
		case "kernel table":
			e.KernelTable = option
		default:
			e.Options = append(e.Options, option)
		}
	}
	if e.Protocol != "kernel" {
		e.loadInterfaces()
	}
	parsed, offset := s.internalSymbols(v)
	file := e.declared.File
	if e.New {
		file = parsed.Root.Source.Path
	}
	e.File = pipePage{pipeSource: v.source}.pipeFileLabel(file)
	switch e.Protocol {
	case "kernel":
		e.loadChannel(v.source, parsed, offset)
	case "direct":
		e.loadFamilies(v.source, parsed, offset)
	}
}

func (e *internalEditor) loadInterfaces() {
	views, ok := interfaceViews(e.fields, e.Protocol == "device", !e.CanWrite)
	if ok {
		e.Interfaces = views
		return
	}
	if e.InterfacesWritten = e.fields.InterfacesWritten; e.InterfacesWritten == "" {
		var lines []string
		for _, value := range e.fields.Interfaces {
			lines = append(lines, "interface "+value.Pattern)
		}
		e.InterfacesWritten = strings.Join(lines, "\n")
	}
}

// internalSymbols returns the config with the pending draft and where the block stands
// in it. The draft can move the block, so it is found by its order in the file.
func (s *Server) internalSymbols(v *internalPage) (*birdcfg.ParsedConfig, int) {
	e, saved := v.Edit, v.source.parsed
	effective := s.pipeConfigWithDraft(&pipePage{pipeSource: v.source, pipePending: v.pending})
	if e.New || effective == saved {
		return effective, e.declared.Offset
	}
	ordinal := 0
	for _, prior := range configmap.InternalBlocks(saved, e.Protocol) {
		change, staged := v.stagedChange(prior)
		if prior.File == e.declared.File && prior.Offset < e.declared.Offset && !(staged && change.Kind == configmap.ChangeDelete) {
			ordinal++
		}
	}
	for _, block := range configmap.InternalBlocks(effective, e.Protocol) {
		if block.File != e.declared.File {
			continue
		}
		if ordinal == 0 {
			return effective, block.Offset
		}
		ordinal--
	}
	return saved, e.declared.Offset
}

func (e *internalEditor) channelPage(source adaptiveConfig, parsed *birdcfg.ParsedConfig, offset int, family, body string) *pipePage {
	page := &pipePage{
		Adaptive: true, CanWrite: e.CanWrite, New: e.New, pipeSource: source, kernelFamily: family,
		Config: &pipeConfigRow{Pipe: configmap.Pipe{File: e.declared.File, Offset: offset, Body: body}},
		Form:   pipeFormFromBody(body),
	}
	page.loadPipeBuilder(parsed, offset)
	return page
}

func (e *internalEditor) loadChannel(source adaptiveConfig, parsed *birdcfg.ParsedConfig, offset int) {
	body := ""
	if len(e.fields.Channels) != 0 {
		// BIRD runs the last channel only and refuses two of different families.
		channel := e.fields.Channels[len(e.fields.Channels)-1]
		e.Family, e.FamilyOpen, body = channel.Family, false, channel.Body
	} else if !e.New {
		e.Family = ""
	}
	if len(e.fields.Channels) > 1 {
		e.Raw, e.Problem = true, "A kernel protocol takes one channel. Remove the other one in the BIRD block."
		return
	}
	if e.Family == "" {
		return
	}
	e.setChannel(e.channelPage(source, parsed, offset, e.Family, body))
}

func (e *internalEditor) setChannel(page *pipePage) {
	if page.Form.Problem != "" {
		e.Raw, e.Problem = true, page.Form.Problem
		return
	}
	e.Channel = page
	for _, option := range page.Edit.Options {
		switch {
		case option.Limit:
		case option.Written != "":
			e.Other = append(e.Other, e.Family+": "+option.Written)
		case option.Value != "":
			text := e.Family + ": " + option.Key + " " + option.Value
			if option.Action != "" {
				text += " action " + option.Action
			}
			e.Other = append(e.Other, text)
		}
	}
	for _, other := range page.Edit.Other {
		e.Other = append(e.Other, e.Family+": "+other)
	}
}

// ChannelTables hides tables of the other family once the family is settled.
func (e internalEditor) ChannelTables() []builderChoiceView {
	choices := e.Channel.EditTableNames(e.Channel.Form.Fields.Table)
	return slices.DeleteFunc(choices, func(c builderChoiceView) bool {
		if e.New {
			return c.Family != "ipv4" && c.Family != "ipv6"
		}
		return c.Family != "" && c.Family != e.Family
	})
}

func (e *internalEditor) loadFamilies(source adaptiveConfig, parsed *birdcfg.ParsedConfig, offset int) {
	for _, family := range []string{"ipv4", "ipv6"} {
		channel, on := e.fields.Channel(family)
		page := e.channelPage(source, parsed, offset, family, channel.Body)
		if page.Form.Problem != "" {
			e.Raw, e.Problem = true, page.Form.Problem
			return
		}
		view := &internalFamilyView{Family: family, On: on, Table: page.Form.Fields.Table, Default: "master" + family[3:], Disabled: !e.CanWrite}
		for _, name := range page.TableNames(view.Table) {
			if name == view.Table || page.Edit.families[name] == family {
				view.Tables = append(view.Tables, name)
			}
		}
		e.Families = append(e.Families, view)
		if rest, err := configmap.ApplyChannelFields(channel.Body, withoutTable(page.Form.Fields), nil); err == nil && strings.TrimSpace(rest) != "" {
			e.Other = append(e.Other, family+" { "+strings.TrimSpace(rest)+" }")
		}
	}
}

func withoutTable(fields configmap.PipeFields) configmap.PipeFields {
	fields.Table = ""
	return fields
}

// postForm turns the posted fields into the block they describe. It fills the views
// first, so a refused form comes back as it was sent.
func (e *internalEditor) postForm(r *http.Request, preview bool) (string, error) {
	statements, problem := postInternalOptions(r.PostForm, e.options)
	keep := func(err error) {
		if problem == nil {
			problem = err
		}
	}
	edit := configmap.InternalEdit{Options: statements, Channels: make(map[string]*configmap.InternalChannel)}
	if e.Protocol != "kernel" && e.InterfacesWritten == "" && r.PostForm.Has("ifacePattern") {
		posted := postedInterfaces(r.PostForm, e.WithPreferred())
		if !slices.Equal(posted, e.Interfaces) {
			var err error
			edit.SetInterfaces = true
			edit.Interfaces, err = interfaceStatements(posted, e.WithPreferred())
			keep(err)
			e.Interfaces = posted
		}
	}
	switch e.Protocol {
	case "kernel":
		keep(e.postChannel(r, &edit, preview && e.New))
	case "direct":
		keep(e.postFamilies(r, &edit))
	}
	if r.PostForm.Has("name") {
		e.Name = strings.TrimSpace(r.PostForm.Get("name"))
	}
	switch {
	case e.New && !birdc.SymbolName(e.Name):
		return "", errors.New("Give the new protocol a name made of letters, digits and underscores.")
	case e.Name != "" && e.Name != e.block.Name && !birdc.SymbolName(e.Name):
		return "", errors.New("Use letters, digits and underscores for the name, or leave it blank.")
	case problem != nil:
		return "", problem
	}
	body, err := configmap.ApplyInternalFields(e.Protocol, e.block.Body, edit)
	if err != nil {
		return "", err
	}
	next := e.block
	next.Name, next.Body, next.Head = e.Name, body, normalizePolicyEditorText(e.block.Head)
	return next.BlockText(), nil
}

func (e *internalEditor) postChannel(r *http.Request, edit *configmap.InternalEdit, partial bool) error {
	if e.Channel == nil || !r.PostForm.Has("table") {
		return nil
	}
	if e.New {
		if family := r.PostForm.Get("family"); family == "ipv4" || family == "ipv6" {
			e.Family = family
			e.Channel.kernelFamily, e.Channel.Edit.fixedFamily = family, family
		}
	}
	page := e.Channel
	stored := page.Form.Fields
	fields := stored
	fields.Table = strings.TrimSpace(r.PostForm.Get("table"))
	page.Form.Fields = fields
	replacements := make(map[string]string)
	var problem error
	for _, direction := range []*pipeDirectionView{&page.Edit.Import, &page.Edit.Export} {
		text, changed, err := page.postPipeDirection(r, direction, e.Family, partial)
		if err != nil && problem == nil {
			problem = err
		}
		if changed {
			replacements[direction.Direction] = strings.ReplaceAll(text, "\n", "\n  ")
		}
	}
	if err := page.Edit.postOptions(r, replacements); err != nil && problem == nil {
		problem = err
	}
	e.partial = page.pipePreviewPartial
	if problem != nil {
		return problem
	}
	if err := page.checkPipeTables(fields, stored); err != nil {
		return err
	}
	if family := page.Edit.families[fields.Table]; family != "" && family != e.Family {
		return fmt.Errorf("The table %s holds %s routes. Choose an %s table.", fields.Table, family, e.Family)
	}
	if !e.New && fields == stored && len(replacements) == 0 {
		return nil
	}
	body, err := configmap.ApplyChannelFields(page.Config.Body, fields, replacements)
	if err != nil {
		return err
	}
	edit.Channels[e.Family] = &configmap.InternalChannel{Family: e.Family, Body: body}
	return nil
}

func (e *internalEditor) postFamilies(r *http.Request, edit *configmap.InternalEdit) error {
	for _, view := range e.Families {
		if !r.PostForm.Has("channel_" + view.Family) {
			continue
		}
		was, table := view.On, view.Table
		view.On = r.PostForm.Get("channel_"+view.Family) == "on"
		view.Table = strings.TrimSpace(r.PostForm.Get("table_" + view.Family))
		if view.Table != "" && !slices.Contains(view.Tables, view.Table) {
			return fmt.Errorf("Choose an %s table the config declares.", view.Family)
		}
		switch {
		case !view.On && was:
			edit.Channels[view.Family] = nil
		case view.On && (!was || view.Table != table):
			channel, _ := e.fields.Channel(view.Family)
			fields, err := configmap.ParsePipeFields(channel.Body)
			if err != nil {
				return err
			}
			fields.Table = view.Table
			body, err := configmap.ApplyChannelFields(channel.Body, fields, nil)
			if err != nil {
				return err
			}
			edit.Channels[view.Family] = &configmap.InternalChannel{Family: view.Family, Body: body}
		}
	}
	return nil
}

func (e *internalEditor) change(r *http.Request, preview bool) (configmap.InternalDraft, error) {
	none := configmap.InternalDraft{}
	block := strings.ReplaceAll(r.PostForm.Get("block"), "\r\n", "\n")
	if len(block) > maxRawConfig {
		return none, errors.New("The block is too large.")
	}
	e.Raw = r.PostForm.Get("mode") != pipeModeFields
	if e.Raw {
		masked, err := birdcfg.MaskConfigSecrets(block)
		if err != nil {
			return none, errors.New("The block contains an invalid token.")
		}
		e.RawBlock = masked
	} else {
		if e.Problem != "" {
			return none, errors.New(e.Problem)
		}
		var err error
		if block, err = e.postForm(r, preview); err != nil {
			return none, err
		}
	}
	submitted, err := configmap.ParseInternalBlock(e.Protocol, block)
	if err != nil {
		return none, fmt.Errorf("Enter one complete protocol %s block: %w.", e.Protocol, err)
	}
	if e.Code, err = birdcfg.MaskConfigSecrets(submitted.BlockText()); err != nil {
		return none, errors.New("The block contains an invalid token.")
	}
	change := configmap.InternalDraft{Protocol: e.Protocol}
	change.Body = submitted.Body
	if e.New {
		if submitted.Name == "" {
			return none, errors.New("Give the new protocol a name.")
		}
		change.Kind, change.Name = configmap.ChangeCreate, submitted.Name
		if submitted.Template != "" {
			change.Head = &submitted.Head
		}
		return change, nil
	}
	if !preview && submitted.BlockText() == normalizePolicyEditorText(e.block.BlockText()) {
		return none, errors.New("Nothing changed.")
	}
	change.Kind, change.File, change.FileHash, change.Offset = configmap.ChangeUpdate, e.declared.File, e.declared.FileHash, e.declared.Offset
	if submitted.Name != e.declared.Name {
		change.SetName = &submitted.Name
	}
	if submitted.Head != normalizePolicyEditorText(e.declared.Head) {
		change.Head = &submitted.Head
	}
	return change, nil
}

// restartNote says what an apply does to running routes. It compares with the files,
// since those are what BIRD runs.
func (e internalEditor) restartNote(parsed *birdcfg.ParsedConfig, next string) string {
	if e.New {
		return ""
	}
	before, err := configmap.ParseInternalFields(e.Protocol, e.declared.Body)
	after, nextErr := configmap.ParseInternalFields(e.Protocol, next)
	if err != nil || nextErr != nil {
		return ""
	}
	changed := func(keys ...string) bool {
		return slices.ContainsFunc(keys, func(key string) bool { return before.Option(key) != after.Option(key) })
	}
	if disabled := plainSwitch(after.Option("disabled").Value); changed("disabled") && disabled == "on" {
		switch {
		case e.Protocol == "kernel" && e.persists(parsed):
			return "Applying this stops the protocol. Persist is on, so its routes stay in the kernel, but BIRD no longer updates them."
		case e.Protocol == "device":
			return "Applying this stops the protocol. BIRD then gets no news about interfaces."
		}
		return "Applying this stops the protocol and removes its routes."
	}
	switch e.Protocol {
	case "direct":
		if changed("check link") || !slices.EqualFunc(before.Interfaces, after.Interfaces,
			func(a, b configmap.InternalInterface) bool { return a.Pattern == b.Pattern }) {
			return "Applying this restarts the protocol. Its routes are gone for a moment."
		}
	case "kernel":
		moved := changed("kernel table", "metric")
		if !moved && !changed("scan time", "learn", "merge paths") && internalChannelTable(before) == internalChannelTable(after) {
			return ""
		}
		if !e.persists(parsed) {
			return "Applying this restarts the protocol, and BIRD removes all its kernel routes for a moment. To keep them, turn on persist and apply that first."
		}
		if moved {
			return "Applying this restarts the protocol. Persist keeps the old routes, so those with the old metric or in the old table stay until you delete them."
		}
	}
	return ""
}

func internalChannelTable(fields configmap.InternalFields) string {
	for _, channel := range fields.Channels {
		values, err := configmap.ParsePipeFields(channel.Body)
		if err == nil {
			return channel.Family + " " + values.Table
		}
	}
	return ""
}

// persists asks the running config, inherited values included: BIRD shuts the old
// protocol down with its old options.
func (e internalEditor) persists(parsed *birdcfg.ParsedConfig) bool {
	for _, protocol := range configmap.KernelProtocols(parsed) {
		if protocol.Span.File == e.declared.File && protocol.Span.Start.Offset == e.declared.Offset {
			persist := protocol.Setting("persist")
			return persist.Origin != 0 && switchedOn(persist)
		}
	}
	return false
}

// RemovalNote warns before the routes go, not after.
func (v internalPage) RemovalNote() string {
	switch {
	case v.Kind.Key == "device":
		return "Without a device protocol BIRD knows no interfaces, and most other protocols stop working."
	case v.Kind.Key == "direct":
		return "BIRD withdraws the routes of this protocol."
	case v.Edit.persists(v.source.parsed):
		return "Persist is on, so its routes stay in the kernel until you delete them."
	}
	return "BIRD removes all routes of this protocol from the kernel."
}

func (s *Server) stageInternal(r *http.Request, change configmap.InternalDraft, shown string) (adaptiveStagedChange, adaptiveSaveOutcome, error) {
	fresh := configmap.Draft{Internal: []configmap.InternalDraft{change}}
	staged, outcome, err := s.stagedConfigChange(fresh, func(pending configmap.Draft) configmap.Draft {
		pending.Internal = mergeNamedDraft(pending.Internal, change, internalDraftKey, func(_, next configmap.InternalDraft) configmap.InternalDraft { return next })
		return pending
	}, &shown)
	if err != nil || stagedConfigRefused(outcome) {
		return staged, outcome, err
	}
	files := staged.candidate.parsed.Files
	if conflict := newKernelConflict(staged.source.parsed, &birdcfg.ParsedConfig{Files: files, Root: files[0]}); conflict != "" {
		return staged, adaptiveSaveOutcome{Err: conflict}, nil
	}
	if refusal := s.checkPipeCandidate(r, staged); refusal != "" {
		return staged, adaptiveSaveOutcome{Err: refusal}, nil
	}
	return staged, outcome, nil
}

func (s *Server) handleInternalEdit(w http.ResponseWriter, r *http.Request) {
	kind, ok := requestedInternalKind(w, r)
	if !ok {
		return
	}
	adaptive, ok := s.adaptiveConfigMode(w)
	if !ok {
		return
	}
	if !adaptive {
		http.NotFound(w, r)
		return
	}
	list := "/internal/" + kind.Key
	post := r.Method == http.MethodPost
	var shown string
	if post {
		if !s.writeGuard(w) || s.refuseRemotePinOnLocalSelection(w, r, list) {
			return
		}
		finish, view, ok := s.beginAdaptiveObjectWrite(w, r, "Internal")
		if !ok {
			return
		}
		defer finish()
		shown = view
	}
	v, err := s.internalEditPage(kind, r.PathValue("id"))
	switch {
	case errors.Is(err, errInternalMissing) && post:
		http.Error(w, staleDraftViewRefusal, http.StatusConflict)
		return
	case errors.Is(err, errInternalMissing):
		http.NotFound(w, r)
		return
	case v.Edit == nil:
		render(w, s.log, "internal.html", v)
		return
	}
	v.Edit.ConfirmDelete = !v.Edit.New && r.URL.Query().Get("delete") == "1"
	if post && v.Edit.CanWrite && shown != v.DraftView {
		v.Err, v.Edit.CanWrite = staleDraftViewRefusal, false
	}
	if !post || !v.Edit.CanWrite {
		render(w, s.log, "internal.html", v)
		return
	}
	s.saveInternal(w, r, v, shown)
}

func (s *Server) saveInternal(w http.ResponseWriter, r *http.Request, v internalPage, shown string) {
	e := v.Edit
	list, message := "/internal/"+v.Kind.Key, v.Kind.Title+" change staged."
	var change configmap.InternalDraft
	switch action := r.PostForm.Get("action"); {
	case action == "delete" && !e.New:
		e.ConfirmDelete = true
		message = v.Kind.Title + " removal staged."
		change = configmap.InternalDraft{Protocol: e.Protocol, PipeDraft: configmap.PipeDraft{
			Kind: configmap.ChangeDelete, File: e.declared.File, FileHash: e.declared.FileHash, Offset: e.declared.Offset,
		}}
	case action == "save":
		var err error
		change, err = e.change(r, false)
		if err == nil && e.New && slices.Contains(v.PendingCreates, change.Name) {
			err = errors.New("A pending draft already creates this protocol. Apply or discard it under Changes first.")
		}
		if err != nil {
			v.Err = err.Error()
			render(w, s.log, "internal.html", v)
			return
		}
		if note := e.restartNote(v.source.parsed, change.Body); note != "" {
			message += " " + note
		}
	default:
		http.Error(w, "Unknown action.", http.StatusBadRequest)
		return
	}
	staged, outcome, err := s.stageInternal(r, change, shown)
	if err == nil && !stagedConfigRefused(outcome) {
		outcome, err = s.saveStagedConfigChange(r, staged, func(revision int64) string {
			return fmt.Sprintf("%s Draft revision %d.", message, revision)
		})
	}
	if err != nil {
		s.serverError(w, "save the internal protocol draft", err)
		return
	}
	if outcome.Revision != 0 {
		s.flashRedirect(w, r, list, message, false)
		return
	}
	v.Err = adaptiveOutcomeText(outcome)
	render(w, s.log, "internal.html", v)
}

func (s *Server) handleInternalPreview(w http.ResponseWriter, r *http.Request) {
	kind, ok := requestedInternalKind(w, r)
	if !ok {
		return
	}
	adaptive, ok := s.localAdaptiveObjectMode(w, r)
	if !ok {
		return
	}
	if !adaptive {
		writeJSON(w, previewResp{Err: "This preview requires a local adaptive config."})
		return
	}
	if err := r.ParseForm(); err != nil {
		writeJSON(w, previewResp{Err: "Invalid form."})
		return
	}
	writeJSON(w, s.previewInternal(r, kind))
}

func (s *Server) previewInternal(r *http.Request, kind internalKind) previewResp {
	v, err := s.internalEditPage(kind, r.PathValue("id"))
	switch {
	case err != nil:
		return previewResp{Err: "The protocol no longer exists."}
	case v.Err != "":
		return previewResp{Err: v.Err}
	case !v.Edit.CanWrite && v.Why != "":
		return previewResp{Err: v.Why}
	case !v.Edit.CanWrite:
		return previewResp{Err: "This protocol is read-only."}
	}
	shown, valid := adaptiveShownView(r)
	if !valid || shown != v.DraftView {
		return previewResp{Err: staleDraftViewRefusal}
	}
	change, err := v.Edit.change(r, true)
	if err != nil {
		return previewResp{Err: err.Error()}
	}
	_, outcome, err := s.stageInternal(r, change, shown)
	if err != nil {
		s.log.Error("build internal protocol preview", "error", err)
		return previewResp{Err: "Could not build the preview."}
	}
	result := previewResp{Preview: v.Edit.Code, File: v.Edit.File}
	if note := v.Edit.restartNote(v.source.parsed, change.Body); note != "" {
		result.Warnings = []birdconf.Warning{{Severity: "warning", Message: note}}
	}
	if stagedConfigRefused(outcome) {
		result.Err = adaptiveOutcomeText(outcome)
	}
	if v.Edit.partial {
		result.Note = "Preview omits unfinished rules. Finish them before staging."
	}
	return result
}
