package web

import (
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
	includes  map[string][][]string
	position  map[readOrderKey]int
	open      map[string]bool
}

// newReadOrder takes include targets from the saved config, which still has them
// resolved; a candidate's include nodes keep only the directive.
func newReadOrder(saved *birdcfg.ParsedConfig, effective []*birdcfg.File) *readOrder {
	order := &readOrder{
		effective: make(map[string]*birdcfg.File, len(effective)),
		includes:  make(map[string][][]string, len(saved.Files)),
		position:  make(map[readOrderKey]int),
		open:      make(map[string]bool),
	}
	for _, file := range effective {
		order.effective[file.Source.Path] = file
	}
	for _, file := range saved.Files {
		order.includes[file.Source.Path] = includeTargets(file.Nodes, nil)
	}
	if len(effective) > 0 {
		order.visit(effective[0].Source.Path)
	}
	return order
}

func includeTargets(nodes []*birdcfg.Node, found [][]string) [][]string {
	for _, node := range nodes {
		if node.Kind == birdcfg.NodeInclude {
			paths := make([]string, 0, len(node.Include))
			for _, target := range node.Include {
				paths = append(paths, target.Source.Path)
			}
			found = append(found, paths)
			continue
		}
		found = includeTargets(node.Body, found)
	}
	return found
}

func (o *readOrder) visit(path string) {
	file := o.effective[path]
	if file == nil || o.open[path] {
		return
	}
	o.open[path] = true
	defer delete(o.open, path)
	nextInclude := 0
	var walk func(nodes []*birdcfg.Node, topLevel bool)
	walk = func(nodes []*birdcfg.Node, topLevel bool) {
		for _, node := range nodes {
			switch {
			case node.Kind == birdcfg.NodeInclude:
				if nextInclude < len(o.includes[path]) {
					for _, target := range o.includes[path][nextInclude] {
						o.visit(target)
					}
				}
				nextInclude++
			case topLevel:
				o.position[readOrderKey{path, node.Span.Start.Offset}] = len(o.position)
				fallthrough
			default:
				walk(node.Body, false)
			}
		}
	}
	walk(file.Nodes, true)
}

func (o *readOrder) at(span birdcfg.Span) (int, bool) {
	at, ok := o.position[readOrderKey{span.File, span.Start.Offset}]
	return at, ok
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
	order := newReadOrder(builder.saved, candidate.parsed.Files)
	projection := configmap.ProjectConfig(&birdcfg.ParsedConfig{Files: candidate.parsed.Files})
	var probeAt int
	var placed bool
	for _, template := range projection.PeerTemplates {
		if template.Name == bgpTemplateProbeName {
			probeAt, placed = order.at(template.Span)
		}
	}
	if !placed {
		return nil, false
	}
	names := make(map[string]bool)
	note := func(name string, span birdcfg.Span) {
		if at, ok := order.at(span); ok && at < probeAt {
			names[name] = true
		}
	}
	for _, function := range projection.Functions {
		note(function.Name, function.Span)
	}
	for _, policy := range projection.Policies {
		note(policy.Name, policy.Span)
	}
	for _, community := range projection.Communities {
		note(community.Name, community.Span)
	}
	return names, true
}
