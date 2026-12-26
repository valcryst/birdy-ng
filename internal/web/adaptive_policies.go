package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
	birdconf "github.com/valcryst/birdy-ng/internal/render"
	"github.com/valcryst/birdy-ng/internal/store"
)

const adaptivePoliciesPath = "/policies"

// errAdaptivePolicyMissing is a filter name the config files do not declare; the
// page answers 404 like it does for a name the native model does not hold.
var errAdaptivePolicyMissing = errors.New("adaptive filter not found")

// adaptivePolicyFile is one file a new filter can be written to. Path is what the
// form posts and the updater matches against the parsed config; Label is the
// config-relative name the select shows.
type adaptivePolicyFile struct {
	Path  string
	Label string
}

type adaptivePolicyFormView struct {
	Active     string
	ReadOnly   bool
	Flash      string
	IsNew      bool
	Name       string
	FilterName string
	CloneFrom  string
	// Files and File are the create-only placement choice: a filter has to be
	// read after the functions it calls and before the channels that name it.
	Files []adaptivePolicyFile
	File  string
	// Body is the filter body as the file writes it, or what a refused save posted.
	Body   string
	Header configmap.FilterHeader
	// Block is the block the draft would write, for the page's preview.
	Block           string
	functionSources map[string]string
	PendingRemoval  bool
	editSource      adaptivePolicyEditSource
	// Err stops the form because the files cannot be read; Why is a refusal that
	// leaves the page readable.
	Err       string
	Why       string
	CanSave   bool
	Errs      map[string]string
	Blockers  []string
	Notice    string
	Draft     *adaptiveDraftStatus
	DraftView string
	// staged is what the pending draft already does to a filter, keyed by name;
	// the template has no use for it.
	staged map[string]configmap.PolicyDraft
}

// handleAdaptivePolicyForm renders the create form for an empty name and the edit
// form for a filter the files declare. The body is the config's code, not a set of
// model fields: nothing here turns the native policy model into filter code.
func (s *Server) handleAdaptivePolicyForm(w http.ResponseWriter, r *http.Request, name string) {
	v, err := s.adaptivePolicyForm(name, r.URL.Query().Get("clone"))
	switch {
	case errors.Is(err, errAdaptivePolicyMissing):
		http.NotFound(w, r)
		return
	case err != nil:
		s.serverError(w, "read the adaptive filter", err)
		return
	}
	v.Flash = s.flashMsg(w, r)
	if !v.IsNew && r.URL.Query().Get("mode") != "code" {
		edit := s.filterEdit(v)
		if edit.BuilderMode() != "" {
			s.renderAdaptivePolicyEdit(w, edit)
			return
		}
		v.Notice = edit.Notice
	}
	render(w, s.log, "adaptive_policy_form.html", v)
}

// handleAdaptivePolicySave stages a new or changed filter as the pending draft. It
// writes no config file and no model row.
func (s *Server) handleAdaptivePolicySave(w http.ResponseWriter, r *http.Request) {
	finish, shown, ok := s.beginAdaptiveObjectWrite(w, r, "the policies page")
	if !ok {
		return
	}
	defer finish()
	// The switcher can move to Local while a remote page is open; the form still
	// names its target, so the local file must not take the change.
	if remotePinnedFormOnLocalSelection(r) {
		s.flashRedirect(w, r, adaptivePoliciesPath, remoteModelPeerPinChanged, true)
		return
	}
	v, err := s.adaptivePolicyForm(r.PathValue("name"), r.PostFormValue("clone"))
	switch {
	case errors.Is(err, errAdaptivePolicyMissing):
		http.NotFound(w, r)
		return
	case err != nil:
		s.serverError(w, "read the adaptive filter", err)
		return
	}
	if v.IsNew && v.CloneFrom == "" {
		s.stageAdaptiveFilterNew(w, r, v, shown)
		return
	}
	if v.Err != "" || !v.CanSave {
		render(w, s.log, "adaptive_policy_form.html", v)
		return
	}
	if !v.IsNew && r.PostForm.Get("policyBuilder") == "1" {
		s.stageAdaptivePolicyEdit(w, r, s.filterEdit(v), shown)
		return
	}
	change, unchanged, valid := adaptivePolicyChangeFromForm(r, &v)
	if !valid {
		render(w, s.log, "adaptive_policy_form.html", v)
		return
	}
	if unchanged {
		s.flashRedirect(w, r, adaptivePoliciesPath, "The form changed nothing on "+v.Name+"; nothing was saved.", false)
		return
	}
	staged, outcome, err := s.stagedConfigChange(configmap.Draft{Policies: []configmap.PolicyDraft{change}},
		func(pending configmap.Draft) configmap.Draft { return mergePolicyDraft(pending, change) }, &shown)
	if err != nil {
		s.serverError(w, "stage the config draft", err)
		return
	}
	if stagedConfigRefused(outcome) {
		s.renderPolicySaveRefusal(w, v, outcome)
		return
	}
	s.saveCheckedPolicyDraft(w, r, v, change, staged)
}

// saveCheckedPolicyDraft runs the apply's own checker on the candidate before the
// draft is stored. A body is code, so an undefined symbol or a filter placed after
// the channel that names it is refused while the form still holds the text.
func (s *Server) saveCheckedPolicyDraft(w http.ResponseWriter, r *http.Request, v adaptivePolicyFormView,
	change configmap.PolicyDraft, staged adaptiveStagedChange) {
	// The check runs on the masked candidate, and so does the line report: a
	// password near the refused statement must not reach the form.
	masked := birdconf.MaskPasswords(staged.candidate.parsed.Logical)
	if res := birdconf.Check(r.Context(), s.birdBinary, masked); !res.OK && (res.Skipped == "" || change.CloneFrom != "" || change.SetName != "") {
		if res.Skipped != "" {
			v.Err = "Cannot verify the filter with bird -p: " + res.Skipped
		} else {
			v.Err = policyCheckFailure(res, masked, "the filter")
		}
		render(w, s.log, "adaptive_policy_form.html", v)
		return
	}
	outcome, err := s.saveStagedConfigChange(r, staged, func(revision int64) string {
		return adaptivePolicyAudit(revision, change)
	})
	if err != nil {
		s.serverError(w, "save the config draft", err)
		return
	}
	if outcome.Revision == 0 {
		s.renderPolicySaveRefusal(w, v, outcome)
		return
	}
	message := fmt.Sprintf("Staged a change to %s (draft revision %d).", change.Name, outcome.Revision)
	if change.Kind == configmap.ChangeCreate {
		message = fmt.Sprintf("Staged a new policy %s (draft revision %d).", change.Name, outcome.Revision)
	}
	s.flashRedirect(w, r, adaptivePoliciesPath, message, false)
}

// requiredCandidateCheck refuses to store code BIRD has not read: a missing or
// failing bird -p is a refusal, because a function body or a structured policy is
// code the parser of birdy cannot judge. The check and its line report run on the
// masked candidate, so a password near the refused statement never reaches a page.
func (s *Server) requiredCandidateCheck(ctx context.Context, staged adaptiveStagedChange, subject string) string {
	masked := birdconf.MaskPasswords(staged.candidate.parsed.Logical)
	res := birdconf.Check(ctx, s.birdBinary, masked)
	if res.Skipped != "" {
		return "Cannot verify " + subject + " with bird -p: " + res.Skipped
	}
	if !res.OK {
		return policyCheckFailure(res, masked, subject)
	}
	return ""
}

// policyCheckFailure reports what bird -p refused and the candidate line it named,
// so the form shows the code that failed instead of a line number in a file the
// operator never sees.
func policyCheckFailure(res birdconf.CheckResult, candidate, subject string) string {
	message := "bird -p rejected " + subject + ": " + res.Output
	if line := policyCheckLine(res.Output, candidate); line != "" {
		message += "\n" + line
	}
	return message
}

// policyCheckLine reads the line number out of bird's own report; a message that
// names none keeps the raw output only.
func policyCheckLine(output, candidate string) string {
	const prefix = "bird.conf:"
	at := strings.Index(output, prefix)
	if at < 0 {
		return ""
	}
	rest := output[at+len(prefix):]
	end := strings.IndexByte(rest, ':')
	if end < 0 {
		return ""
	}
	number, err := strconv.Atoi(rest[:end])
	if err != nil {
		return ""
	}
	for _, line := range candidateLines(candidate) {
		if line.Number == number {
			return line.Text
		}
	}
	return ""
}

func (s *Server) renderPolicySaveRefusal(w http.ResponseWriter, v adaptivePolicyFormView, outcome adaptiveSaveOutcome) {
	v.Err, v.Why, v.Blockers = outcome.Err, outcome.Why, outcome.Blockers
	v.CanSave = v.Err == "" && v.Why == ""
	render(w, s.log, "adaptive_policy_form.html", v)
}

// handleAdaptivePolicyDelete stages the removal of one filter block. The updater
// refuses a name another statement still uses, because BIRD resolves a filter name
// where it stands; the page reports that refusal and stages nothing.
func (s *Server) handleAdaptivePolicyDelete(w http.ResponseWriter, r *http.Request) {
	finish, shown, ok := s.beginAdaptiveObjectWrite(w, r, "the policies page")
	if !ok {
		return
	}
	defer finish()
	// The switcher can move to Local while a remote page is open; the form still
	// names its target, so the local file must not take the change.
	if remotePinnedFormOnLocalSelection(r) {
		s.flashRedirect(w, r, adaptivePoliciesPath, remoteModelPeerPinChanged, true)
		return
	}
	name := r.PathValue("name")
	source, err := s.readAdaptiveConfig()
	if err != nil {
		s.flashRedirect(w, r, adaptivePoliciesPath, "The removal of "+name+" was not staged: "+err.Error(), true)
		return
	}
	if _, found, problem := adaptivePolicyIn(source, name); problem != "" {
		s.flashRedirect(w, r, adaptivePoliciesPath, problem+" Nothing was staged.", true)
		return
	} else if !found {
		http.NotFound(w, r)
		return
	}
	change := configmap.PolicyDraft{Name: name, Kind: configmap.ChangeDelete}
	outcome, err := s.saveAdaptiveObjectChange(r, configmap.Draft{Policies: []configmap.PolicyDraft{change}},
		func(pending configmap.Draft) configmap.Draft { return mergePolicyDraft(pending, change) },
		shown, func(revision int64) string { return adaptivePolicyAudit(revision, change) })
	if err != nil {
		s.serverError(w, "save the config draft", err)
		return
	}
	if outcome.Revision == 0 {
		s.flashRedirect(w, r, adaptivePoliciesPath, "The removal of "+name+" was not staged: "+adaptiveOutcomeText(outcome), true)
		return
	}
	s.flashRedirect(w, r, adaptivePoliciesPath, fmt.Sprintf("Staged the removal of %s (draft revision %d).", name, outcome.Revision), false)
}

// adaptivePolicyForm reads the files once and builds the page of one filter; an
// empty name is the create form.
func (s *Server) adaptivePolicyForm(name, clone string) (adaptivePolicyFormView, error) {
	v := adaptivePolicyFormView{Active: "policies/filters", ReadOnly: s.readOnly, IsNew: name == "", Name: name, Errs: map[string]string{}}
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
	v.staged = stagedPolicies(held.Pending)
	v.editSource = adaptivePolicyEditSource{source, held.Pending}
	if !v.IsNew || v.CloneFrom != "" {
		if err := fillPolicyFormBody(&v, source, policyFormSource(v.Name, v.CloneFrom)); err != nil {
			return v, err
		}
		v.functionSources = adaptiveFunctionSources(source.parsed)
	}
	if v.Why == "" {
		v.Why = adaptiveObjectRefusal(v.Draft)
	}
	if v.Why == "" && v.PendingRemoval {
		v.Why = "A pending draft removes this filter. Apply or discard that draft under Changes first."
	}
	v.CanSave = !v.ReadOnly && v.Why == ""
	if name := policyFormSource(v.Name, v.CloneFrom); name != "" {
		if !v.IsNew {
			name = v.shownFilterName()
			v.FilterName = name
		}
		v.Block = configmap.FilterDeclarationText(name, v.Header, v.Body)
	}
	return v, nil
}

// fillPolicyFormBody shows the code the file carries and what the pending draft
// already stages for it. A name the files do not declare comes back as
// errAdaptivePolicyMissing, so the page answers 404 rather than offering a save the
// updater would refuse.
func fillPolicyFormBody(v *adaptivePolicyFormView, source adaptiveConfig, name string) error {
	policy, found, problem := adaptivePolicyIn(source, name)
	switch {
	case problem != "":
		v.Why = problem
	case !found:
		change, staged := v.staged[name]
		if v.IsNew || !staged || change.Kind != configmap.ChangeCreate || change.Body == nil {
			return errAdaptivePolicyMissing
		}
		v.Body, v.File = *change.Body, change.File
		clonedFrom, _, _ := adaptivePolicyIn(source, change.CloneFrom)
		v.Header = clonedFrom.Header
	default:
		v.Body, v.File, v.Header = policy.Text, policy.Span.File, policy.Header
	}
	if change, staged := v.staged[name]; staged {
		v.PendingRemoval = change.Kind == configmap.ChangeDelete
		if change.Kind == configmap.ChangeUpdate && change.Body != nil {
			v.Body = *change.Body
		}
	}
	return nil
}

// adaptivePolicyChangeFromForm reads the posted fields into the change to stage.
// unchanged is true when an edit posts the body the form showed.
func adaptivePolicyChangeFromForm(r *http.Request, v *adaptivePolicyFormView) (change configmap.PolicyDraft, unchanged, valid bool) {
	shownBody := v.Body
	if v.IsNew {
		v.Body = configmap.TrimFilterBody(normalizePolicyEditorText(r.FormValue("body")))
		v.Name = strings.TrimSpace(r.FormValue("name"))
		if problem := newFilterNameProblem(v); problem != "" {
			v.Errs["name"] = problem
		}
		if problem := filterTargetFileProblem(v); problem != "" {
			v.Errs["file"] = problem
		}
		v.Block = configmap.FilterDeclarationText(v.Name, v.Header, v.Body)
	} else {
		if !readFilterEditorBlock(r, v) {
			return change, false, false
		}
	}
	if v.Body == "" {
		v.Errs["body"] = "A filter needs at least one statement."
	}
	if len(v.Errs) != 0 {
		return change, false, false
	}
	if !v.IsNew && v.FilterName == v.shownFilterName() && v.Body == normalizePolicyEditorText(shownBody) {
		return change, true, true
	}
	body := v.Body
	change = configmap.PolicyDraft{Name: v.Name, Kind: configmap.ChangeUpdate, Body: &body}
	if v.IsNew {
		change.Kind, change.File, change.CloneFrom = configmap.ChangeCreate, v.File, v.CloneFrom
	} else {
		change = updateAdaptivePolicyBody(v, body, v.FilterName)
		change.KeepBodyPadding = change.Kind == configmap.ChangeUpdate && (v.staged[v.Name].KeepBodyPadding || body == normalizePolicyEditorText(shownBody))
	}
	return change, false, true
}

func policyFormSource(name, clone string) string {
	if clone != "" {
		return clone
	}
	return name
}

func (v adaptivePolicyFormView) shownFilterName() string {
	if name := v.staged[v.Name].SetName; name != "" {
		return name
	}
	return v.Name
}

func filterRenameProblem(name string) string {
	if !birdc.SymbolName(name) {
		return "Use letters, digits and underscores. The name cannot start with a digit."
	}
	return store.ControlKeywordError(name)
}

func readFilterEditorBlock(r *http.Request, v *adaptivePolicyFormView) bool {
	v.Block = normalizePolicyEditorText(r.PostFormValue("block"))
	text := strings.TrimSpace(v.Block)
	tokens, _ := birdcfg.LexConfigText("filter block", text)
	open := slices.IndexFunc(tokens, func(t birdcfg.Token) bool { return t.Text == "{" })
	if len(tokens) < 5 || tokens[0].Text != "filter" || open < 2 || !keepsFilterHeader(text, tokens, open, v.Header) ||
		!strings.HasSuffix(text, "}") {
		v.Errs["body"] = "Keep the declaration and outer braces; change the name or statements inside."
		return false
	}
	name := tokens[1].Text
	if name != v.shownFilterName() {
		if problem := filterRenameProblem(name); problem != "" {
			v.Errs["body"] = problem
			return false
		}
	}
	v.FilterName = name
	v.Body = configmap.TrimFilterBody(text[tokens[open].Span.End.Offset : len(text)-1])
	return true
}

// Only the name and body are written back, so any other edit, comments included,
// would be dropped silently. The source is compared because tokens omit comments.
func keepsFilterHeader(text string, tokens []birdcfg.Token, open int, header configmap.FilterHeader) bool {
	beforeName := text[tokens[0].Span.End.Offset:tokens[1].Span.Start.Offset]
	afterName := text[tokens[1].Span.End.Offset:tokens[open].Span.Start.Offset]
	return tokens[0].Span.Start.Offset == 0 &&
		strings.TrimSpace(beforeName) == strings.TrimSpace(header.BeforeName) &&
		strings.TrimSpace(afterName) == strings.TrimSpace(header.AfterName)
}

func readPolicyEditorBlock(r *http.Request, emptyBlock string, block, body *string, errs map[string]string) bool {
	*block = normalizePolicyEditorText(r.PostFormValue("block"))
	head := strings.TrimSuffix(normalizePolicyEditorText(emptyBlock), "\n}")
	rest, hasHead := strings.CutPrefix(strings.TrimSpace(*block), head)
	inner, hasTail := strings.CutSuffix(rest, "}")
	if !hasHead || !hasTail {
		errs["body"] = "Keep the declaration and outer braces as shown; edit the statements inside them."
		return false
	}
	*body = configmap.TrimFilterBody(inner)
	return true
}

func normalizePolicyEditorText(text string) string {
	return strings.ReplaceAll(text, "\r\n", "\n")
}

// newFilterNameProblem checks what the updater does not: the shape of the name, the
// words BIRD's command line takes, and a name the draft already changes. Names the
// files declare are the updater's to refuse.
func newFilterNameProblem(v *adaptivePolicyFormView) string {
	switch {
	case v.Name == "":
		return "A policy needs a name."
	case !birdc.SymbolName(v.Name):
		return "A name is letters, digits and underscores, and does not start with a digit."
	}
	if _, staged := v.staged[v.Name]; staged {
		return "A pending draft already changes a filter with this name."
	}
	return store.ControlKeywordError(v.Name)
}

func filterTargetFileProblem(v *adaptivePolicyFormView) string {
	for _, file := range v.Files {
		if file.Path == v.File {
			return ""
		}
	}
	return "Choose a file of this config."
}

// adaptivePolicyFiles lists the files a new filter can go into, entry file first,
// with config-relative labels. A file BIRD reads more than once is left out, because
// a block added there would be declared once per use. Path stays the parser's own, because that is what
// the updater matches against the config it rewrites.
//
// The preselected file holds the config's first BGP block: a filter belongs in
// front of the channels that name it, and the functions it calls are normally
// read before the peers. A body that calls something declared later is refused by
// the save's bird -p check, so the operator can pick another file then.
func adaptivePolicyFiles(source adaptiveConfig) ([]adaptivePolicyFile, string) {
	uses := birdcfg.IncludeUseCounts(source.parsed.Files)
	repeated := make(map[string]bool)
	for file, count := range uses {
		if file.Source != nil && count > 1 {
			repeated[file.Source.Path] = true
		}
	}
	files := slices.DeleteFunc(adaptiveConfigFiles(source), func(file adaptivePolicyFile) bool { return repeated[file.Path] })
	entry := ""
	if len(files) > 0 {
		entry = files[0].Path
	}
	if peerFile := adaptiveFirstBGPFile(source.parsed); peerFile != "" && !repeated[peerFile] {
		entry = peerFile
	}
	return files, entry
}

// adaptiveConfigFiles labels every file of the config, entry file first.
func adaptiveConfigFiles(source adaptiveConfig) []adaptivePolicyFile {
	root := ""
	if source.parsed.Root != nil && source.parsed.Root.Source != nil {
		root = filepath.Dir(source.parsed.Root.Source.Path)
	}
	files := make([]adaptivePolicyFile, 0, len(source.parsed.Files))
	for at, file := range source.parsed.Files {
		if file.Source == nil {
			continue
		}
		label := file.Source.Path
		if root != "" {
			// A layout filepath cannot relate keeps the absolute path; the value
			// posted stays the same either way.
			if relative, err := filepath.Rel(root, file.Source.Path); err == nil {
				label = relative
			}
		}
		if at == 0 {
			label += " (entry file)"
		}
		files = append(files, adaptivePolicyFile{Path: file.Source.Path, Label: label})
	}
	return files
}

// adaptiveFirstBGPFile names the file of the first protocol bgp or template bgp
// block in read order, so a new filter defaults to where it can be named.
func adaptiveFirstBGPFile(parsed *birdcfg.ParsedConfig) string {
	for _, file := range parsed.Files {
		if file.Source == nil {
			continue
		}
		for _, node := range file.Nodes {
			if node.Kind != birdcfg.NodeProtocol && node.Kind != birdcfg.NodeTemplate {
				continue
			}
			if len(node.Head) >= 2 && node.Head[1].Text == "bgp" {
				return file.Source.Path
			}
		}
	}
	return ""
}

// adaptivePolicyIn finds one filter in the projection. A name the config declares
// twice returns the reason no draft can address it, so the page says it before the
// updater does.
func adaptivePolicyIn(source adaptiveConfig, name string) (policy configmap.Policy, found bool, problem string) {
	count := 0
	for _, candidate := range configmap.ProjectConfig(source.parsed).Policies {
		if candidate.Name == name {
			policy = candidate
			count++
		}
	}
	switch count {
	case 1:
		return policy, true, ""
	case 0:
		return configmap.Policy{}, false, ""
	}
	return configmap.Policy{}, false, adaptivePolicyDuplicateProblem(name)
}

// adaptivePolicyDuplicateProblem is the one reason a filter block cannot be
// addressed by name, shared by the list and the form so both say the same.
func adaptivePolicyDuplicateProblem(name string) string {
	return "The config declares " + name + " more than once, so no draft can address it."
}

func stagedPolicies(pending configmap.Draft) map[string]configmap.PolicyDraft {
	staged := make(map[string]configmap.PolicyDraft, len(pending.Policies))
	for _, change := range pending.Policies {
		staged[change.Name] = change
	}
	return staged
}

func mergePolicyDraft(pending configmap.Draft, change configmap.PolicyDraft) configmap.Draft {
	merged := pending
	merged.Policies = mergeNamedDraft(pending.Policies, change,
		func(policy configmap.PolicyDraft) string { return policy.Name },
		func(_, change configmap.PolicyDraft) configmap.PolicyDraft { return change })
	return merged
}

// adaptivePolicyAudit says filter, the word the config files use; the native model
// calls the same block a policy, and this action never touches that model.
func adaptivePolicyAudit(revision int64, change configmap.PolicyDraft) string {
	message := fmt.Sprintf("saved pending config draft revision %d: filter %s", revision, change.Name)
	switch change.Kind {
	case configmap.ChangeDelete:
		return message + " removed"
	case configmap.ChangeCreate:
		return message + " created"
	}
	if change.SetName != "" {
		return message + " renamed to " + change.SetName
	}
	return message + " updated"
}
