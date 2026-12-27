package web

import (
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

func (s *Server) peerEditChainPage(saved *birdcfg.ParsedConfig, pending configmap.Draft, file, name, localAS string) peerChainPage {
	catalog, order := s.peerChainCatalog(saved, pending)
	return peerChainPage{
		reader: peerChainReader{catalog: catalog, localAS: localAS, file: file,
			symbols: catalog.chainSymbolsBefore(order, order.peerPosition(file, name))},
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

func (c bgpTemplateCatalog) chainSymbolsBefore(order *readOrder, target int) map[string]bool {
	names := make(map[string]bool)
	note := func(name string, span birdcfg.Span) {
		if order.before(span, target) {
			names[name] = true
		}
	}
	for _, function := range slices.Concat(c.Functions, c.Calls) {
		note(function.Name, function.span)
	}
	for _, community := range c.Communities {
		note(community.Name, community.span)
	}
	for _, operand := range c.Operands {
		note(operand.Name, operand.span)
	}
	for _, set := range c.PrefixSets {
		note(set.Name, set.span)
	}
	for _, symbols := range [][]bgpTemplateASSymbol{c.ASSets, c.ASNDefines} {
		for _, symbol := range symbols {
			note(symbol.Name, symbol.span)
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
	byTemplate[""] = catalog.chainSymbolsBefore(order, order.fileEnd[saved.Files[0].Source.Path])
	for _, template := range v.templateSessions {
		if _, seen := byTemplate[template.Name]; seen {
			byTemplate[template.Name] = nil
			continue
		}
		byTemplate[template.Name] = catalog.chainSymbolsBefore(order, order.fileEnd[template.Span.File])
	}
	v.chainTargets = byTemplate
}

func (v adaptivePeerNewView) peerCreatePrefixSetChoices(family string) []builderChoiceView {
	var choices []builderChoiceView
	for _, set := range v.chains.catalog.prefixSetsFor(family) {
		if choice, ok := v.peerCreateSymbolChoice(set.Name); ok {
			choices = append(choices, choice)
		}
	}
	return choices
}

func (v adaptivePeerNewView) peerCreateSymbolChoices(symbols []bgpTemplateASSymbol) []builderChoiceView {
	var choices []builderChoiceView
	for _, symbol := range symbols {
		if choice, ok := v.peerCreateSymbolChoice(symbol.Name); ok {
			choices = append(choices, choice)
		}
	}
	return choices
}

func (v adaptivePeerNewView) peerCreateSymbolChoice(name string) (builderChoiceView, bool) {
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
	return builderChoiceView{Value: name, Label: name, VisibleIn: visible.String(),
		Hidden: !v.chainTargets[v.Template][name]}, visible.Len() > 1
}

// peerCreateChoices places choices built elsewhere, keeping what they say about themselves.
func (v adaptivePeerNewView) peerCreateChoices(choices []builderChoiceView) []builderChoiceView {
	placed := make([]builderChoiceView, 0, len(choices))
	for _, choice := range choices {
		if at, ok := v.peerCreateSymbolChoice(choice.Value); ok {
			choice.VisibleIn, choice.Hidden = at.VisibleIn, at.Hidden
			placed = append(placed, choice)
		}
	}
	return placed
}
