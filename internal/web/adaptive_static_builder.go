package web

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

// staticRouteSource marks a route the form cannot represent. Its clause comes from
// the block and never from the browser.
const staticRouteSource = "source"

// staticRouteROA is the word a ROA clause starts with, so kind and value join to
// the clause like those of any other route.
const staticRouteROA = "max"

type staticRouteFields struct {
	Prefix, Kind, Value string
	MaxLength, OriginAS string
	Hops                []staticHopFields
	Actions             []chainAction
	// Source is the position of the route in the block being edited, empty for a new one.
	Source string
}

type staticHopFields struct{ Target string }

func staticRouteFieldsFor(route configmap.StaticBlockRoute) staticRouteFields {
	if clause, ok := readStaticRouteClause(route.Clause); ok {
		if fields, ok := staticTargetFields(clause.head()); ok {
			fields.Prefix, fields.Actions = route.Prefix, clause.actions
			return fields
		}
	}
	return staticRouteFields{Prefix: route.Prefix, Kind: staticRouteSource, Value: route.Clause}
}

func staticTargetFields(head string) (staticRouteFields, bool) {
	kind, value := head, ""
	if at := strings.IndexFunc(kind, unicode.IsSpace); at >= 0 {
		kind, value = kind[:at], strings.TrimSpace(kind[at:])
	}
	if value == "" {
		switch kind {
		case "drop":
			kind = "blackhole"
		case "reject":
			kind = "unreachable"
		}
	}
	fields := staticRouteFields{Kind: kind, Value: value}
	switch kind {
	case "via":
		fields.Hops = staticHopFieldsFor(head)
		return fields, len(fields.Hops) != 0
	case "recursive":
		return fields, fitsStaticTargetInput(value)
	case "blackhole", "unreachable", "prohibit":
		return fields, value == ""
	case staticRouteROA:
		var ok bool
		if fields.MaxLength, fields.OriginAS, ok = staticROAOperands(value); ok {
			fields.Value = fields.MaxLength + " as " + fields.OriginAS
		}
		return fields, ok
	}
	return fields, false
}

func staticROAOperands(value string) (maxLength, originAS string, ok bool) {
	if !fitsStaticTargetInput(value) {
		return "", "", false
	}
	tokens, _ := birdcfg.LexConfigText("static roa", value)
	at := slices.IndexFunc(tokens, func(token birdcfg.Token) bool { return token.Text == "as" })
	if at < 0 {
		return "", "", false
	}
	maxLength = strings.TrimSpace(value[:tokens[at].Span.Start.Offset])
	originAS = strings.TrimSpace(value[tokens[at].Span.End.Offset:])
	return maxLength, originAS, maxLength != "" && originAS != ""
}

// A text input drops line breaks on submit, and an attribute block or comment
// flattened that way no longer means the same.
func fitsStaticTargetInput(value string) bool {
	if strings.ContainsAny(value, "\r\n") {
		return false
	}
	tokens, diagnostics := birdcfg.LexConfigText("static route target", value)
	return len(diagnostics) == 0 && !slices.ContainsFunc(tokens, func(token birdcfg.Token) bool {
		return token.HasComment() || token.Kind == birdcfg.TokenPunctuation && token.Text == "{"
	})
}

func staticHopFieldsFor(clause string) []staticHopFields {
	tokens, diagnostics := birdcfg.LexConfigText("static route", clause)
	if len(diagnostics) != 0 {
		return nil
	}
	var hops []staticHopFields
	start, depth := 0, 0
	for _, token := range tokens {
		if token.HasComment() {
			return nil
		}
		if token.Kind == birdcfg.TokenPunctuation && token.Text == "{" {
			return nil
		}
		if token.Kind == birdcfg.TokenPunctuation {
			switch token.Text {
			case "(", "[":
				depth++
			case ")", "]":
				depth--
			}
		}
		if token.Kind != birdcfg.TokenEOF && (depth != 0 || token.Text != "via" || token.Kind != birdcfg.TokenIdentifier) {
			continue
		}
		if start != 0 {
			target := strings.TrimSpace(clause[start:token.Span.Start.Offset])
			if !fitsStaticTargetInput(target) {
				return nil
			}
			hops = append(hops, staticHopFields{Target: target})
		}
		if token.Kind == birdcfg.TokenEOF {
			break
		}
		start = token.Span.End.Offset
	}
	return hops
}

func (r staticRouteFields) signature() string {
	if r.Kind != "via" {
		return r.Kind + "\x00" + strings.TrimSpace(r.Value)
	}
	var parts []string
	for _, hop := range r.Hops {
		parts = append(parts, hop.Target)
	}
	return "via\x00" + strings.Join(parts, "\x00")
}

// clause keeps the spelling of the original route wherever the form changed nothing.
func (r staticRouteFields) clause(original *configmap.StaticBlockRoute, lines []string) (string, error) {
	if r.Kind == staticRouteSource {
		if original == nil {
			return "", errStaticRouteList
		}
		return original.Clause, nil
	}
	head := strings.TrimSpace(r.Kind + " " + r.Value)
	target, ok := staticTargetFields(head)
	switch {
	case !slices.Contains([]string{"via", "recursive", "blackhole", "unreachable", "prohibit", staticRouteROA}, r.Kind):
		return "", errors.New("Choose a route type.")
	case !ok && r.Kind == staticRouteROA:
		return "", errors.New("Enter a max length and an origin AS, without comments or { }.")
	case !ok && strings.TrimSpace(r.Value) != "":
		return "", errors.New("The target takes no comments or { }. Use actions or the BIRD block.")
	}
	if original == nil {
		return staticRouteClause{}.with(head, lines)
	}
	clause, ok := readStaticRouteClause(original.Clause)
	if !ok {
		return "", errStaticRouteList
	}
	if before, _ := staticTargetFields(clause.head()); before.signature() == target.signature() {
		head = ""
	}
	return clause.with(head, lines)
}

var errStaticRouteList = errors.New("The submitted route list is incomplete. Reload the builder and try again.")

type staticBlockBuilder struct {
	staticBlocksPage
	Block                    staticBlockRow
	Routes                   []staticRouteFields
	Files                    []adaptivePolicyFile
	Tables                   []configmap.TableDeclaration
	IsNew, Raw, CanSave      bool
	Name, Family, Table      string
	IGPTable, CheckLink      string
	File, URL, Code, Preview string
	CloneFrom                string
	actionErrors             map[string]string
	operands                 chainRulesView
}

func (s *Server) staticBlockBuilder(r *http.Request) (staticBlockBuilder, bool) {
	page, source := s.staticBlocksPage()
	v := staticBlockBuilder{staticBlocksPage: page, Family: "ipv4", CanSave: page.CanEdit, URL: adaptiveStaticRoutesPath + "/new"}
	v.IsNew = r.PathValue("id") == ""
	if page.Err != "" {
		return v, true
	}
	v.Files, _ = adaptivePolicyFiles(source)
	v.Tables = configmap.TableDeclarations(source.parsed)
	if v.IsNew {
		v.operands = staticOperandLists(source.parsed, v.Files, birdcfg.Span{})
		return staticBlockNewBuilder(v, r, source)
	}
	id := r.PathValue("id")
	i := slices.IndexFunc(page.Rows, func(row staticBlockRow) bool { return row.ID == id })
	if i < 0 {
		return v, false
	}
	v.Block = page.Rows[i]
	v.URL = adaptiveStaticRoutesPath + "/" + id + "/edit"
	v.File = v.Block.File
	v.operands = staticOperandLists(source.parsed, nil, birdcfg.Span{File: v.File, Start: birdcfg.Position{Offset: v.Block.Offset}})
	v.Preview = v.Block.Code
	v.setFields(v.Block.StaticBlock)
	v.Raw = v.Block.FormProblem != ""
	if v.Block.ReadOnly {
		v.CanSave = false
		v.Why = v.Block.FormProblem
	}
	if v.Block.Pending == "Pending removal" {
		v.Why = "The pending draft removes this protocol. Apply or discard it under Changes before editing."
		v.CanSave = false
	}
	return v, true
}

func staticBlockNewBuilder(v staticBlockBuilder, r *http.Request, source adaptiveConfig) (staticBlockBuilder, bool) {
	v.File = source.entry
	v.Routes = []staticRouteFields{{Kind: "via", Hops: []staticHopFields{{}}}}
	cloneID := r.PostFormValue("clone")
	if r.Method == http.MethodGet {
		cloneID = r.URL.Query().Get("clone")
	}
	if cloneID == "" {
		return v, true
	}
	i := slices.IndexFunc(v.Rows, func(row staticBlockRow) bool { return row.ID == cloneID })
	if i < 0 {
		return v, false
	}
	row := v.Rows[i]
	v.CloneFrom = row.ID
	v.Block = row
	v.File = row.File
	v.Preview = row.Code
	v.setFields(row.StaticBlock)
	v.Raw = row.FormProblem != ""
	switch {
	case row.ReadOnly:
		v.CanSave = false
		v.Why = row.FormProblem
		if v.Why == "" {
			v.Why = "This static protocol is read-only and cannot be cloned."
		}
	case row.Pending == "Pending removal":
		v.CanSave = false
		v.Why = "The pending draft removes this protocol. Apply or discard it under Changes before cloning."
	}
	return v, true
}

func (v *staticBlockBuilder) setFields(block configmap.StaticBlock) {
	v.Name, v.Family, v.Table = block.Name, block.Family, block.Table
	v.IGPTable, v.CheckLink, v.Code = block.IGPTable, block.CheckLink, block.Code
	v.Routes = nil
	for i, route := range block.Routes {
		fields := staticRouteFieldsFor(route)
		fields.Source = strconv.Itoa(i)
		v.Routes = append(v.Routes, fields)
	}
}

func (v staticBlockBuilder) DefaultTable() string {
	if table := staticBlockEffectiveTable("", v.Family); table != "" {
		return table
	}
	// BIRD takes the first declared table of any type that has no master table.
	for _, table := range v.Tables {
		if table.Family == v.Family {
			return table.Name
		}
	}
	return "no table declared"
}

func (v staticBlockBuilder) FileLabel() string {
	for _, file := range v.Files {
		if file.Path == v.File {
			return file.Label
		}
	}
	return v.File
}

func (s *Server) handleAdaptiveStaticRouteForm(w http.ResponseWriter, r *http.Request) {
	v, found := s.staticBlockBuilder(r)
	if !found {
		http.NotFound(w, r)
		return
	}
	v.Flash = s.flashMsg(w, r)
	render(w, s.log, "adaptive_static_form.html", v)
}

func (v *staticBlockBuilder) change(r *http.Request) (configmap.StaticBlockDraft, error) {
	change := configmap.StaticBlockDraft{Kind: configmap.ChangeUpdate, File: v.Block.File, FileHash: v.Block.FileHash, Offset: v.Block.Offset}
	if v.IsNew {
		change.Kind = configmap.ChangeCreate
		change.File, change.FileHash, change.Offset = r.PostForm.Get("file"), "", 0
		if !slices.ContainsFunc(v.Files, func(f adaptivePolicyFile) bool { return f.Path == change.File }) {
			return change, errors.New("Select a config file.")
		}
		v.File = change.File
	}
	var code string
	v.Raw = r.PostForm.Get("mode") == "source"
	if v.Raw {
		code = strings.TrimSpace(strings.ReplaceAll(r.PostForm.Get("block"), "\r\n", "\n"))
	} else {
		if v.Block.FormProblem != "" {
			v.Raw = true
			return change, errors.New("The fields cannot edit this protocol. Use BIRD block.")
		}
		var err error
		code, err = v.buildFields(r)
		if err != nil {
			return change, err
		}
	}
	if len(code) > maxRawConfig {
		return change, errors.New("The static protocol block is too large.")
	}
	masked, err := birdcfg.MaskConfigSecrets(code)
	if err != nil {
		v.Code = birdcfg.RedactConfigSecrets(code)
		return change, errors.New("The static protocol block contains an invalid token.")
	}
	v.Code = masked
	block, ok := configmap.ParseStaticBlock(code)
	if !ok {
		return change, errors.New("Enter exactly one complete protocol static block without includes.")
	}
	if v.CloneFrom != "" {
		shown, err := v.Block.shownStaticCode()
		if err != nil {
			return change, err
		}
		// A create has no saved block to resolve masks against at apply time.
		code, err = birdcfg.RestoreConfigSecretMasks(shown, code)
		if err != nil {
			return change, err
		}
	} else if v.Block.pendingCode != "" {
		shown, err := v.Block.shownStaticCode()
		if err != nil {
			return change, err
		}
		code, err = birdcfg.RebaseConfigSecretMasks(shown, v.Block.savedCode, code)
		if err != nil {
			return change, err
		}
	}
	change.Name = block.Name
	change.Block = code
	return change, nil
}

func (v *staticBlockBuilder) buildFields(r *http.Request) (string, error) {
	v.Name, v.Family = r.PostForm.Get("name"), r.PostForm.Get("family")
	v.Table, v.IGPTable, v.CheckLink = r.PostForm.Get("table"), r.PostForm.Get("igpTable"), r.PostForm.Get("checkLink")
	prefixes, kinds, values, sources := r.PostForm["prefix"], r.PostForm["routeKind"], r.PostForm["routeValue"], r.PostForm["routeSource"]
	if len(prefixes) != len(kinds) || len(prefixes) != len(values) || len(prefixes) != len(sources) {
		return "", errStaticRouteList
	}
	actions := postedStaticActions(r.PostForm)
	originals := make([]*configmap.StaticBlockRoute, len(prefixes))
	v.Routes = make([]staticRouteFields, len(prefixes))
	for i, prefix := range prefixes {
		if sources[i] != "" {
			at, ok := chainFieldIndex(sources[i])
			if !ok || at >= len(v.Block.Routes) {
				return "", errStaticRouteList
			}
			originals[i] = &v.Block.Routes[at]
		}
		row := staticRouteFields{Prefix: prefix, Kind: kinds[i], Value: birdcfg.RedactConfigSecrets(values[i]), Actions: actions[i], Source: sources[i]}
		switch {
		case row.Kind == staticRouteSource && originals[i] != nil:
			row.Value = originals[i].Clause
		case row.Kind == "via":
			if row.Hops = staticHopFieldsFor("via " + row.Value); len(row.Hops) == 0 {
				row.Hops = []staticHopFields{{Target: row.Value}}
			}
		}
		v.Routes[i] = row
	}
	v.actionErrors = make(map[string]string)
	routes := make([]configmap.StaticBlockRoute, 0, len(prefixes))
	for i, row := range v.Routes {
		if strings.TrimSpace(row.Prefix) == "" && (row.Kind == "via" || row.Kind == staticRouteROA) && strings.TrimSpace(values[i]) == "" && len(row.Actions) == 0 {
			continue
		}
		lines, err := v.actionLines(i, row.Actions)
		if err != nil {
			return "", err
		}
		row.Value = values[i]
		clause, err := row.clause(originals[i], lines)
		if err != nil {
			return "", fmt.Errorf("Route %d: %w", i+1, err)
		}
		routes = append(routes, configmap.StaticBlockRoute{Prefix: row.Prefix, Clause: clause})
	}
	return v.Block.StaticBlock.Build(v.Name, v.Family, v.Table, v.IGPTable, v.CheckLink, routes)
}

func (v *staticBlockBuilder) actionLines(route int, actions []chainAction) ([]string, error) {
	codec := chainRulesCodec{namedFilter: true}
	at := fmt.Sprintf("Route %d", route+1)
	statements := codec.renderActions(at, chainRulePrefix(staticActionsPrefix, route), actions)
	if len(codec.problems) == 0 {
		codec.withinActionLimit(nil, chainRulePlan{statements: statements})
	}
	if len(codec.problems) != 0 {
		problem := codec.problems[0]
		if problem.Field != "" {
			v.actionErrors[problem.Field] = problem.Message
			return nil, errors.New(at + ": " + problem.Message)
		}
		return nil, errors.New(problem.Message)
	}
	var lines []string
	for _, statement := range statements {
		lines = append(lines, statement.expand()...)
	}
	return lines, nil
}

func (s *Server) handleAdaptiveStaticRouteSave(w http.ResponseWriter, r *http.Request) {
	if !s.writeGuard(w) || s.refuseRemotePinOnLocalSelection(w, r, adaptiveStaticRoutesPath) {
		return
	}
	finish, shown, ok := s.beginAdaptiveObjectWrite(w, r, "Static routes")
	if !ok {
		return
	}
	defer finish()
	v, found := s.staticBlockBuilder(r)
	if !found {
		http.NotFound(w, r)
		return
	}
	if v.CanSave && shown != v.DraftView {
		http.Error(w, staleDraftViewRefusal, http.StatusConflict)
		return
	}
	if v.CanSave {
		change, err := v.change(r)
		switch {
		case err != nil:
			v.Err = err.Error()
		case !v.IsNew && v.unchanged(change.Block):
			s.flashRedirect(w, r, adaptiveStaticRoutesPath, "The static protocol did not change.", false)
			return
		default:
			v.Err, err = s.saveStaticBlock(r, change, shown, change.Name)
			if err != nil {
				s.serverError(w, "stage static protocol", err)
				return
			}
			if v.Err == "" {
				s.flashRedirect(w, r, adaptiveStaticRoutesPath, "Static protocol staged. Review it under Changes.", false)
				return
			}
		}
	}
	render(w, s.log, "adaptive_static_form.html", v)
}

func (s *Server) handleAdaptiveStaticBlockPreview(w http.ResponseWriter, r *http.Request) {
	adaptive, ok := s.localAdaptiveObjectMode(w, r)
	if !ok {
		return
	}
	if !adaptive || selectedInstanceID(r) != 0 {
		writeJSON(w, previewResp{Err: "This preview requires a local adaptive config."})
		return
	}
	if err := r.ParseForm(); err != nil {
		writeJSON(w, previewResp{Err: "Invalid static protocol form."})
		return
	}
	writeJSON(w, s.adaptiveStaticBlockPreview(r))
}

func (s *Server) adaptiveStaticBlockPreview(r *http.Request) previewResp {
	v, found := s.staticBlockBuilder(r)
	switch {
	case v.Err != "":
		return previewResp{Err: v.Err}
	case !found:
		return previewResp{Err: errStaticBlockMissing.Error()}
	case !v.CanSave:
		return previewResp{Err: v.Why}
	}
	shown, valid := adaptiveShownView(r)
	if !valid || shown != v.DraftView {
		return previewResp{Err: staleDraftViewRefusal}
	}
	change, err := v.change(r)
	if err != nil {
		return previewResp{Err: err.Error()}
	}
	staged, outcome, err := s.stageStaticBlock(change, shown)
	if err != nil {
		s.log.Error("build static protocol preview", "error", err)
		return previewResp{Err: "Could not build the static protocol preview."}
	}
	if stagedConfigRefused(outcome) {
		return previewResp{Err: adaptiveOutcomeText(outcome)}
	}
	return previewResp{Preview: v.Code, File: v.FileLabel(), Err: s.checkStaticBlock(r, staged)}
}

func (row staticBlockRow) shownStaticCode() (string, error) {
	if row.pendingCode == "" {
		return row.savedCode, nil
	}
	return birdcfg.RestoreConfigSecretMasks(row.savedCode, row.pendingCode)
}

func (v staticBlockBuilder) unchanged(code string) bool {
	shown, err := v.Block.shownStaticCode()
	if err != nil {
		return false
	}
	current, err := birdcfg.RestoreConfigSecretMasks(v.Block.savedCode, code)
	return err == nil && current == shown
}
