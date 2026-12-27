package web

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/configmap"
	"github.com/valcryst/birdy-ng/internal/store"
)

// defaultFunctionSignature is only the form's starting text: BIRD requires the
// parentheses, and everything else about a signature is the operator's to write.
const defaultFunctionSignature = "()"

// newFunctionPlaceholder stands where the name goes in the block an empty form shows.
const newFunctionPlaceholder = "FUNCTION_NAME"

// adaptiveFunctionsPath is the tab every function action returns to.
const adaptiveFunctionsPath = adaptivePoliciesPath + "?tab=" + policiesTabFunctions

var errAdaptiveFunctionMissing = errors.New("adaptive function not found")

type adaptiveFunctionFormView struct {
	Active    string
	ReadOnly  bool
	Flash     string
	IsNew     bool
	Name      string
	CloneFrom string
	// Files and File are the create-only placement choice.
	Files []adaptivePolicyFile
	File  string
	// Signature is the text between the name and the opening brace.
	Signature string
	Body      string
	Block     string
	// SetName and Head are what an edited declaration changes: the name when it is no
	// longer Name, and the head when the operator wrote one.
	SetName        string
	Head           string
	PendingRemoval bool
	// PendingCreate marks a function only the pending draft declares: the form
	// reopens that create, and a save amends its body in the draft.
	PendingCreate   bool
	Err             string
	Why             string
	CanSave         bool
	Errs            map[string]string
	Blockers        []string
	Draft           *adaptiveDraftStatus
	DraftView       string
	functionSources map[string]string
	staged          map[string]configmap.FunctionDraft
	editSource      adaptivePolicyEditSource
}

// CalledFunctions shows the declarations the body calls, like the policy form does.
func (v adaptiveFunctionFormView) CalledFunctions() []adaptivePolicyFunction {
	return calledFunctions(v.Body, v.functionSources)
}

func (s *Server) handleAdaptiveFunctionForm(w http.ResponseWriter, r *http.Request) {
	if adaptive, ok := s.localAdaptiveObjectMode(w, r); !ok {
		return
	} else if !adaptive {
		http.NotFound(w, r)
		return
	}
	v, err := s.adaptiveFunctionForm(r.PathValue("name"), r.URL.Query().Get("clone"))
	switch {
	case errors.Is(err, errAdaptiveFunctionMissing):
		http.NotFound(w, r)
		return
	case err != nil:
		s.serverError(w, "read the adaptive function", err)
		return
	}
	v.Flash = s.flashMsg(w, r)
	// The rule diagram only exists as an editor, so a locked function shows its code.
	if !v.IsNew && v.CanSave && r.URL.Query().Get("mode") != "code" {
		s.renderAdaptivePolicyEdit(w, s.functionEdit(v))
		return
	}
	render(w, s.log, "adaptive_function_form.html", v)
}

// handleAdaptiveFunctionSave stages a new or changed function as the pending draft.
// It writes no config file.
func (s *Server) handleAdaptiveFunctionSave(w http.ResponseWriter, r *http.Request) {
	if !adaptiveObjectFormMarked(r) {
		http.Error(w, staleAdaptiveFormRefusal, http.StatusConflict)
		return
	}
	finish, shown, ok := s.beginAdaptiveObjectWrite(w, r, "the policies page")
	if !ok {
		return
	}
	defer finish()
	if s.refuseRemotePinOnLocalSelection(w, r, adaptiveFunctionsPath) {
		return
	}
	v, err := s.adaptiveFunctionForm(r.PathValue("name"), r.PostFormValue("clone"))
	switch {
	case errors.Is(err, errAdaptiveFunctionMissing):
		http.NotFound(w, r)
		return
	case err != nil:
		s.serverError(w, "read the adaptive function", err)
		return
	}
	if v.Err != "" || !v.CanSave {
		render(w, s.log, "adaptive_function_form.html", v)
		return
	}
	if !v.IsNew && r.PostForm.Get("policyBuilder") == "1" {
		s.stageAdaptivePolicyEdit(w, r, s.functionEdit(v), shown)
		return
	}
	change, unchanged, valid := adaptiveFunctionChangeFromForm(r, &v)
	if !valid {
		render(w, s.log, "adaptive_function_form.html", v)
		return
	}
	if unchanged {
		s.flashRedirect(w, r, adaptiveFunctionsPath, "The form changed nothing on "+v.Name+"; nothing was saved.", false)
		return
	}
	staged, outcome, err := s.stagedConfigChange(configmap.Draft{Functions: []configmap.FunctionDraft{change}},
		func(pending configmap.Draft) configmap.Draft { return mergeFunctionDraft(pending, change) }, &shown)
	if err != nil {
		s.serverError(w, "stage the config draft", err)
		return
	}
	if stagedConfigRefused(outcome) {
		s.renderFunctionSaveRefusal(w, v, outcome)
		return
	}
	s.saveCheckedFunctionDraft(w, r, v, change, staged)
}

// saveCheckedFunctionDraft runs the apply's own checker on the candidate before the
// draft is stored: a body is code, so an undefined symbol or a type error is refused
// while the form still holds the text.
func (s *Server) saveCheckedFunctionDraft(w http.ResponseWriter, r *http.Request, v adaptiveFunctionFormView,
	change configmap.FunctionDraft, staged adaptiveStagedChange) {
	if failure := s.requiredCandidateCheck(r.Context(), staged, "the function"); failure != "" {
		v.Err = failure
		render(w, s.log, "adaptive_function_form.html", v)
		return
	}
	outcome, err := s.saveStagedConfigChange(r, staged, func(revision int64) string {
		return adaptiveFunctionAudit(revision, change)
	})
	if err != nil {
		s.serverError(w, "save the config draft", err)
		return
	}
	if outcome.Revision == 0 {
		s.renderFunctionSaveRefusal(w, v, outcome)
		return
	}
	message := fmt.Sprintf("Staged a change to function %s (draft revision %d).", change.Name, outcome.Revision)
	if change.Kind == configmap.ChangeCreate {
		message = fmt.Sprintf("Staged a new function %s (draft revision %d).", change.Name, outcome.Revision)
	}
	s.flashRedirect(w, r, adaptiveFunctionsPath, message, false)
}

func (s *Server) renderFunctionSaveRefusal(w http.ResponseWriter, v adaptiveFunctionFormView, outcome adaptiveSaveOutcome) {
	v.Err, v.Why, v.Blockers = outcome.Err, outcome.Why, outcome.Blockers
	v.CanSave = v.Err == "" && v.Why == ""
	render(w, s.log, "adaptive_function_form.html", v)
}

// handleAdaptiveFunctionDelete stages the removal of one function block. The updater
// refuses a name another statement still calls; the page reports that refusal and
// stages nothing.
func (s *Server) handleAdaptiveFunctionDelete(w http.ResponseWriter, r *http.Request) {
	if !adaptiveObjectFormMarked(r) {
		http.Error(w, staleAdaptiveFormRefusal, http.StatusConflict)
		return
	}
	finish, shown, ok := s.beginAdaptiveObjectWrite(w, r, "the policies page")
	if !ok {
		return
	}
	defer finish()
	if s.refuseRemotePinOnLocalSelection(w, r, adaptiveFunctionsPath) {
		return
	}
	name := r.PathValue("name")
	source, err := s.readAdaptiveConfig()
	if err != nil {
		s.flashRedirect(w, r, adaptiveFunctionsPath, "The removal of function "+name+" was not staged: "+err.Error(), true)
		return
	}
	held, err := s.readAdaptiveObjectDraft(source)
	if err != nil {
		s.flashRedirect(w, r, adaptiveFunctionsPath, "The removal of function "+name+" was not staged: "+err.Error(), true)
		return
	}
	if _, found, problem := adaptiveFunctionIn(source, name); problem != "" {
		s.flashRedirect(w, r, adaptiveFunctionsPath, problem+" Nothing was staged.", true)
		return
	} else if !found {
		if stagedFunctions(held.Pending)[name].Kind == configmap.ChangeCreate {
			s.flashRedirect(w, r, adaptiveFunctionsPath, "Function "+name+" exists only in the pending draft. Discard that draft under Changes to drop it. Nothing was staged.", true)
			return
		}
		http.NotFound(w, r)
		return
	}
	change := configmap.FunctionDraft{Name: name, Kind: configmap.ChangeDelete}
	staged, outcome, err := s.stagedConfigChange(configmap.Draft{Functions: []configmap.FunctionDraft{change}},
		func(pending configmap.Draft) configmap.Draft { return mergeFunctionDraft(pending, change) }, &shown)
	if err != nil {
		s.serverError(w, "stage the config draft", err)
		return
	}
	if !stagedConfigRefused(outcome) {
		if failure := s.requiredCandidateCheck(r.Context(), staged, "the function removal"); failure != "" {
			outcome.Err = failure
		} else {
			outcome, err = s.saveStagedConfigChange(r, staged, func(revision int64) string { return adaptiveFunctionAudit(revision, change) })
		}
	}
	if err != nil {
		s.serverError(w, "save the config draft", err)
		return
	}
	if outcome.Revision == 0 {
		s.flashRedirect(w, r, adaptiveFunctionsPath, "The removal of function "+name+" was not staged: "+adaptiveOutcomeText(outcome), true)
		return
	}
	s.flashRedirect(w, r, adaptiveFunctionsPath, fmt.Sprintf("Staged the removal of function %s (draft revision %d).", name, outcome.Revision), false)
}

// adaptiveFunctionForm reads the files once and builds the page of one function; an
// empty name is the create form.
func (s *Server) adaptiveFunctionForm(name, clone string) (adaptiveFunctionFormView, error) {
	v := adaptiveFunctionFormView{Active: "policies/functions", ReadOnly: s.readOnly, IsNew: name == "", Name: name, Errs: map[string]string{}}
	source, err := s.readAdaptiveConfig()
	if err != nil {
		v.Err = err.Error()
		return v, nil
	}
	v.Files, v.File = adaptivePolicyFiles(source)
	if v.IsNew {
		v.CloneFrom = clone
	}
	held, err := s.readAdaptiveObjectDraft(source)
	if err != nil {
		v.Why = "The pending config draft cannot be read: " + err.Error()
	}
	if held.Present {
		v.Draft = &held.Status
	}
	v.DraftView = held.Status.ViewToken
	v.staged = stagedFunctions(held.Pending)
	v.editSource = adaptivePolicyEditSource{source, held.Pending}
	v.functionSources = adaptiveFunctionSources(source.parsed)
	if v.IsNew && v.CloneFrom == "" {
		v.Signature = defaultFunctionSignature
	} else if err := fillFunctionFormBody(&v, source, policyFormSource(v.Name, v.CloneFrom)); err != nil {
		return v, err
	}
	if v.Why == "" {
		v.Why = adaptiveObjectRefusal(v.Draft)
	}
	if v.Why == "" && v.PendingRemoval {
		v.Why = "A pending draft removes this function. Apply or discard that draft under Changes first."
	}
	v.CanSave = !v.ReadOnly && v.Why == ""
	v.Block = v.declaration()
	return v, nil
}

// fillFunctionFormBody shows the code the file carries and what the pending draft
// already stages for it. A name the files do not declare is
// errAdaptiveFunctionMissing, so the page answers 404 rather than offering a save the
// updater would refuse.
func fillFunctionFormBody(v *adaptiveFunctionFormView, source adaptiveConfig, name string) error {
	function, found, problem := adaptiveFunctionIn(source, name)
	switch {
	case problem != "":
		v.Why = problem
	case !found:
		if v.CloneFrom != "" {
			return errAdaptiveFunctionMissing
		}
		return fillPendingCreate(v)
	default:
		v.Signature, v.Body, v.File = function.Signature, function.Text, function.Span.File
	}
	if change, staged := v.staged[name]; staged {
		v.PendingRemoval = change.Kind == configmap.ChangeDelete
		if change.Kind == configmap.ChangeUpdate && change.Body != nil {
			v.Body = *change.Body
			v.readStagedHead(change)
		}
	}
	return nil
}

func (v *adaptiveFunctionFormView) readStagedHead(change configmap.FunctionDraft) {
	v.SetName = change.SetName
	if change.Head == nil {
		return
	}
	v.Head = *change.Head
	if block, err := configmap.ReadDeclaredBlock(configmap.NamedFunction, v.Head+"\n}"); err == nil {
		v.Signature = block.Signature
	}
}

func (v adaptiveFunctionFormView) shownName() string {
	switch {
	case v.SetName != "":
		return v.SetName
	case v.Name != "":
		return v.Name
	case v.CloneFrom != "":
		return v.CloneFrom
	}
	return newFunctionPlaceholder
}

func (v adaptiveFunctionFormView) declaration() string {
	if v.Head != "" {
		return configmap.DeclaredBlockText(*v.draftHead(), v.Body)
	}
	return configmap.FunctionBlockText(v.shownName(), v.Signature, v.Body)
}

func (v adaptiveFunctionFormView) draftName() string {
	if v.SetName == v.Name {
		return ""
	}
	return v.SetName
}

// draftHead is nil while nobody wrote a head, so birdy keeps the one in the file.
func (v adaptiveFunctionFormView) draftHead() *string {
	if v.Head == "" {
		return nil
	}
	head := configmap.RenameDeclaration(configmap.NamedFunction, v.Head, v.shownName())
	return &head
}

// fillPendingCreate reopens a function only the pending draft declares. A name the
// draft does not create either is errAdaptiveFunctionMissing.
func fillPendingCreate(v *adaptiveFunctionFormView) error {
	change, staged := v.staged[v.Name]
	if !staged || change.Kind != configmap.ChangeCreate || change.Signature == nil || change.Body == nil {
		return errAdaptiveFunctionMissing
	}
	v.PendingCreate = true
	v.Signature, v.Body, v.File, v.CloneFrom = *change.Signature, *change.Body, change.File, change.CloneFrom
	v.readStagedHead(change)
	return nil
}

// adaptiveFunctionChangeFromForm reads the posted fields into the change to stage.
// unchanged is true when an edit posts the body the form showed. An empty body is
// valid: BIRD does not require a statement in a function.
func adaptiveFunctionChangeFromForm(r *http.Request, v *adaptiveFunctionFormView) (change configmap.FunctionDraft, unchanged, valid bool) {
	shownBody := v.Body
	shown, _ := configmap.ReadDeclaredBlock(configmap.NamedFunction, v.Block)
	v.Block = normalizePolicyEditorText(r.PostFormValue("block"))
	block, err := readPostedBlock(configmap.NamedFunction, v.Block, newFunctionPlaceholder)
	if err != nil {
		v.Errs["block"] = err.Error()
		return change, false, false
	}
	v.Body = configmap.TrimFilterBody(block.Body)
	headChanged := block.Head != shown.Head
	if v.IsNew {
		v.Name = block.Name
		if v.CloneFrom == "" {
			v.File = strings.TrimSpace(r.PostFormValue("file"))
		}
		recordFieldProblem(v.Errs, "block", newFunctionNameProblem(v))
		recordFieldProblem(v.Errs, "file", functionTargetFileProblem(v))
	} else if block.Name != v.shownName() {
		recordFieldProblem(v.Errs, "block", filterRenameProblem(block.Name))
		v.SetName = block.Name
	}
	if headChanged {
		v.Signature, v.Head = block.Signature, block.Head
	}
	if len(v.Errs) != 0 {
		return change, false, false
	}
	if !v.IsNew && !headChanged && v.Body == normalizePolicyEditorText(shownBody) {
		return change, true, true
	}
	body := v.Body
	return updateAdaptiveFunctionBody(v, body), false, true
}

func (v *adaptiveFunctionFormView) readNewFunctionFields(name, file, signature string) {
	v.Name = strings.TrimSpace(name)
	if v.CloneFrom == "" {
		v.File = strings.TrimSpace(file)
	}
	v.Signature = strings.TrimSpace(signature)
	recordFieldProblem(v.Errs, "name", newFunctionNameProblem(v))
	recordFieldProblem(v.Errs, "file", functionTargetFileProblem(v))
	if v.Signature == "" {
		v.Errs["signature"] = "A function needs its parameter list, at least ()."
	}
}

// newFunctionNameProblem checks what the updater does not: the shape of the name, the
// words BIRD's command line takes, and a name the draft already changes. Names the
// files declare are the updater's to refuse.
func newFunctionNameProblem(v *adaptiveFunctionFormView) string {
	switch {
	case v.Name == "":
		return "A function needs a name."
	case !birdc.SymbolName(v.Name):
		return "A name is letters, digits and underscores, and does not start with a digit."
	}
	if _, staged := v.staged[v.Name]; staged {
		return "A pending draft already changes a function with this name."
	}
	return store.ControlKeywordError(v.Name)
}

func functionTargetFileProblem(v *adaptiveFunctionFormView) string {
	for _, file := range v.Files {
		if file.Path == v.File {
			return ""
		}
	}
	return "Choose a file of this config."
}

// adaptiveFunctionIn finds one function in the projection. A name the config declares
// twice returns the reason no draft can address it.
func adaptiveFunctionIn(source adaptiveConfig, name string) (function configmap.Function, found bool, problem string) {
	count := 0
	for _, candidate := range configmap.ProjectConfig(source.parsed).Functions {
		if candidate.Name == name {
			function = candidate
			count++
		}
	}
	switch count {
	case 1:
		return function, true, ""
	case 0:
		return configmap.Function{}, false, ""
	}
	return configmap.Function{}, false, adaptivePolicyDuplicateProblem(name)
}

func stagedFunctions(pending configmap.Draft) map[string]configmap.FunctionDraft {
	staged := make(map[string]configmap.FunctionDraft, len(pending.Functions))
	for _, change := range pending.Functions {
		staged[change.Name] = change
	}
	return staged
}

func mergeFunctionDraft(pending configmap.Draft, change configmap.FunctionDraft) configmap.Draft {
	merged := pending
	merged.Functions = mergeNamedDraft(pending.Functions, change,
		func(function configmap.FunctionDraft) string { return function.Name },
		func(_, change configmap.FunctionDraft) configmap.FunctionDraft { return change })
	return merged
}

func adaptiveFunctionAudit(revision int64, change configmap.FunctionDraft) string {
	message := fmt.Sprintf("saved pending config draft revision %d: function %s", revision, change.Name)
	switch change.Kind {
	case configmap.ChangeDelete:
		return message + " removed"
	case configmap.ChangeCreate:
		return message + " created"
	}
	return message + " updated"
}
