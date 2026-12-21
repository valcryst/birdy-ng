package web

import (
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
	File, URL      string
	Options        []pipeOptionView
	Other          []string
	Import, Export pipeDirectionView
	families       map[string]string
	inherited      configmap.PipeFields
	reader         peerChainReader
}

type pipeDirectionView struct {
	pipeFilterView
	Prefix, Expression string
	Kept               string
	Rules              chainRulesView
	spec               chainSpec
	originalRules      []string
}

type pipeOptionView struct {
	configmap.PipeOption
	Label, Hint, Input string
	Choices            []builderChoiceView
	Limit              bool
}

func (s *Server) preparePipeEditor(v *pipePage) {
	v.Block = strings.ReplaceAll(v.Config.BlockText(), "\r\n", "\n")
	v.RawBlock = v.Block
	v.Form = pipeFormFromBody(strings.ReplaceAll(v.Config.Body, "\r\n", "\n"))
	if !v.New {
		if v.Form.Problem == "" {
			v.loadPipeEdit(s.effectivePipeConfig(v))
		} else {
			v.Edit = &pipeEditBuilder{File: v.pipeFileLabel(), URL: pipesPath + "/config/" + v.Config.ID}
		}
	}
}

func (s *Server) handlePipeEditPreview(w http.ResponseWriter, r *http.Request) {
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
	writeJSON(w, s.previewPipeEdit(r))
}

func (s *Server) previewPipeEdit(r *http.Request) previewResp {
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
	i := slices.IndexFunc(v.Configured, func(row pipeConfigRow) bool { return row.ID == r.PathValue("id") })
	if i < 0 {
		return previewResp{Err: "The pipe no longer exists."}
	}
	v.Config = &v.Configured[i]
	if v.Config.Pending == "pending removal" {
		return previewResp{Err: "The pending draft already removes this pipe."}
	}
	s.preparePipeEditor(&v)
	change := configmap.PipeDraft{Kind: configmap.ChangeUpdate, File: v.Config.File, FileHash: v.Config.FileHash, Offset: v.Config.Offset}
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
	return previewResp{Preview: v.Block, File: v.Edit.File, Err: s.checkPipeCandidate(r, staged)}
}

func (s *Server) effectivePipeConfig(v *pipePage) (*birdcfg.ParsedConfig, int) {
	saved := v.pipeSource.parsed
	row := v.Config
	if draftStagesNothing(v.pipePending) {
		return saved, row.Offset
	}
	candidate, blockers, err := s.adaptiveEdits(saved, v.pipePending)
	if err != nil || len(blockers) != 0 {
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
	effective := &birdcfg.ParsedConfig{Files: candidate.parsed.Files, Root: candidate.parsed.Files[0]}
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

func (v pipePage) pipeFileLabel() string {
	files, _ := adaptivePolicyFiles(v.pipeSource)
	for _, f := range files {
		if f.Path == v.Config.File {
			return f.Label
		}
	}
	return ""
}

func (v *pipePage) loadPipeEdit(parsed *birdcfg.ParsedConfig, offset int) {
	row := v.Config
	pos := birdcfg.Span{File: row.File, Start: birdcfg.Position{Offset: offset}}
	catalog, order := newBGPTemplateCatalog(parsed.Files), newReadOrder(parsed.Files)
	v.Filters = pipeFilterChoices(configmap.FilterChannelMarkers(parsed))
	at, ok := order.at(pos)
	if ok {
		projection := configmap.ProjectConfig(parsed)
		names := declaredBeforePosition(projection, order, at)
		catalog.Functions = slices.DeleteFunc(catalog.Functions, func(f bgpTemplateFunction) bool { return !names[f.Name] })
		catalog.Communities = slices.DeleteFunc(catalog.Communities, func(c bgpTemplateCommunity) bool { return !names[c.Name] })
		v.Filters = slices.DeleteFunc(slices.Clone(v.Filters), func(name string) bool { return !names[name] })
	}
	b := &pipeEditBuilder{
		URL:      pipesPath + "/config/" + row.ID,
		File:     v.pipeFileLabel(),
		families: map[string]string{"master4": "ipv4", "master6": "ipv6"},
		reader:   peerChainReader{catalog: catalog, file: row.File},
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
	b.inherited = inheritedPipeTables(order, at, row.Template)
	v.Edit = b
	body := strings.ReplaceAll(row.Body, "\r\n", "\n")
	options, other, err := configmap.ParsePipeOptions(body)
	if err != nil {
		return
	}
	for _, option := range options {
		b.Options = append(b.Options, pipeOptionField(option))
	}
	b.Other = other
	policies, _ := configmap.ParsePipePolicies(body)
	b.Import = v.pipeDirection("import", policies[0])
	b.Export = v.pipeDirection("export", policies[1])
}

func inheritedPipeTables(order *readOrder, target int, parent string) configmap.PipeFields {
	var inherited configmap.PipeFields
	for parent != "" && target > 0 {
		var found *birdcfg.Node
		for _, file := range order.effective {
			for _, node := range file.Nodes {
				if (node.Kind == birdcfg.NodeTemplate || node.Kind == birdcfg.NodeProtocol) && node.Braced &&
					len(node.Head) >= 3 && node.Head[1].Text == "pipe" && node.Head[2].Text == parent && order.before(node.Span, target) {
					found = node
				}
			}
		}
		if found == nil {
			break
		}
		for _, child := range found.Body {
			if len(child.Values) == 1 && child.Values[0].Kind == birdcfg.TokenIdentifier {
				switch {
				case inherited.Table == "" && len(child.Head) == 1 && child.Head[0].Text == "table":
					inherited.Table = child.Values[0].Text
				case inherited.PeerTable == "" && len(child.Head) == 2 && child.Head[0].Text == "peer" && child.Head[1].Text == "table":
					inherited.PeerTable = child.Values[0].Text
				}
			}
		}
		parent = ""
		if len(found.Head) == 5 && found.Head[3].Text == "from" {
			parent = found.Head[4].Text
		}
		target, _ = order.at(found.Span)
	}
	return inherited
}

func (b pipeEditBuilder) effectiveTables(fields configmap.PipeFields) (primary, peer string) {
	primary, peer = fields.Table, fields.PeerTable
	if primary == "" {
		primary = b.inherited.Table
	}
	if peer == "" {
		peer = b.inherited.PeerTable
	}
	return primary, peer
}

func (b pipeEditBuilder) family(fields configmap.PipeFields) string {
	primary, peer := b.effectiveTables(fields)
	if family := b.families[primary]; family != "" {
		return family
	}
	return b.families[peer]
}

func (v pipePage) PipeTableLabel(primary bool) string {
	name := v.Edit.inherited.PeerTable
	if primary {
		name = v.Edit.inherited.Table
	}
	if name != "" {
		return "Inherited: " + name
	}
	return "Not set locally"
}

func (v pipePage) pipeDirection(direction string, policy configmap.PipePolicy) pipeDirectionView {
	d := pipeDirectionView{pipeFilterView: v.FilterView(direction), Prefix: policy.Prefix, Expression: policy.Expression}
	d.Filter = policy.Filter
	d.spec.Default.Decision = chainReject
	reader := v.Edit.reader
	family := v.Edit.family(v.Form.Fields)
	if d.Filter.Kind == configmap.PipeFilterInline {
		codec := pipeCodec(reader, family, direction)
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
	if name := d.Filter.Name; name != "" && !slices.Contains(d.Names, name) {
		d.Names = append(slices.Clone(d.Names), name)
	}
	d.rules(reader, family)
	return d
}

func pipeCodec(reader peerChainReader, family, direction string) chainRulesCodec {
	codec := reader.codec(family, direction)
	codec.pipe, codec.field = true, "pipe_"+direction+"_chain_box"
	return codec
}

func (d *pipeDirectionView) rules(reader peerChainReader, family string) {
	d.Rules = reader.chainRules(chainRulesRequest{
		Prefix: "pipe_" + d.Direction, Direction: d.Direction, Family: family, ActionContext: "pipe", Spec: d.spec, Locked: d.Disabled,
		Kinds: append(chainConditionKindChoicesView(), builderChoiceView{Value: string(chainConditionPrefix), Label: chainConditionKindLabel(chainConditionPrefix)}),
	})
}

func (v pipePage) EditTableNames(current string) []builderChoiceView {
	names := v.TableNames(current)
	choices := make([]builderChoiceView, 0, len(names))
	for _, name := range names {
		label := name
		if family := v.Edit.families[name]; family != "" {
			label += " (" + family + ")"
		}
		choices = append(choices, builderChoiceView{Value: name, Label: label})
	}
	return choices
}

func pipeOptionField(option configmap.PipeOption) pipeOptionView {
	v := pipeOptionView{PipeOption: option, Input: "pipe_" + strings.ReplaceAll(option.Key, " ", "_")}
	switch option.Key {
	case "import limit", "export limit":
		v.Limit, v.Hint = true, "Route count, BIRD expression or off."
		v.Label = "Import limit"
		if option.Key == "export limit" {
			v.Label = "Export limit"
		}
	case "max generation":
		v.Label, v.Hint = "Max generation", "Maximum pipe hops: 1 to 254 (BIRD default: 16). Accepts a BIRD integer expression."
	case "rpki reload", "disabled":
		v.Label = "RPKI reload"
		if option.Key == "disabled" {
			v.Label = "Disabled"
		}
		switch option.Value {
		case "yes", "true":
			v.Value = "on"
		case "no", "false":
			v.Value = "off"
		}
		v.Choices = []builderChoiceView{{Value: "", Label: "Not set"}, {Value: "on", Label: "On"}, {Value: "off", Label: "Off"}}
		if !slices.ContainsFunc(v.Choices, func(c builderChoiceView) bool { return c.Value == v.Value }) {
			v.Choices = append(v.Choices, builderChoiceView{Value: v.Value, Label: v.Value})
		}
	case "description":
		v.Label, v.Hint = "Description", `BIRD text, for example "Regional routes".`
	case "debug":
		v.Label, v.Hint = "Debug", "all, off, or a flag list in braces."
	case "mrtdump":
		v.Label, v.Hint = "MRT dump", "all, off, or a flag list in braces."
	case "restart time":
		v.Label, v.Hint = "Restart time", "BIRD time expression, for example 5 s."
	case "router id":
		v.Label = "Router ID"
	case "hostname":
		v.Label = "Hostname"
	case "vrf":
		v.Label = "VRF"
	case "thread group":
		v.Label = "Thread group"
	}
	return v
}

func (v *pipePage) postPipeEdit(r *http.Request) (string, error) {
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
		if text, change, err := v.postPipeDirection(r, target, family); err != nil {
			if problem == nil {
				problem = err
			}
		} else if change {
			replacements[target.Direction] = text
		}
	}
	for i := range base.Options {
		option := &base.Options[i]
		if option.Written != "" || !r.PostForm.Has(option.Input) {
			continue
		}
		value := strings.TrimSpace(r.PostForm.Get(option.Input))
		action := strings.TrimSpace(r.PostForm.Get(option.Input + "_action"))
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
	if err := v.checkPipeFormFields(v.Form, stored); err != nil {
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
	row := v.Config
	body, err := configmap.ApplyPipeBuilder(strings.ReplaceAll(row.Body, "\r\n", "\n"), fields, replacements)
	if err != nil {
		return "", err
	}
	return configmap.Pipe{Name: row.Name, Template: row.Template, Body: body}.BlockText(), nil
}

func (v *pipePage) postPipeDirection(r *http.Request, d *pipeDirectionView, family string) (string, bool, error) {
	old := *d
	if !r.PostForm.Has(d.Direction + "Mode") {
		return "", false, nil
	}
	d.Filter = pipeFilterPosted(r, d.Direction, old.Filter)
	d.Prefix = strings.TrimSpace(r.PostForm.Get(d.Direction + "Prefix"))
	d.Expression = strings.TrimSpace(r.PostForm.Get(d.Direction + "Expression"))
	codec := pipeCodec(v.Edit.reader, family, d.Direction)
	if d.Filter.Kind == configmap.PipeFilterInline {
		d.spec = parseChainFields(r.PostForm, "pipe_"+d.Direction)
	}
	d.rules(v.Edit.reader, family)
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
	if d.Prefix != "" && d.Prefix != old.Prefix {
		if err := pipePrefixProblem(d.Prefix, family); err != nil {
			return fail(err.Error())
		}
	}
	head := d.Direction + " "
	if d.Prefix != "" {
		head += "in " + d.Prefix + " "
	}
	same := d.Filter.Kind == old.Filter.Kind && d.Prefix == old.Prefix
	switch d.Filter.Kind {
	case configmap.PipeFilterAll, configmap.PipeFilterNone:
		return head + string(d.Filter.Kind) + ";", !same, nil
	case configmap.PipeFilterNamed:
		if d.Filter.Name == "" || d.Filter.Name != old.Filter.Name && !slices.Contains(d.Names, d.Filter.Name) {
			return fail("choose a filter declared before this pipe.")
		}
		return head + "filter " + d.Filter.Name + ";", !same || d.Filter.Name != old.Filter.Name, nil
	case configmap.PipeFilterWhere:
		if same && d.Expression == old.Expression {
			return "", false, nil
		}
		if err := builderExpressionProblem(d.Expression); err != "" {
			return fail(err)
		}
		return head + "where " + d.Expression + ";", true, nil
	case configmap.PipeFilterInline:
		lines, ok := codec.render(d.spec)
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

func pipePrefixProblem(value, family string) error {
	if prefix, err := netip.ParsePrefix(value); err == nil {
		if family == "ipv4" && !prefix.Addr().Is4() || family == "ipv6" && !prefix.Addr().Is6() {
			return errors.New("the prefilter prefix must match the table network type.")
		}
		return nil
	}
	tokens, diagnostics := birdcfg.LexConfigText("pipe prefilter", value)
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
	text := o.Key + " " + o.Value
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
			if parsed.Value != o.Value || parsed.Action != o.Action || parsed.Written != "" {
				return bad()
			}
		} else if parsed.Value != "" || parsed.Written != "" {
			return bad()
		}
	}
	return text, nil
}
