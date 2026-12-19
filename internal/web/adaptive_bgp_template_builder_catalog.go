package web

import (
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

// bgpTemplateCatalog lists what a chain may reference. declaredBefore holds, per
// destination file, the names BIRD has read by the place the template lands; BIRD
// refuses a symbol used above its declaration.
type bgpTemplateCatalog struct {
	Functions   []bgpTemplateFunction
	Filters     []bgpTemplateFilter
	Communities []bgpTemplateCommunity
	PrefixSets  []bgpTemplatePrefixSet
	ASSets      []bgpTemplateASSymbol
	ASNDefines  []bgpTemplateASSymbol

	declaredBefore map[string]map[string]bool
}

type bgpTemplateFunction struct {
	Name   string
	Marker configmap.FilterChannelMarker
}

type bgpTemplateFilter struct {
	Name   string
	Marker configmap.FilterChannelMarker
}

type bgpTemplateCommunity struct {
	Name      string
	Attribute string
}

type bgpTemplatePrefixSet struct {
	Name   string
	Family string
	span   birdcfg.Span
}

type bgpTemplateASSymbol struct {
	Name string
	span birdcfg.Span
}

const (
	communityAttribute      = "bgp_community"
	communityLargeAttribute = "bgp_large_community"
)

// newBGPTemplateCatalog offers an object only when its name is declared once across
// every kind of symbol. A function also needs no parameters and a bool result: BIRD
// 3.3.4 has no default parameter values, so anything else needs the raw expression.
func newBGPTemplateCatalog(files []*birdcfg.File) bgpTemplateCatalog {
	parsed := &birdcfg.ParsedConfig{Files: files}
	projection := configmap.ProjectConfig(parsed)
	declared := configmap.ConfigDeclarationCounts(files)
	var catalog bgpTemplateCatalog
	functionChannels := configmap.FunctionChannels(parsed)
	for _, function := range projection.Functions {
		if declared[function.Name] == 1 && function.CallableBool() {
			catalog.Functions = append(catalog.Functions, bgpTemplateFunction{Name: function.Name, Marker: functionChannels[function.Name]})
		}
	}
	markers := configmap.FilterChannelMarkers(parsed)
	for _, name := range sortedFilterNames(markers) {
		if declared[name] == 1 {
			catalog.Filters = append(catalog.Filters, bgpTemplateFilter{Name: name, Marker: markers[name]})
		}
	}
	for _, community := range projection.Communities {
		if attribute := communityAttributeOf(community.Value.Value); attribute != "" && declared[community.Name] == 1 {
			catalog.Communities = append(catalog.Communities, bgpTemplateCommunity{Name: community.Name, Attribute: attribute})
		}
	}
	for _, set := range projection.PrefixSets {
		if family := adaptiveProjectedPrefixFamily(set.Entries); family != "" && declared[set.Name] == 1 && builderSymbolPattern.MatchString(set.Name) {
			catalog.PrefixSets = append(catalog.PrefixSets, bgpTemplatePrefixSet{Name: set.Name, Family: family, span: set.Span})
		}
	}
	for _, set := range projection.ASSets {
		if declared[set.Name] == 1 && builderSymbolPattern.MatchString(set.Name) {
			catalog.ASSets = append(catalog.ASSets, bgpTemplateASSymbol{Name: set.Name, span: set.Span})
		}
	}
	catalog.ASNDefines = numericASNDefines(files, declared)
	return catalog
}

func numericASNDefines(files []*birdcfg.File, declared map[string]int) []bgpTemplateASSymbol {
	var defines []bgpTemplateASSymbol
	for _, file := range files {
		for _, node := range file.Nodes {
			if name, ok := numericASNDefine(node); ok && declared[name] == 1 {
				defines = append(defines, bgpTemplateASSymbol{Name: name, span: node.Span})
			}
		}
	}
	return defines
}

func numericASNDefine(node *birdcfg.Node) (string, bool) {
	if node.Kind != birdcfg.NodeDefine || len(node.Head) != 4 || node.Head[2].Text != "=" {
		return "", false
	}
	name, value := node.Head[1].Text, node.Head[3].Text
	return name, builderSymbolPattern.MatchString(name) && builderNumberProblem(value, 1, builderMaxASN, false) == ""
}

func (c bgpTemplateCatalog) prefixSetsFor(family string) []bgpTemplatePrefixSet {
	return slices.DeleteFunc(slices.Clone(c.PrefixSets), func(set bgpTemplatePrefixSet) bool { return set.Family != family })
}

func (c bgpTemplateCatalog) prefixSet(name string) (bgpTemplatePrefixSet, bool) {
	at := slices.IndexFunc(c.PrefixSets, func(set bgpTemplatePrefixSet) bool { return set.Name == name })
	if at < 0 {
		return bgpTemplatePrefixSet{}, false
	}
	return c.PrefixSets[at], true
}

func communityAttributeOf(value string) string {
	switch strings.Count(value, ",") {
	case 1:
		return communityAttribute
	case 2:
		return communityLargeAttribute
	}
	return ""
}

// readableFrom is true for a destination the catalog has no reading order for, so a
// file the probe could not place is left to the BIRD check.
func (c bgpTemplateCatalog) readableFrom(file, name string) bool {
	names, known := c.declaredBefore[file]
	return !known || names[name]
}

func (c bgpTemplateCatalog) chainSymbolReadableFrom(file, name string) bool {
	return c.declaredBefore == nil || c.declaredBefore[file][name]
}

func (c bgpTemplateCatalog) functionsFor(family, direction string) []bgpTemplateFunction {
	return slices.DeleteFunc(slices.Clone(c.Functions), func(function bgpTemplateFunction) bool {
		return !function.Marker.Fits(family, direction)
	})
}

func (c bgpTemplateCatalog) filtersFor(family, direction string) []bgpTemplateFilter {
	return slices.DeleteFunc(slices.Clone(c.Filters), func(filter bgpTemplateFilter) bool {
		return !filter.Marker.Fits(family, direction)
	})
}

func (c bgpTemplateCatalog) function(name string) (bgpTemplateFunction, bool) {
	at := slices.IndexFunc(c.Functions, func(function bgpTemplateFunction) bool { return function.Name == name })
	if at < 0 {
		return bgpTemplateFunction{}, false
	}
	return c.Functions[at], true
}

func (c bgpTemplateCatalog) community(name string) (bgpTemplateCommunity, bool) {
	at := slices.IndexFunc(c.Communities, func(community bgpTemplateCommunity) bool { return community.Name == name })
	if at < 0 {
		return bgpTemplateCommunity{}, false
	}
	return c.Communities[at], true
}
