package web

import (
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

func (s *Server) peerEditChainPage(saved *birdcfg.ParsedConfig, pending configmap.Draft, file, name, localAS string) peerChainPage {
	catalog, order := s.peerChainCatalog(saved, pending)
	return peerChainPage{
		reader: peerChainReader{catalog: catalog, localAS: localAS, file: file,
			prefixSets: prefixSetsBefore(catalog.PrefixSets, order, order.peerPosition(file, name))},
		parsed: saved,
	}
}

func (o *readOrder) peerPosition(file, name string) int {
	candidate := o.effective[file]
	if candidate == nil {
		return -1
	}
	projection := configmap.ProjectConfig(&birdcfg.ParsedConfig{Files: []*birdcfg.File{candidate}})
	if peer, found, _ := adaptiveProjectedPeer(projection, name); found {
		if at, ok := o.at(peer.Span); ok {
			return at
		}
	}
	return -1
}

func prefixSetsBefore(sets []bgpTemplatePrefixSet, order *readOrder, target int) map[string]bool {
	names := make(map[string]bool)
	for _, set := range sets {
		if order.before(set.span, target) {
			names[set.Name] = true
		}
	}
	return names
}

type peerCreateChainTargets map[string]map[string]bool

func (t peerCreateChainTargets) forTemplate(name string) map[string]bool {
	if sets := t[name]; sets != nil {
		return sets
	}
	return map[string]bool{}
}

func (v *adaptivePeerNewView) loadPeerCreateChainCatalog(s *Server, saved *birdcfg.ParsedConfig, pending configmap.Draft) {
	catalog, order := s.peerChainCatalog(saved, pending)
	v.chains.catalog = catalog
	byTemplate := make(peerCreateChainTargets, len(v.Templates)+1)
	byTemplate[""] = prefixSetsBefore(catalog.PrefixSets, order, order.fileEnd[saved.Files[0].Source.Path])
	for _, template := range v.templateSessions {
		if _, seen := byTemplate[template.Name]; seen {
			byTemplate[template.Name] = nil
			continue
		}
		byTemplate[template.Name] = prefixSetsBefore(catalog.PrefixSets, order, order.fileEnd[template.Span.File])
	}
	v.chainTargets = byTemplate
}

func (v adaptivePeerNewView) peerCreatePrefixSetChoices(family string) []builderChoiceView {
	var choices []builderChoiceView
	for _, set := range v.chains.catalog.prefixSetsFor(family) {
		visible := v.peerCreatePrefixSetVisibility(set.Name)
		if visible != "," {
			choices = append(choices, builderChoiceView{Value: set.Name, Label: set.Name, VisibleIn: visible,
				Hidden: !v.chainTargets[v.Template][set.Name]})
		}
	}
	return choices
}

func (v adaptivePeerNewView) peerCreatePrefixSetVisibility(name string) string {
	var visible strings.Builder
	visible.WriteByte(',')
	if v.chainTargets[""][name] {
		visible.WriteString("0,")
	}
	for i, template := range v.Templates {
		if v.chainTargets[template][name] {
			visible.WriteString(strconv.Itoa(i+1) + ",")
		}
	}
	return visible.String()
}
