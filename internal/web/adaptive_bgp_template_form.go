package web

import (
	"context"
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

	Head string

	Body      string
	Clone     string
	Parent    string
	File      string
	Files     []adaptivePolicyFile
	DraftView string
	Err       string

	// Builder is set for a blank new template only; edit and clone keep the raw block.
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
	v := adaptiveBGPTemplateView{Active: "peers/templates", ReadOnly: s.readOnly, IsNew: name == "", Name: name, Clone: clone}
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
	return fillAdaptiveBGPTemplateView(v, source.parsed, name, held.Pending.BGPTemplates)
}

func fillAdaptiveBGPTemplateView(v adaptiveBGPTemplateView, parsed *birdcfg.ParsedConfig, name string, pending []configmap.BGPTemplateDraft) (adaptiveBGPTemplateView, bool) {
	projection := configmap.ProjectConfig(parsed)
	for _, template := range projection.PeerTemplates {
		if template.Name != name {
			continue
		}
		src, node, ok := adaptiveBGPTemplateSource(parsed, template.Span)
		if !ok {
			return v, false
		}
		body, ok := configmap.BGPTemplateBody(src, node)
		if !ok {
			return v, false
		}
		for _, draft := range pending {
			if draft.Name == name && draft.Kind == configmap.ChangeUpdate {
				body = draft.Body
			}
		}
		v.File = template.Span.File
		v.Parent = template.Template
		v.Body = birdconf.MaskPasswords(body)
		if v.IsNew {
			v.Body = configmap.BGPTemplateCloneBody(body)
		} else if head, ok := configmap.BGPTemplateHead(src, node); ok {
			v.Head = head
		}
		return v, true
	}
	return v, false
}

func adaptiveBGPTemplateSource(parsed *birdcfg.ParsedConfig, span birdcfg.Span) (string, *birdcfg.Node, bool) {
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
	change := configmap.BGPTemplateDraft{Name: v.Name, Kind: configmap.ChangeUpdate}
	if v.IsNew {
		v.Name = strings.TrimSpace(r.PostFormValue("name"))
		v.chooseDestination(r)
		s.loadBuilderCatalog(&v, v.File)
		change.Name, change.File, change.Kind = v.Name, v.File, configmap.ChangeCreate
		change.Parent = v.Parent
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
		if !v.IsNew && v.Err == "" && change.Body == v.Body {
			s.flashRedirect(w, r, adaptiveBGPTemplatesPath, "No template changes to stage.", false)
			return
		}
		if v.Builder != nil && v.Builder.State.RawEdited {
			v.Body = birdconf.MaskPasswords(r.PostFormValue("body"))
		} else {
			v.Body = birdconf.MaskPasswords(change.Body)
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
	v.Builder.State = parseBGPTemplateBuilder(r.PostForm)
	if v.Builder.State.Mode == builderModeSource {
		return posted, true
	}
	body, problems := v.Builder.State.body(v.Builder.Catalog, v.File)
	if len(problems) != 0 {
		v.Builder.Errs = problems.byField()
		v.Body = birdconf.MaskPasswords(posted)
		v.Err = "Fix the marked fields, or switch to BIRD block."
		return "", false
	}
	return body, true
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

// bgpTemplateCheckRefusal is empty when the candidate passed or no checker exists.
func (s *Server) bgpTemplateCheckRefusal(ctx context.Context, staged adaptiveStagedChange) string {
	masked := birdconf.MaskPasswords(staged.candidate.parsed.Logical)
	if res := birdconf.Check(ctx, s.birdBinary, masked); !res.OK && res.Skipped == "" {
		return "BIRD rejected the config: " + res.Output
	}
	return ""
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
	if refusal := s.bgpTemplateCheckRefusal(r.Context(), staged); refusal != "" {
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
