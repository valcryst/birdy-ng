package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/configmap"
	birdconf "github.com/valcryst/birdy-ng/internal/render"
)

type adaptivePolicyEditSource struct {
	config  adaptiveConfig
	pending configmap.Draft
}

type adaptivePolicyEditView struct {
	adaptivePolicyBuilderView
	BlockName     string
	ExistingCode  string
	PreviewFile   string
	FamilyLabel   string
	Structured    bool
	PendingCreate bool
	Rule          *adaptivePolicyRuleEdit
	Filter        *adaptiveFilterEdit
	FilterScope   string
	Notice        string
	editPath      string
	block         adaptiveBuilderBlock
	change        func(string, string) (configmap.Draft, adaptiveDraftMerge, func(int64) string)
}

func (v adaptivePolicyEditView) Title() string {
	if v.IsNew {
		return "New filter"
	}
	return "Edit " + v.BlockName
}

func (v adaptivePolicyEditView) ShowForm() bool {
	return v.CanSave && (v.IsNew || v.BuilderMode() != "")
}

func (v adaptivePolicyEditView) NameField() string {
	if v.IsNew {
		return v.Name
	}
	return v.FilterName
}

func (v adaptivePolicyEditView) CalledFunctions() []adaptivePolicyFunction {
	return calledFunctions(v.block.Body, v.functionSources)
}

func (v adaptivePolicyEditView) filterRenamed() bool {
	if v.Filter == nil {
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
	if v.IsNew && v.Filter == nil {
		return "code"
	}
	if v.Filter != nil {
		return "chain"
	}
	if v.Structured {
		return "structured"
	}
	if v.Rule != nil {
		return "rules"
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

func (v adaptiveFunctionFormView) policyEdit() adaptivePolicyEditView {
	form := adaptivePolicyFormView{
		Active: v.Active, Name: v.Name, File: v.File, Body: v.Body, ReadOnly: v.ReadOnly,
		Flash: v.Flash, Err: v.Err, Errs: v.Errs, Why: v.Why, CanSave: v.CanSave, DraftView: v.DraftView,
		functionSources: v.functionSources,
	}
	block := adaptiveBuilderBlock{Name: v.Name, Body: v.Body, Signature: v.Signature, Callable: true}
	e := v.editSource.newEdit(form, block, v.Block)
	e.PendingCreate = v.PendingCreate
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
	return change
}

func updateAdaptiveFunctionBody(v *adaptiveFunctionFormView, body string) configmap.FunctionDraft {
	if v.IsNew || v.PendingCreate {
		signature := v.Signature
		return configmap.FunctionDraft{Name: v.Name, Kind: configmap.ChangeCreate, File: v.File, Signature: &signature, Body: &body, CloneFrom: v.CloneFrom}
	}
	return configmap.FunctionDraft{Name: v.Name, Kind: configmap.ChangeUpdate, Body: &body}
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

	// The policy renderer models parameterless bool functions only; rule fields keep other signatures intact.
	if !block.Callable || strings.Join(strings.Fields(block.Signature), "") == strings.Join(strings.Fields(birdconf.StructuredFunctionSignature), "") {
		v.loadStructuredEdit(source, form.File)
	}
	if !v.Structured && block.Callable {
		rule, err := newAdaptivePolicyRuleEdit(block)
		if err != nil {
			v.Notice = "This body could not be split into editable rules. Use BIRD code to change it."
		} else {
			v.Rule = &rule
		}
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
	if v.Filter != nil {
		if form.Has("name") {
			v.FilterName = strings.TrimSpace(form.Get("name"))
		}
		if v.filterRenamed() {
			if problem := filterRenameProblem(v.FilterName); problem != "" {
				v.Errs["name"] = problem
				return "", errors.New(problem)
			}
		}
		body, err := v.Filter.read(form)
		for field, problem := range v.Filter.Fields {
			v.Errs[field] = problem
		}
		return body, err
	}
	if v.Rule != nil {
		posted, body, err := v.Rule.applyPostedValues(form)
		v.Rule = &posted
		if errors.Is(err, errAdaptivePolicyRuleInvalid) {
			for _, field := range posted.Fields() {
				if field.Error != "" {
					v.Errs[field.Key] = field.Error
				}
			}
		}
		return body, err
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
	if slices.Equal(adaptiveProjectionLines(body), adaptiveProjectionLines(v.block.Body)) {
		return v.block.Body, nil
	}
	return body, nil
}

func (v adaptivePolicyEditView) editedBlock(body string) string {
	if body == v.block.Body {
		return v.ExistingCode
	}
	if v.Callable {
		return configmap.FunctionBlockText(v.BlockName, v.block.Signature, body)
	}
	return birdconf.MaskPasswords(configmap.FilterBlockText(v.BlockName, body))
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
	if body == v.block.Body && !v.filterRenamed() {
		s.flashRedirect(w, r, v.ListPath, "The form changed nothing on "+v.BlockName+"; nothing was saved.", false)
		return
	}
	if v.Callable {
		v.Preview = v.editedBlock(body)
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
	s.flashRedirect(w, r, v.ListPath, fmt.Sprintf("Staged a change to %s (draft revision %d).", v.BlockName, outcome.Revision), false)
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
			v = form.policyEdit()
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
		if v.Filter != nil {
			preview := v.ExistingCode
			if body != v.block.Body || v.filterRenamed() {
				shown := v.DraftView
				change, merge, _ := v.change(body, v.FilterName)
				staged, outcome, err := s.stagedConfigChange(change, merge, &shown)
				if err != nil {
					s.log.Error("build filter preview", "error", err)
					writeJSON(w, previewResp{Err: "Could not build the filter preview."})
					return
				}
				if stagedConfigRefused(outcome) {
					writeJSON(w, previewResp{Err: adaptiveOutcomeText(outcome)})
					return
				}
				if refusal := s.requiredCandidateCheck(r.Context(), staged, "the filter"); refusal != "" {
					writeJSON(w, previewResp{Err: refusal})
					return
				}
				preview = filterCandidateBlock(staged.candidate.parsed.Files, v.FilterName)
			}
			writeJSON(w, previewResp{Preview: preview, File: v.PreviewFile})
			return
		}
		writeJSON(w, previewResp{Preview: v.editedBlock(body)})
	}
}
