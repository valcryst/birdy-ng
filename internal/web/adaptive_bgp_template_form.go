package web

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
	birdconf "github.com/valcryst/birdy-ng/internal/render"
)

const adaptiveBGPTemplatesPath = "/peers/templates"
const adaptiveBGPTemplateForm = "adaptive_bgp_template_form.html"

type adaptiveBGPTemplateView struct {
	Active   string
	ReadOnly bool
	IsNew    bool
	Name     string
	SetName  string

	Head         string
	Tail         string
	Code         string
	originalBody string
	savedBody    string
	pendingBody  bool

	Body      string
	Clone     string
	Parent    string
	File      string
	Files     []adaptivePolicyFile
	DraftView string
	Err       string

	Builder *bgpTemplateBuilderView
}

func (s *Server) showAdaptiveBGPTemplateForm(w http.ResponseWriter, r *http.Request) bool {
	adaptive, ok := s.localAdaptiveObjectMode(w, r)
	if !ok || !adaptive {
		return !ok
	}
	v, found := s.adaptiveBGPTemplateFormView(r.PathValue("name"), r.URL.Query().Get("clone"))
	if !found {
		http.NotFound(w, r)
		return true
	}
	s.loadBuilderCatalog(&v, "")
	render(w, s.log, adaptiveBGPTemplateForm, v)
	return true
}

func (s *Server) adaptiveBGPTemplateFormView(name, clone string) (adaptiveBGPTemplateView, bool) {
	v := adaptiveBGPTemplateView{Active: "peers/templates", ReadOnly: s.readOnly, IsNew: name == "", Name: name, SetName: name, Clone: clone}
	source, err := s.readAdaptiveConfig()
	if err != nil {
		v.Err = err.Error()
		return v, true
	}
	held, err := s.readAdaptiveObjectDraft(source)
	if err != nil {
		v.Err = err.Error()
		return v, true
	}
	v.Files, v.File = adaptivePolicyFiles(source)
	v.DraftView = held.Status.ViewToken
	if held.Present {
		v.Err = adaptiveObjectRefusal(&held.Status)
	}
	if name == "" {
		name = clone
	}
	if name == "" {
		v.Builder = newBGPTemplateBuilderView(source.parsed, held.Pending, v.Files, v.File, s.readOnly)
		return v, true
	}
	v, found := fillAdaptiveBGPTemplateView(v, source.parsed, name, held.Pending.BGPTemplates)
	if found && !v.IsNew {
		v.Builder = newBGPTemplateBuilderView(source.parsed, held.Pending, v.Files, v.File, s.readOnly)
	}
	return v, found
}

func fillAdaptiveBGPTemplateView(v adaptiveBGPTemplateView, parsed *birdcfg.ParsedConfig, name string, pending []configmap.BGPTemplateDraft) (adaptiveBGPTemplateView, bool) {
	projection := configmap.ProjectConfig(parsed)
	for _, template := range projection.PeerTemplates {
		if template.Name != name {
			continue
		}
		src, node, ok := adaptiveConfigBlockSource(parsed, template.Span)
		if !ok {
			return v, false
		}
		head, body, tail, ok := configmap.BGPTemplateParts(src, node)
		if !ok {
			return v, false
		}
		v.savedBody = body
		for _, draft := range pending {
			if draft.Name == name && draft.Kind == configmap.ChangeUpdate {
				v.pendingBody = true
				if draft.SetName != nil {
					v.SetName = *draft.SetName
					head = renamedTemplateHead(head, v.SetName)
				}
				restored, err := birdcfg.RestoreConfigSecretMasks(body, configmap.BGPTemplateDraftBody(draft))
				if err != nil {
					v.Err = err.Error()
				} else {
					body = restored
				}
			}
		}
		v.File = template.Span.File
		v.Parent = template.Template
		if !v.IsNew {
			v.originalBody = body
		}
		v.Body = birdconf.MaskPasswords(body)
		if v.IsNew {
			cloneBody, err := configmap.BGPTemplateCloneBody(strings.Trim(body, "\r\n"))
			v.Body = cloneBody
			if err != nil {
				v.Err = err.Error()
			}
		} else {
			v.Head, v.Tail = head, tail
			v.Code = head + v.Body + tail
		}
		return v, true
	}
	return v, false
}

func renamedTemplateHead(head, name string) string {
	tokens, diagnostics := birdcfg.LexConfigText("template head", head)
	if len(diagnostics) != 0 || len(tokens) < 3 {
		return head
	}
	span := tokens[2].Span
	if span.Start.Offset < 0 || span.End.Offset > len(head) || span.End.Offset < span.Start.Offset {
		return head
	}
	return head[:span.Start.Offset] + name + head[span.End.Offset:]
}

// The block editor reads the head and the body from the file bytes rather than from the
// model, so an edit shows what the file holds.
func adaptiveConfigBlockSource(parsed *birdcfg.ParsedConfig, span birdcfg.Span) (string, *birdcfg.Node, bool) {
	for _, file := range parsed.Files {
		if file.Source.Path != span.File {
			continue
		}
		for _, node := range file.Nodes {
			if node.Span == span {
				return file.Source.Text, node, true
			}
		}
	}
	return "", nil, false
}

func (s *Server) saveAdaptiveBGPTemplate(w http.ResponseWriter, r *http.Request, remove bool) {
	if s.readOnly {
		http.Error(w, readOnlyRefusal, http.StatusForbidden)
		return
	}
	finish, shown, ok := s.beginAdaptiveObjectWrite(w, r, "the templates page")
	if !ok {
		return
	}
	defer finish()
	v, found := s.adaptiveBGPTemplateFormView(r.PathValue("name"), r.PostFormValue("clone"))
	if !found {
		http.NotFound(w, r)
		return
	}
	change := configmap.BGPTemplateDraft{Name: v.Name, Kind: configmap.ChangeUpdate, ExactBody: !v.IsNew}
	if v.IsNew {
		v.Name = strings.TrimSpace(r.PostFormValue("name"))
		v.chooseDestination(r)
		change.Name, change.File, change.Kind = v.Name, v.File, configmap.ChangeCreate
		change.Parent = v.Parent
	} else {
		postedName := strings.TrimSpace(r.PostFormValue("name"))
		if postedName == "" {
			postedName = v.SetName
		}
		v.SetName = postedName
		if postedName != v.Name {
			change.SetName = &postedName
		}
	}
	if !remove {
		s.loadBuilderCatalog(&v, "")
	}
	if remove {
		change.Kind = configmap.ChangeDelete
	} else {
		body, ok := v.postedBody(r)
		if !ok {
			render(w, s.log, adaptiveBGPTemplateForm, v)
			return
		}
		change.Body = body
		if !v.IsNew && v.Err == "" && change.Body == v.Body && change.SetName == nil {
			s.flashRedirect(w, r, adaptiveBGPTemplatesPath, "No template changes to stage.", false)
			return
		}
		if v.IsNew && v.Builder != nil && v.Builder.State.RawEdited {
			v.Body = birdconf.MaskPasswords(r.PostFormValue("body"))
		} else {
			v.Body = birdconf.MaskPasswords(change.Body)
		}
		v.Code = v.Head + v.Body + v.Tail
		if !v.IsNew && v.Err == "" {
			v.Err = v.restoreEditSecrets(&change)
		}
	}
	if v.Err == "" && v.IsNew && v.Builder != nil {
		if _, declared := v.Builder.Catalog.prefixSet(change.Name); declared {
			v.Err = "A prefix set already uses this name."
		}
	}
	if v.Err == "" {
		v.Err = s.stageAdaptiveBGPTemplate(r, change, shown)
	}
	if v.Err != "" && !remove {
		render(w, s.log, adaptiveBGPTemplateForm, v)
		return
	}
	if v.Err != "" {
		s.flashRedirect(w, r, adaptiveBGPTemplatesPath, v.Err, true)
		return
	}
	s.flashRedirect(w, r, adaptiveBGPTemplatesPath, "Template change staged. Review it under Changes.", false)
}

// chooseDestination takes the posted file and falls back to the default the page
// offered, so preview and save write to the same file.
func (v *adaptiveBGPTemplateView) chooseDestination(r *http.Request) {
	if file := r.PostFormValue("file"); file != "" {
		v.File = file
	}
	if v.Builder != nil {
		v.Builder.File = v.File
	}
}

// postedBody returns the BIRD block as typed, or what the builder generates. A
// refusal leaves its fields on the view so the page shows them back as entered.
func (v *adaptiveBGPTemplateView) postedBody(r *http.Request) (string, bool) {
	posted := strings.ReplaceAll(r.PostFormValue("body"), "\r\n", "\n")
	if v.Builder == nil {
		return posted, true
	}
	base := v.Builder.State
	v.Builder.State = parseBGPTemplateBuilder(r.PostForm)
	if v.Builder.State.Mode == builderModeSource {
		base.Mode, base.RawEdited = v.Builder.State.Mode, true
		v.Builder.State = base
		if v.IsNew {
			return posted, true
		}
		if !r.PostForm.Has("block") {
			v.Err = "Reload the page and submit the complete BIRD template block."
			return "", false
		}
		return v.postedTemplateBlock(r)
	}
	var body string
	var problems builderProblems
	if v.IsNew {
		body, problems = v.Builder.State.body(v.Builder.Catalog, v.File)
	} else if v.Builder.Edit != nil {
		problems = v.Builder.Edit.lockCommentedPolicies(&v.Builder.State)
		var editProblems builderProblems
		body, editProblems = v.Builder.Edit.body(v.Builder.State, v.Builder.Catalog, v.File)
		problems = append(problems, editProblems...)
	} else {
		v.Err = "The template could not be loaded into Builder."
		return "", false
	}
	v.Builder.State.maskEditSources()
	if len(problems) != 0 {
		v.Builder.Errs = problems.byField()
		if v.IsNew {
			v.Body = birdconf.MaskPasswords(posted)
		}
		v.Err = v.Builder.Errs[""]
		if v.Err == "" {
			v.Err = "Fix the marked fields, or switch to BIRD block."
		}
		return "", false
	}
	return body, true
}

func (v *adaptiveBGPTemplateView) postedTemplateBlock(r *http.Request) (string, bool) {
	block := strings.ReplaceAll(r.PostFormValue("block"), "\r\n", "\n")
	if sameTemplateFormText(block, v.Code) {
		return v.Body, true
	}
	v.Code = birdconf.MaskPasswords(block)
	file, diagnostics := birdcfg.ParseFile("template block", block)
	if len(diagnostics) == 0 && len(file.Nodes) == 1 {
		head, body, tail, ok := configmap.BGPTemplateParts(block, file.Nodes[0])
		if ok && sameTemplateFormText(head, v.Head) && sameTemplateFormText(tail, v.Tail) && head+body+tail == block {
			return body, true
		}
	}
	v.Err = "Keep the template declaration and closing brace as shown; edit the statements inside them."
	return "", false
}

func (v adaptiveBGPTemplateView) restoreEditSecrets(change *configmap.BGPTemplateDraft) string {
	if !v.pendingBody {
		return ""
	}
	body, err := birdcfg.RebaseConfigSecretMasks(v.originalBody, v.savedBody, change.Body)
	if err != nil {
		return err.Error()
	}
	change.Body = body
	return ""
}

func (s *Server) stagedBGPTemplateChange(change configmap.BGPTemplateDraft, shown string) (adaptiveStagedChange, adaptiveSaveOutcome, error) {
	return s.stagedConfigChange(configmap.Draft{BGPTemplates: []configmap.BGPTemplateDraft{change}},
		func(pending configmap.Draft) configmap.Draft {
			pending.BGPTemplates = mergeNamedDraft(pending.BGPTemplates, change,
				func(t configmap.BGPTemplateDraft) string { return t.Name },
				func(_, next configmap.BGPTemplateDraft) configmap.BGPTemplateDraft { return next })
			return pending
		}, &shown)
}

func (s *Server) stageAdaptiveBGPTemplate(r *http.Request, change configmap.BGPTemplateDraft, shown string) string {
	staged, outcome, err := s.stagedBGPTemplateChange(change, shown)
	if err != nil {
		s.log.Error("stage BGP template", "error", err)
		return "Could not stage the template change."
	}
	if stagedConfigRefused(outcome) {
		return adaptiveOutcomeText(outcome)
	}
	if refusal := s.adaptiveCandidateCheckRefusal(r.Context(), staged); refusal != "" {
		return refusal
	}
	outcome, err = s.saveStagedConfigChange(r, staged, func(revision int64) string {
		return fmt.Sprintf("saved pending config draft revision %d: template %s", revision, change.Name)
	})
	if err != nil {
		s.log.Error("save BGP template draft", "error", err)
		return "Could not save the template change."
	}
	if outcome.Revision == 0 {
		return adaptiveOutcomeText(outcome)
	}
	return ""
}
