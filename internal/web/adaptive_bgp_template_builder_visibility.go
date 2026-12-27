package web

import (
	"maps"
	"slices"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

const bgpTemplateProbeName = "birdy_template_probe"

const bgpTemplateStalePending = "The staged changes could not be applied here, so the lists show the saved config."

type readOrderKey struct {
	file   string
	offset int
}

// readOrder numbers top-level statements in the order BIRD reads them. The file list
// alone cannot show that: an include is read where it stands, not after its file.
type readOrder struct {
	effective map[string]*birdcfg.File
	position  map[readOrderKey]int
	fileEnd   map[string]int
	open      map[string]bool
}

func newReadOrder(effective []*birdcfg.File) *readOrder {
	order := &readOrder{
		effective: make(map[string]*birdcfg.File, len(effective)),
		position:  make(map[readOrderKey]int),
		fileEnd:   make(map[string]int, len(effective)),
		open:      make(map[string]bool),
	}
	for _, file := range effective {
		order.effective[file.Source.Path] = file
	}
	if len(effective) > 0 {
		order.visit(effective[0].Source.Path)
	}
	return order
}

func (o *readOrder) visit(path string) {
	file := o.effective[path]
	// Only the first use counts, and walking every use can explode on nested reuse.
	_, done := o.fileEnd[path]
	if file == nil || o.open[path] || done {
		return
	}
	o.open[path] = true
	defer delete(o.open, path)
	var walk func(nodes []*birdcfg.Node, topLevel bool)
	walk = func(nodes []*birdcfg.Node, topLevel bool) {
		for _, node := range nodes {
			switch {
			case node.Kind == birdcfg.NodeInclude:
				for _, target := range node.Include {
					o.visit(target.Source.Path)
				}
			case topLevel:
				o.position[readOrderKey{path, node.Span.Start.Offset}] = len(o.position)
				fallthrough
			default:
				walk(node.Body, false)
			}
		}
	}
	walk(file.Nodes, true)
	o.fileEnd[path] = len(o.position)
}

func (o *readOrder) at(span birdcfg.Span) (int, bool) {
	at, ok := o.position[readOrderKey{span.File, span.Start.Offset}]
	return at, ok
}

func (o *readOrder) before(span birdcfg.Span, target int) bool {
	at, ok := o.at(span)
	return ok && at < target
}

// loadBuilderCatalog fills the pickers from the saved config with the staged draft
// applied, so a pending create is offered and a pending removal is not. scope names
// the one destination to place the template in; empty places it in every file.
func (s *Server) loadBuilderCatalog(v *adaptiveBGPTemplateView, scope string) {
	builder := v.Builder
	if builder == nil {
		return
	}
	files := builder.saved.Files
	if candidate, blockers, err := s.adaptiveEdits(builder.saved, builder.pending); err != nil || len(blockers) != 0 {
		builder.Notice = bgpTemplateStalePending
	} else {
		files = candidate.parsed.Files
	}
	builder.Catalog = newBGPTemplateCatalog(files)
	builder.Catalog.declaredBefore = make(map[string]map[string]bool, len(v.Files))
	if !v.IsNew {
		if names, ok := namesBeforeTemplate(files, v.Name); ok {
			builder.Catalog.declaredBefore[v.File] = names
		}
		builder.Edit = readBGPTemplateEdit(v.Body, builder.Catalog, v.File)
		if builder.Edit == nil {
			builder.State.Mode = builderModeSource
			builder.State.RawEdited = true
			builder.Notice = "The template statements could not be loaded."
		} else {
			builder.State = builder.Edit.base
		}
		return
	}
	for _, file := range v.Files {
		if scope != "" && file.Path != scope {
			continue
		}
		if names, ok := s.declaredBeforeTemplate(builder, file.Path); ok {
			builder.Catalog.declaredBefore[file.Path] = names
		}
	}
}

// declaredBeforeTemplate places a probe template where the updater would write one
// and reads which objects stand above it, so the answer follows the updater's own
// placement rule.
func (s *Server) declaredBeforeTemplate(builder *bgpTemplateBuilderView, file string) (map[string]bool, bool) {
	draft := builder.pending
	draft.BGPTemplates = append(append([]configmap.BGPTemplateDraft(nil), draft.BGPTemplates...),
		configmap.BGPTemplateDraft{Name: bgpTemplateProbeName, File: file, Kind: configmap.ChangeCreate})
	candidate, blockers, err := s.adaptiveEdits(builder.saved, draft)
	if err != nil || len(blockers) != 0 {
		return nil, false
	}
	return namesBeforeTemplate(candidate.parsed.Files, bgpTemplateProbeName)
}

func namesBeforeTemplate(files []*birdcfg.File, name string) (map[string]bool, bool) {
	order := newReadOrder(files)
	projection := configmap.ProjectConfig(&birdcfg.ParsedConfig{Files: files})
	for _, template := range projection.PeerTemplates {
		if template.Name == name {
			if at, ok := order.at(template.Span); ok {
				names := declaredBeforePosition(projection, order, at)
				for _, define := range numericASNDefines(files, configmap.ConfigDeclarationCounts(files)) {
					if order.before(define.span, at) {
						names[define.Name] = true
					}
				}
				for _, table := range declaredTables(files) {
					if order.before(table.Span, at) {
						names[table.Name] = true
					}
				}
				return names, true
			}
		}
	}
	return nil, false
}

func declaredBeforePosition(projection *configmap.Projection, order *readOrder, target int) map[string]bool {
	names := make(map[string]bool)
	note := func(name string, span birdcfg.Span) {
		if order.before(span, target) {
			names[name] = true
		}
	}
	for _, function := range projection.Functions {
		note(function.Name, function.Span)
	}
	for _, policy := range projection.Policies {
		note(policy.Name, policy.Span)
	}
	files := slices.Collect(maps.Values(order.effective))
	for _, community := range communityDefines(files, projection) {
		note(community.Name, community.span)
	}
	for _, define := range operandDefines(files) {
		note(define.Name, define.span)
	}
	for _, set := range projection.PrefixSets {
		note(set.Name, set.Span)
	}
	for _, set := range projection.ASSets {
		note(set.Name, set.Span)
	}
	return names
}
