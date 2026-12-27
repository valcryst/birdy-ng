package web

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

type pipeEditBuilder struct {
	File, URL                    string
	Options                      []*pipeOptionView
	Description, Disabled, Debug *pipeOptionView
	Advanced                     []*pipeOptionView
	Other                        []string
	Import, Export               pipeDirectionView
	families                     map[string]string
	tables                       pipeTableResolution
	fixedFamily                  string
	reader                       peerChainReader
}

type pipeDirectionView struct {
	pipeFilterView
	UnsetLabel    string
	Kept          string
	Limit         *pipeOptionView
	Rules         chainRulesView
	spec          chainSpec
	originalRules []string
	actions       string
}

type pipeOptionView struct {
	configmap.PipeOption
	Label, Hint, Help, Input, Width string
	Choices                         []builderChoiceView
	Limit, ReadOnly                 bool
}

func (s *Server) preparePipeEditor(v *pipePage) {
	current := v.Config.Pipe
	current.Name = v.Config.editName()
	v.Block = strings.ReplaceAll(current.BlockText(), "\r\n", "\n")
	v.RawBlock = v.Block
	v.Form = pipeFormFromBody(strings.ReplaceAll(current.Body, "\r\n", "\n"))
	v.Form.Name = current.Name
	if v.New {
		v.Block = ""
		v.loadPipeBuilder(s.pipeConfigWithDraft(v), 0)
	} else if v.Form.Problem == "" {
		v.loadPipeBuilder(s.effectivePipeConfig(v))
	} else {
		v.Edit = &pipeEditBuilder{File: v.pipeFileLabel(v.Config.File), URL: pipesPath + "/config/" + v.Config.ID}
	}
}

func (s *Server) handlePipePreview(w http.ResponseWriter, r *http.Request) {
	adaptive, ok := s.localAdaptiveObjectMode(w, r)
	if !ok {
		return
	}
	if !adaptive {
		writeJSON(w, previewResp{Err: "This preview requires a local adaptive config."})
		return
	}
	if err := r.ParseForm(); err != nil {
		writeJSON(w, previewResp{Err: "Invalid pipe form."})
		return
	}
	writeJSON(w, s.previewPipe(r))
}

func (s *Server) previewPipe(r *http.Request) previewResp {
	v := pipePage{Adaptive: true}
	s.loadPipeConfig(&v)
	if v.Err != "" {
		return previewResp{Err: v.Err}
	}
	if !v.CanWrite {
		if v.Why == "" {
			return previewResp{Err: "This pipe is read-only."}
		}
		return previewResp{Err: v.Why}
	}
	shown, valid := adaptiveShownView(r)
	if !valid || shown != v.DraftView {
		return previewResp{Err: staleDraftViewRefusal}
	}
	var change configmap.PipeDraft
	id := r.PathValue("id")
	v.New = id == ""
	if v.New {
		v.Config = &pipeConfigRow{}
		change.Kind = configmap.ChangeCreate
	} else {
		i := slices.IndexFunc(v.Configured, func(row pipeConfigRow) bool { return row.ID == id })
		if i < 0 {
			return previewResp{Err: "The pipe no longer exists."}
		}
		v.Config = &v.Configured[i]
		if v.Config.Pending == "pending removal" {
			return previewResp{Err: "The pending draft already removes this pipe."}
		}
		change = configmap.PipeDraft{Kind: configmap.ChangeUpdate, File: v.Config.File, FileHash: v.Config.FileHash, Offset: v.Config.Offset}
	}
	s.preparePipeEditor(&v)
	if !fillPipeBlockChange(r, &v, &change, true) {
		return previewResp{Err: v.Err}
	}
	staged, outcome, err := s.stagePipeCandidate(change, shown)
	if err != nil {
		s.log.Error("build pipe preview", "error", err)
		return previewResp{Err: "Could not build the pipe preview."}
	}
	if stagedConfigRefused(outcome) {
		return previewResp{Err: adaptiveOutcomeText(outcome)}
	}
	refusal := s.checkPipeCandidate(r, staged)
	if v.New && refusal != "" {
		return previewResp{Err: refusal}
	}
	result := previewResp{Preview: v.Block, File: v.Edit.File, Err: refusal}
	if v.pipePreviewPartial {
		result.Note = "Preview omits unfinished rules. Finish them before staging."
	}
	return result
}

func (s *Server) pipeConfigWithDraft(v *pipePage) *birdcfg.ParsedConfig {
	saved := v.pipeSource.parsed
	if draftStagesNothing(v.pipePending) {
		return saved
	}
	candidate, blockers, err := s.adaptiveEdits(saved, v.pipePending)
	if err != nil || len(blockers) != 0 {
		return saved
	}
	return &birdcfg.ParsedConfig{Files: candidate.parsed.Files, Root: candidate.parsed.Files[0]}
}

func (s *Server) effectivePipeConfig(v *pipePage) (*birdcfg.ParsedConfig, int) {
	saved, row := v.pipeSource.parsed, v.Config
	effective := s.pipeConfigWithDraft(v)
	if effective == saved {
		return saved, row.Offset
	}
	// Pending edits can shift offsets before the pipe. Match its ordinal among
	// pipe blocks in this file, skipping pending removals and appending creates.
	ordinal := 0
	for _, prior := range v.Configured {
		if prior.File == row.File && prior.Offset < row.Offset && prior.Pending != "pending removal" {
			ordinal++
		}
	}
	for _, pipe := range configmap.Pipes(effective) {
		if pipe.File != row.File {
			continue
		}
		if ordinal == 0 {
			return effective, pipe.Offset
		}
		ordinal--
	}
	return saved, row.Offset
}

func (v pipePage) pipeFileLabel(path string) string {
	for _, f := range adaptiveConfigFiles(v.pipeSource) {
		if f.Path == path {
			return f.Label
		}
	}
	return ""
}

func (v *pipePage) loadPipeBuilder(parsed *birdcfg.ParsedConfig, offset int) {
	row := v.Config
	path, url := row.File, pipesPath+"/config/"+row.ID
	catalog, order := newBGPTemplateCatalog(parsed.Files), newReadOrder(parsed.Files)
	var at int
	var ok bool
	if v.New {
		// A PipeDraft create with no file appends to the entry file after its includes.
		path, url = parsed.Root.Source.Path, pipesPath+"/new"
		at, ok = order.fileEnd[path]
	} else {
		at, ok = order.at(birdcfg.Span{File: path, Start: birdcfg.Position{Offset: offset}})
	}
	v.Filters = pipeFilterChoices(configmap.FilterFamilies(parsed))
	if ok {
		projection := configmap.ProjectConfig(parsed)
		names := declaredBeforePosition(projection, order, at)
		catalog.keepFunctions(names)
		catalog.Communities = slices.DeleteFunc(catalog.Communities, func(c bgpTemplateCommunity) bool { return !names[c.Name] })
		v.Filters = slices.DeleteFunc(slices.Clone(v.Filters), func(name string) bool { return !names[name] })
	}
	b := &pipeEditBuilder{
		URL:      url,
		File:     v.pipeFileLabel(path),
		families: map[string]string{"master4": "ipv4", "master6": "ipv6"},
		reader:   peerChainReader{catalog: catalog, file: path},

		fixedFamily: v.kernelFamily,
	}
	if ok {
		b.reader.symbols = catalog.chainSymbolsBefore(order, at)
	}
	var visible []configmap.TableDeclaration
	for _, table := range configmap.TableDeclarations(parsed) {
		if !ok || order.before(table.Span, at) {
			visible = append(visible, table)
		}
		b.families[table.Name] = table.Family
	}
	v.Tables = pipeTableChoices(visible)
	// A new pipe has no block yet, and offset 0 would match an unrelated one.
	if !v.New {
		b.tables = resolvePipeTables(order, path, offset, row.Template)
	}
	v.Edit = b
	body := strings.ReplaceAll(row.Body, "\r\n", "\n")
	options, other, err := configmap.ParsePipeOptions(body)
	if err != nil {
		return
	}
	b.Other = other
	policies, _ := configmap.ParsePipePolicies(body)
	b.Import = v.pipeDirection("import", policies[0])
	b.Export = v.pipeDirection("export", policies[1])
	for _, option := range options {
		field := pipeOptionField(option)
		if v.kernelFamily != "" {
			field.Help = strings.ReplaceAll(field.Help, "the pipe", "the protocol")
		}
		field.ReadOnly = b.Import.Disabled
		b.Options = append(b.Options, &field)
		switch option.Key {
		case "description":
			b.Description = &field
		case "disabled":
			b.Disabled = &field
		case "debug":
			b.Debug = &field
		case "import limit":
			b.Import.Limit = &field
		case "export limit":
			b.Export.Limit = &field
		default:
			b.Advanced = append(b.Advanced, &field)
		}
	}
}

func (b pipeEditBuilder) family(fields configmap.PipeFields) string {
	if b.fixedFamily != "" {
		return b.fixedFamily
	}
	primary, peer := b.effectiveTables(fields)
	if family := b.families[primary]; family != "" {
		return family
	}
	return b.families[peer]
}

func (v pipePage) pipeDirection(direction string, policy configmap.PipePolicy) pipeDirectionView {
	d := pipeDirectionView{pipeFilterView: v.filterView(direction, policy.Filter)}
	d.UnsetLabel = "Not set (inherit or accept all)"
	if v.New {
		d.UnsetLabel = "Not set (accept all)"
	}
	if v.kernelFamily != "" {
		d.kernelTexts()
	}
	d.spec.Default.Decision = chainReject
	reader := v.Edit.reader
	family := v.Edit.family(v.Form.Fields)
	if d.Filter.Kind == configmap.PipeFilterInline {
		codec := d.codec(reader, family)
		body, _ := configmap.InlineChainBody(policy.Source, policy.Node)
		if spec, ok := codec.read(body); ok {
			d.spec = spec
		} else if projected, ok := codec.templateChain(policy.Source, policy.Node); ok {
			d.spec = projected.Rules
		} else {
			d.Filter.Kind = configmap.PipeFilterKeep
		}
		if d.Filter.Kind == configmap.PipeFilterInline {
			d.originalRules, _ = codec.render(d.spec)
		}
	}
	if d.Filter.Kind == configmap.PipeFilterKeep {
		d.Kept = d.Filter.Written
	}
	d.rules(reader, family, v.New)
	return d
}

func (d *pipeDirectionView) kernelTexts() {
	d.actions, d.UnsetLabel, d.Hint = kernelImportActions, "Not set (accept all)", "Kernel routes that enter the BIRD table. Only used while Learn is on."
	if d.Direction == "export" {
		d.actions, d.UnsetLabel = kernelExportActions, "Not set (no routes)"
		d.Hint = "Routes BIRD writes to the kernel. Set a source address for the router’s own traffic with a numbered chain."
	}
}

func (d *pipeDirectionView) codec(reader peerChainReader, family string) chainRulesCodec {
	codec := reader.codec(family, d.Direction)
	codec.pipe, codec.actions, codec.field = true, d.actions, "pipe_"+d.Direction+"_chain_box"
	return codec
}

func (d *pipeDirectionView) rules(reader peerChainReader, family string, create bool) {
	req := chainRulesRequest{
		Prefix: "pipe_" + d.Direction, Direction: d.Direction, Family: family, ActionContext: cmp.Or(d.actions, "pipe"), Spec: d.spec, Locked: d.Disabled,
		Kinds: append(chainConditionKindChoicesView(), builderChoiceView{Value: string(chainConditionPrefix), Label: chainConditionKindLabel(chainConditionPrefix)}),
	}
	if create {
		// Both families must be available to the browser before a table is picked.
		req.PrefixSets = []builderChoiceView{}
		for _, set := range reader.catalog.PrefixSets {
			if reader.symbols[set.Name] {
				req.PrefixSets = append(req.PrefixSets, builderChoiceView{Value: set.Name, Label: set.Name, Family: set.Family, Hidden: set.Family != family})
			}
		}
		req.Functions = []builderChoiceView{}
		for _, function := range reader.catalog.Functions {
			req.Functions = append(req.Functions, builderChoiceView{
				Value: function.Name, Label: function.Name + "()",
				Family: function.Family, Hidden: !configmap.PolicyFamilyFits(function.Family, family),
			})
		}
		req.Calls = []builderChoiceView{}
		for _, function := range reader.catalog.Calls {
			choice := function.choice()
			choice.Hidden = !configmap.PolicyFamilyFits(function.Family, family)
			req.Calls = append(req.Calls, choice)
		}
		req.Operands = reader.visible(reader.operandChoices(""))
		for i := range req.Operands {
			req.Operands[i].Hidden = !configmap.PolicyFamilyFits(req.Operands[i].Family, family)
		}
	}
	d.Rules = reader.chainRules(req)
}

func (v pipePage) EditTableNames(current string) []builderChoiceView {
	names := v.TableNames(current)
	choices := make([]builderChoiceView, 0, len(names))
	for _, name := range names {
		label, family := name, v.Edit.families[name]
		if family != "" {
			label += " (" + family + ")"
		}
		choices = append(choices, builderChoiceView{Value: name, Label: label, Family: family})
	}
	return choices
}

func pipeOptionField(option configmap.PipeOption) pipeOptionView {
	v := pipeOptionView{PipeOption: option, Input: "pipe_" + strings.ReplaceAll(option.Key, " ", "_")}
	switch option.Key {
	case "import limit":
		v.Limit, v.Label = true, "Import limit"
		v.Hint, v.Help = "Routes the import filter accepts.", "Maximum number of routes accepted by the import filter: a route count, a BIRD expression or off. Without an action BIRD disables the pipe when the limit is hit. Default: off."
	case "export limit":
		v.Limit, v.Label = true, "Export limit"
		v.Hint, v.Help = "Routes the export filter accepts.", "Maximum number of routes exported by the pipe: a route count, a BIRD expression or off. Without an action BIRD disables the pipe when the limit is hit. Experimental in BIRD: a reload can exceed the limit for a moment without triggering it. Default: off."
	case "max generation":
		v.Label, v.Hint, v.Width = "Max generation", "BIRD default: 16.", "control-number"
		v.Help = "Maximum route generation that may pass through this pipe; each pipe on the path increases it by one. Accepts a BIRD integer expression from 1 to 254."
	case "rpki reload", "disabled":
		v.Label, v.Hint = "RPKI reload", "BIRD default: on."
		v.Help = "Automatically reloads the affected routes after a ROA or ASPA table update. BIRD ignores it unless a filter uses roa_check() or aspa_check()."
		if option.Key == "disabled" {
			v.Label, v.Hint, v.Help = "Disabled", "BIRD default: off.", "On keeps the pipe in the config, but BIRD does not start it."
		}
		switch option.Value {
		case "yes", "true":
			v.Value = "on"
		case "no", "false":
			v.Value = "off"
		}
		v.Choices = peerOptionChoices(builderSwitchChoices)
		if v.Value != "" && !slices.Contains(builderSwitchChoices, v.Value) {
			v.Choices = append(v.Choices, builderChoiceView{Value: v.Value, Label: v.Value})
		}
	case "description":
		v.Label = "Description"
		if v.Value != "" {
			if len(v.Value) >= 2 && v.Value[0] == '"' && v.Value[len(v.Value)-1] == '"' && !strings.Contains(v.Value[1:len(v.Value)-1], `"`) {
				v.Value = v.Value[1 : len(v.Value)-1]
			} else {
				v.Written = "description " + v.Value
			}
		}
	case "debug":
		v.Label, v.Hint, v.Width = "Debug", "all, off or a set such as { states, routes }.", "control-choice"
	case "restart time":
		v.Label, v.Hint, v.Width = "Restart time", "BIRD default: 5 s.", "control-choice"
		v.Help = "Guards against too frequent restarts: if a limit with the restart action is hit within this time after the protocol started or last restarted, BIRD disables the pipe. Manual restarts and reconfiguration do not count."
	}
	return v
}

func (o pipeOptionView) Row() peerOptionRow {
	return peerOptionRow{
		Input: o.Input, Label: o.Label, Hint: o.Hint, Help: o.Help, Value: o.Value, Width: o.Width, Disabled: o.ReadOnly,
		Choices: o.Choices, Segmented: len(o.Choices) == len(builderSwitchChoices),
	}
}

func (o pipeOptionView) LimitRow() peerLimitRow {
	row := o.Row()
	row.Empty = "No limit"
	return peerLimitRow{
		peerOptionRow: row, ActionInput: o.Input + "_action", Action: o.Action,
		Actions: peerOptionChoices(configmap.LimitActions()), ActionEmpty: "Default action", ActionOptional: true,
	}
}

func (v *pipePage) postPipeBuilder(r *http.Request, partialPreview bool) (string, error) {
	fields := v.Form.Fields
	fields.Table = strings.TrimSpace(r.PostForm.Get("table"))
	fields.PeerTable = strings.TrimSpace(r.PostForm.Get("peerTable"))
	stored := v.Form.Fields
	v.Form.Fields, v.Form.Raw = fields, false
	base := v.Edit
	family := base.family(fields)
	replacements := make(map[string]string)
	var problem error
	for _, target := range []*pipeDirectionView{&base.Import, &base.Export} {
		if text, change, err := v.postPipeDirection(r, target, family, partialPreview); err != nil {
			if problem == nil {
				problem = err
			}
		} else if change {
			replacements[target.Direction] = text
		}
	}
	if err := base.postOptions(r, replacements); err != nil && problem == nil {
		problem = err
	}
	row := v.Config
	name := row.editName()
	if v.New || r.PostForm.Has("name") {
		name = strings.TrimSpace(r.PostForm.Get("name"))
	}
	v.Form.Name = name
	switch {
	case v.New && !birdc.SymbolName(name):
		return "", errors.New("Give the new pipe a name made of letters, digits and underscores.")
	case !v.New && name != "" && name != row.editName() && !birdc.SymbolName(name):
		return "", errors.New("Use letters, digits and underscores for the pipe name, or leave it blank.")
	case v.New && (fields.Table == "" || fields.PeerTable == ""):
		return "", errors.New("Choose the table and the peer table the new pipe connects.")
	}
	if err := v.checkPipeTables(fields, stored); err != nil {
		return "", err
	}
	if err := base.checkShadowedTables(fields, stored); err != nil {
		return "", err
	}
	primary, peer := base.effectiveTables(fields)
	if primary != "" && primary == peer {
		return "", errors.New("A pipe connects two different tables.")
	}
	if p, q := base.families[primary], base.families[peer]; p != "" && q != "" && p != q {
		return "", errors.New("The table and peer table must have the same network type.")
	}
	if problem != nil {
		return "", problem
	}
	body, err := configmap.ApplyPipeBuilder(strings.ReplaceAll(row.Body, "\r\n", "\n"), fields, replacements)
	if err != nil {
		return "", err
	}
	return configmap.Pipe{Name: name, Template: row.Template, Head: normalizePolicyEditorText(row.Head), Body: body}.BlockText(), nil
}

func (b *pipeEditBuilder) postOptions(r *http.Request, replacements map[string]string) error {
	var problem error
	for _, option := range b.Options {
		if option.Written != "" || !r.PostForm.Has(option.Input) {
			continue
		}
		value := r.PostForm.Get(option.Input)
		if option.Key != "description" {
			value = strings.TrimSpace(value)
		}
		action := strings.TrimSpace(r.PostForm.Get(option.Input + "_action"))
		// The form hides the action of an empty limit but still posts it.
		if option.Limit && value == "" {
			action = ""
		}
		if value == option.Value && action == option.Action {
			continue
		}
		option.Value, option.Action = value, action
		text, err := option.statement()
		if err != nil {
			if problem == nil {
				problem = err
			}
		} else {
			replacements[option.Key] = text
		}
	}
	return problem
}

func (v *pipePage) postPipeDirection(r *http.Request, d *pipeDirectionView, family string, partialPreview bool) (string, bool, error) {
	old := *d
	if !r.PostForm.Has(d.Direction + "Mode") {
		return "", false, nil
	}
	d.Filter = pipeFilterPosted(r, d.Direction, old.Filter)
	codec := d.codec(v.Edit.reader, family)
	if d.Filter.Kind == configmap.PipeFilterInline {
		d.spec = parseChainFields(r.PostForm, "pipe_"+d.Direction)
	}
	d.rules(v.Edit.reader, family, v.New)
	fail := func(message string) (string, bool, error) { return "", false, errors.New(d.Label + ": " + message) }
	if d.Filter.Kind == configmap.PipeFilterKeep {
		if old.Filter.Kind == configmap.PipeFilterKeep {
			return "", false, nil
		}
		return fail("there is no unstructured policy to keep.")
	}
	if d.Filter.Kind == configmap.PipeFilterUnset {
		return "", old.Filter.Kind != configmap.PipeFilterUnset, nil
	}
	head := d.Direction + " "
	same := d.Filter.Kind == old.Filter.Kind
	switch d.Filter.Kind {
	case configmap.PipeFilterAll, configmap.PipeFilterNone:
		return head + string(d.Filter.Kind) + ";", !same, nil
	case configmap.PipeFilterNamed:
		if d.Filter.Name == "" || d.Filter.Name != old.Filter.Name && !slices.Contains(d.Names, d.Filter.Name) {
			if v.kernelFamily != "" {
				return fail("choose a filter declared before this protocol.")
			}
			return fail("choose a filter declared before this pipe.")
		}
		return head + "filter " + d.Filter.Name + ";", !same || d.Filter.Name != old.Filter.Name, nil
	case configmap.PipeFilterInline:
		spec := d.spec
		if partialPreview {
			spec.Rules = slices.DeleteFunc(slices.Clone(spec.Rules), unfinishedPipeRule)
			v.pipePreviewPartial = v.pipePreviewPartial || len(spec.Rules) != len(d.spec.Rules)
		}
		lines, ok := codec.render(spec)
		if !ok {
			return fail(codec.problems[0].Message)
		}
		if same && slices.Equal(lines, old.originalRules) {
			return "", false, nil
		}
		return head + "filter {\n    " + strings.Join(lines, "\n    ") + "\n  };", true, nil
	}
	return fail("choose a policy mode.")
}

// Dropping only a condition or action could change what an unfinished rule does.
func unfinishedPipeRule(rule chainRule) bool {
	return slices.ContainsFunc(rule.Conditions, func(c chainCondition) bool {
		if c.Kind == chainConditionSource {
			return len(c.Sources) == 0
		}
		return c.Text == ""
	}) || slices.ContainsFunc(rule.Actions, func(a chainAction) bool {
		return (a.Kind == chainActionPrepend || a.Kind.scalarAttribute() != "") && a.Number == chainMissingNumber ||
			a.Kind.needsText() && a.Text == ""
	})
}

func pipePrefixProblem(value, family string) error {
	if prefix, err := netip.ParsePrefix(value); err == nil {
		if family == "ipv4" && !prefix.Addr().Is4() || family == "ipv6" && !prefix.Addr().Is6() {
			return errors.New("the prefix must match the table network type.")
		}
		return nil
	}
	tokens, diagnostics := birdcfg.LexConfigText("prefix comparison", value)
	if len(diagnostics) != 0 || len(tokens) != 2 || tokens[0].Text != value || !birdc.SymbolName(value) {
		return errors.New("enter one BIRD network prefix or symbol.")
	}
	return nil
}

func (o pipeOptionView) statement() (string, error) {
	if o.Value == "" && o.Action == "" {
		return "", nil
	}
	bad := func() (string, error) {
		return "", fmt.Errorf("%s: enter one BIRD value with a valid option or limit action.", o.Label)
	}
	if o.Value == "" || o.Action != "" && (!o.Limit || o.Value == "off" || !slices.Contains([]string{"warn", "block", "restart", "disable"}, o.Action)) {
		return bad()
	}
	value := o.Value
	if o.Key == "description" {
		if strings.ContainsAny(value, "\"\r\n\x00") {
			return "", errors.New("Description: enter text without double quotes or line breaks.")
		}
		value = `"` + value + `"`
	}
	text := o.Key + " " + value
	if o.Action != "" {
		text += " action " + o.Action
	}
	text += ";"
	options, other, err := configmap.ParsePipeOptions(text)
	if err != nil || len(other) != 0 {
		return bad()
	}
	for _, parsed := range options {
		if parsed.Key == o.Key {
			if parsed.Value != value || parsed.Action != o.Action || parsed.Written != "" {
				return bad()
			}
		} else if parsed.Value != "" || parsed.Written != "" {
			return bad()
		}
	}
	return text, nil
}
