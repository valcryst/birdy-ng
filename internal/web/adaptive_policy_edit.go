package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
	birdconf "github.com/valcryst/birdy-ng/internal/render"
)

type adaptivePolicyEditSource struct {
	config  adaptiveConfig
	pending configmap.Draft
}

type adaptivePolicyEditView struct {
	adaptivePolicyBuilderView
	BlockName      string
	ExistingCode   string
	PreviewFile    string
	FamilyLabel    string
	Structured     bool
	PendingCreate  bool
	Rule           *functionRules
	Filter         *adaptiveFilterEdit
	FilterScope    string
	Notice         string
	editPath       string
	block          adaptiveBuilderBlock
	blockPrefix    string
	functionCreate *adaptiveFunctionFormView
	change         func(string, string) (configmap.Draft, adaptiveDraftMerge, func(int64) string)
}

func (v adaptivePolicyEditView) Title() string {
	if v.IsNew {
		if v.Callable {
			return "New function"
		}
		return "New filter"
	}
	return "Edit " + v.BlockName
}

func (v adaptivePolicyEditView) ShowForm() bool {
	return v.CanSave && v.BuilderMode() != ""
}

func (v adaptivePolicyEditView) NameField() string {
	if v.IsNew {
		return v.Name
	}
	return v.FilterName
}

func (v adaptivePolicyEditView) filterRenamed() bool {
	if v.IsNew || v.Filter == nil {
		return false
	}
	shown := v.staged[v.BlockName].SetName
	if shown == "" {
		shown = v.BlockName
	}
	return v.FilterName != shown
}

func (v adaptivePolicyEditView) ModeSwitch() adaptivePolicyEditMode {
	return adaptivePolicyEditMode{Path: v.editPath, Builder: !v.IsNew || v.Filter != nil}
}

type adaptivePolicyEditMode struct {
	Path    string
	Builder bool
}

func (v adaptivePolicyEditView) BuilderMode() string {
	if v.Rule != nil {
		return "rules"
	}
	if v.IsNew && !v.Callable && v.Filter == nil {
		return "code"
	}
	if v.Filter != nil {
		return "chain"
	}
	if v.Structured {
		return "structured"
	}
	return ""
}

func (v adaptivePolicyFormView) ModeSwitch() adaptivePolicyEditMode {
	return adaptivePolicyEditMode{Path: adaptivePolicyEditPath(v.Name, false)}
}

func (v adaptiveFunctionFormView) ModeSwitch() adaptivePolicyEditMode {
	return adaptivePolicyEditMode{Path: adaptivePolicyEditPath(v.Name, true)}
}

func adaptivePolicyEditPath(name string, callable bool) string {
	prefix := "/policies/"
	if callable {
		prefix += "functions/"
	}
	return prefix + url.PathEscape(name) + "/edit"
}

func (s *Server) filterEdit(v adaptivePolicyFormView) adaptivePolicyEditView {
	e := v.editSource.newEdit(v, adaptiveBuilderBlock{Name: v.Name, Body: v.Body}, v.Block)
	if v.Err == "" && v.Block != "" {
		s.loadFilterEditor(&e, v.editSource)
	}
	e.PendingCreate = v.staged[v.Name].Kind == configmap.ChangeCreate
	e.change = func(body, name string) (configmap.Draft, adaptiveDraftMerge, func(int64) string) {
		change := updateAdaptivePolicyBody(&v, body, name)
		change.KeepBodyPadding = change.Kind == configmap.ChangeUpdate && v.staged[v.Name].Kind != configmap.ChangeUpdate || v.staged[v.Name].KeepBodyPadding
		return configmap.Draft{Policies: []configmap.PolicyDraft{change}},
			func(pending configmap.Draft) configmap.Draft { return mergePolicyDraft(pending, change) },
			func(revision int64) string { return adaptivePolicyAudit(revision, change) }
	}
	return e
}

func (s *Server) functionEdit(v adaptiveFunctionFormView) adaptivePolicyEditView {
	form := adaptivePolicyFormView{
		Active: v.Active, Name: v.Name, File: v.File, Files: v.Files, Body: v.Body, ReadOnly: v.ReadOnly, IsNew: v.IsNew,
		Flash: v.Flash, Err: v.Err, Errs: v.Errs, Why: v.Why, CanSave: v.CanSave, DraftView: v.DraftView,
		functionSources: v.functionSources,
	}
	block := adaptiveBuilderBlock{Name: v.Name, Body: v.Body, Signature: v.Signature, Callable: true}
	e := v.editSource.newEdit(form, block, v.Block)
	if !v.IsNew {
		e.BlockName = v.shownName()
	}
	if e.Err == "" && v.Block != "" {
		s.loadFunctionRules(&e, v.editSource)
	}
	e.PendingCreate = v.PendingCreate
	if v.IsNew {
		e.functionCreate = &v
	}
	e.change = func(body, _ string) (configmap.Draft, adaptiveDraftMerge, func(int64) string) {
		change := updateAdaptiveFunctionBody(&v, body)
		return configmap.Draft{Functions: []configmap.FunctionDraft{change}},
			func(pending configmap.Draft) configmap.Draft { return mergeFunctionDraft(pending, change) },
			func(revision int64) string { return adaptiveFunctionAudit(revision, change) }
	}
	return e
}

func updateAdaptivePolicyBody(v *adaptivePolicyFormView, body, name string) configmap.PolicyDraft {
	change := configmap.PolicyDraft{Name: v.Name, Kind: configmap.ChangeUpdate}
	if pending := v.staged[v.Name]; pending.Kind == configmap.ChangeCreate {
		change = pending
	}
	change.Body, change.SetName = &body, ""
	if name != "" && name != v.Name {
		change.SetName = name
	}
	if name == "" {
		name = v.Name
	}
	change.Head = v.draftHead(name)
	return change
}

func updateAdaptiveFunctionBody(v *adaptiveFunctionFormView, body string) configmap.FunctionDraft {
	if v.IsNew || v.PendingCreate {
		signature := v.Signature
		change := configmap.FunctionDraft{Name: v.Name, Kind: configmap.ChangeCreate, File: v.File, Signature: &signature, Body: &body, CloneFrom: v.CloneFrom}
		change.SetName, change.Head = v.draftName(), v.draftHead()
		return change
	}
	return configmap.FunctionDraft{Name: v.Name, Kind: configmap.ChangeUpdate, Body: &body, SetName: v.draftName(), Head: v.draftHead()}
}

func (source adaptivePolicyEditSource) newEdit(form adaptivePolicyFormView, block adaptiveBuilderBlock, code string) adaptivePolicyEditView {
	base := adaptivePolicyBuilderView{adaptivePolicyFormView: form, Callable: block.Callable, ListPath: adaptivePoliciesPath}
	if block.Callable {
		base.ListPath = adaptiveFunctionsPath
	}
	path := adaptivePolicyEditPath(block.Name, block.Callable)
	base.FormAction, base.PreviewURL = path, path+"/preview"
	base.Preview = code
	v := adaptivePolicyEditView{
		adaptivePolicyBuilderView: base, BlockName: block.Name, ExistingCode: code,
		editPath: path, block: block,
	}
	if v.Err != "" || code == "" {
		return v
	}

	if !block.Callable {
		v.loadStructuredEdit(source, form.File)
	}
	return v
}

func (v *adaptivePolicyEditView) loadStructuredEdit(source adaptivePolicyEditSource, file string) {
	builder := &v.adaptivePolicyBuilderView
	populateAdaptivePolicyBuilder(builder, source.config, source.pending)
	builder.IsNew, builder.CanSave = false, v.Err == "" && v.Why == "" && !v.ReadOnly
	builder.File = file
	projection, err := builder.projectStructuredPolicyBlock(adaptiveProjectionInput{Block: v.block, File: file})
	if err != nil {
		return
	}
	v.Structured = true
	v.blockPrefix = projection.Prefix
	builder.Name, builder.Direction = projection.Name, projection.Direction
	builder.readBuilderFamilies(projection.Form)
	builder.readBuilderPolicy(projection.Form)
	v.FamilyLabel = adaptiveBuilderFamilyLabel(projection.Family)
	if projection.AlternativeDirection != "" {
		v.Notice = "The same BIRD code fits both directions. The builder is showing the " + projection.Direction + " fields."
	}
}

func (v *adaptivePolicyEditView) readPolicyEdit(form url.Values) (string, error) {
	if mode := v.BuilderMode(); mode == "" || form.Get("editMode") != mode {
		return "", errors.New("The builder no longer matches this block. Reload the page before editing.")
	}
	if v.Filter != nil && !v.IsNew {
		if form.Has("name") {
			v.FilterName = strings.TrimSpace(form.Get("name"))
		}
		if v.filterRenamed() {
			if problem := filterRenameProblem(v.FilterName); problem != "" {
				v.Errs["name"] = problem
				return "", errors.New(problem)
			}
		}
	}
	if v.Filter != nil {
		body, err := v.Filter.read(form)
		for field, problem := range v.Filter.Fields {
			v.Errs[field] = problem
		}
		return body, err
	}
	if v.Rule != nil {
		if v.IsNew {
			v.readNewFunction(form)
			return readFunctionBody(form, "")
		}
		return v.Rule.postedBody(form, v.block.Body)
	}
	v.Errs, v.problems = map[string]string{}, nil
	policy := v.readBuilderPolicy(form)
	if err := v.builderRefusal(); err != nil {
		return "", err
	}
	if !adaptiveBuilderPolicySelects(policy) {
		return "", errors.New(adaptiveBuilderEmptyProblem)
	}
	blocks, err := v.renderBuilderBlocks(policy)
	if err != nil {
		return "", err
	}
	if len(blocks) != 1 {
		return "", errors.New("The edited rules must still render one block for this address family.")
	}
	body := configmap.TrimFilterBody(blocks[0].Body)
	if v.blockPrefix != "" {
		body = v.blockPrefix + body
	}
	if slices.Equal(adaptiveProjectionLines(body), adaptiveProjectionLines(v.block.Body)) {
		return v.block.Body, nil
	}
	return body, nil
}

func (s *Server) renderAdaptivePolicyEdit(w http.ResponseWriter, v adaptivePolicyEditView) {
	render(w, s.log, "adaptive_policy_edit.html", v)
}

func (s *Server) stageAdaptivePolicyEdit(w http.ResponseWriter, r *http.Request, v adaptivePolicyEditView, shown string) {
	if shown != v.DraftView {
		v.Err = staleDraftViewRefusal
		s.renderAdaptivePolicyEdit(w, v)
		return
	}
	body, err := v.readPolicyEdit(r.PostForm)
	if err != nil {
		v.Err = err.Error()
		s.renderAdaptivePolicyEdit(w, v)
		return
	}
	if !v.IsNew && body == v.block.Body && !v.filterRenamed() {
		s.flashRedirect(w, r, v.ListPath, "The form changed nothing on "+v.BlockName+"; nothing was saved.", false)
		return
	}
	if v.Rule != nil && body == birdconf.MaskPasswords(body) {
		if projected, err := projectFunctionRules(body); err == nil {
			v.Rule.Body = projected
		}
	}
	if len(v.Errs) != 0 {
		s.renderAdaptivePolicyEdit(w, v)
		return
	}
	change, merge, audit := v.change(body, v.FilterName)
	staged, outcome, err := s.stagedConfigChange(change, merge, &shown)
	if err != nil {
		s.serverError(w, "stage the config draft", err)
		return
	}
	if stagedConfigRefused(outcome) {
		v.Err = adaptiveOutcomeText(outcome)
		s.renderAdaptivePolicyEdit(w, v)
		return
	}
	if v.Err = s.requiredCandidateCheck(r.Context(), staged, "the "+v.blockKind()); v.Err != "" {
		s.renderAdaptivePolicyEdit(w, v)
		return
	}
	outcome, err = s.saveStagedConfigChange(r, staged, audit)
	if err != nil {
		s.serverError(w, "save the config draft", err)
		return
	}
	if outcome.Revision == 0 {
		v.Err = adaptiveOutcomeText(outcome)
		s.renderAdaptivePolicyEdit(w, v)
		return
	}
	if v.IsNew {
		s.flashRedirect(w, r, v.ListPath, fmt.Sprintf("Staged a new function %s (draft revision %d).", v.Name, outcome.Revision), false)
		return
	}
	s.flashRedirect(w, r, v.ListPath, fmt.Sprintf("Staged a change to %s (draft revision %d).", v.BlockName, outcome.Revision), false)
}

func (v adaptivePolicyEditView) refusal() string {
	if v.Err != "" {
		return v.Err
	}
	if v.Why != "" {
		return v.Why
	}
	return "Editing this " + v.blockKind() + " is read-only."
}

func (s *Server) adaptivePolicyEditPreview(callable bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if adaptive, ok := s.localAdaptiveObjectMode(w, r); !ok {
			return
		} else if !adaptive {
			http.NotFound(w, r)
			return
		}
		if err := r.ParseForm(); err != nil {
			writeJSON(w, previewResp{Err: "Invalid builder form."})
			return
		}
		var v adaptivePolicyEditView
		var err error
		if callable {
			var form adaptiveFunctionFormView
			form, err = s.adaptiveFunctionForm(r.PathValue("name"), "")
			if err == nil {
				if form.IsNew {
					v = s.newFunctionEditor(form, false)
				} else {
					v = s.functionEdit(form)
				}
			}
		} else {
			var form adaptivePolicyFormView
			form, err = s.adaptivePolicyForm(r.PathValue("name"), "")
			if err == nil {
				v = s.filterEdit(form)
			}
		}
		if err != nil {
			writeJSON(w, previewResp{Err: err.Error()})
			return
		}
		if !v.CanSave {
			writeJSON(w, previewResp{Err: v.refusal()})
			return
		}
		if r.PostForm.Get("draftView") != v.DraftView {
			writeJSON(w, previewResp{Err: staleDraftViewRefusal})
			return
		}
		body, err := v.readPolicyEdit(r.PostForm)
		if err != nil {
			writeJSON(w, previewResp{Err: err.Error(), Fields: v.Errs})
			return
		}
		if len(v.Errs) != 0 {
			writeJSON(w, previewResp{Err: "Check the marked fields.", Fields: v.Errs})
			return
		}
		if !v.IsNew && body == v.block.Body && !v.filterRenamed() {
			writeJSON(w, previewResp{Preview: v.ExistingCode, File: v.PreviewFile})
			return
		}
		shown := v.DraftView
		change, merge, _ := v.change(body, v.FilterName)
		staged, outcome, err := s.stagedConfigChange(change, merge, &shown)
		kind := v.blockKind()
		if err != nil {
			s.log.Error("build policy preview", "kind", kind, "error", err)
			writeJSON(w, previewResp{Err: "Could not build the " + kind + " preview."})
			return
		}
		if stagedConfigRefused(outcome) {
			writeJSON(w, previewResp{Err: adaptiveOutcomeText(outcome)})
			return
		}
		if refusal := s.requiredCandidateCheck(r.Context(), staged, "the "+kind); refusal != "" {
			writeJSON(w, previewResp{Err: refusal})
			return
		}
		files := staged.candidate.parsed.Files
		if callable {
			name := v.BlockName
			if v.IsNew {
				name = v.Name
			}
			writeJSON(w, previewResp{Preview: functionCandidateBlock(files, name), File: v.PreviewFile})
			return
		}
		writeJSON(w, previewResp{Preview: filterCandidateBlock(files, v.FilterName), File: v.PreviewFile})
	}
}

func functionCandidateBlock(files []*birdcfg.File, name string) string {
	parsed := &birdcfg.ParsedConfig{Files: files}
	for _, function := range configmap.ProjectConfig(parsed).Functions {
		if function.Name == name {
			src, node, ok := chainNodeAt(parsed, function.Span)
			if ok {
				return birdconf.MaskPasswords(src[node.Span.Start.Offset:node.Span.End.Offset])
			}
			break
		}
	}
	return ""
}
