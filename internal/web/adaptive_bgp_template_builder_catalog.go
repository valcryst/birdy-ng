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
	declared := symbolDeclarations(projection)
	var catalog bgpTemplateCatalog
	for _, function := range projection.Functions {
		if declared[function.Name] == 1 && function.CallableBool() {
			catalog.Functions = append(catalog.Functions, bgpTemplateFunction{Name: function.Name, Marker: function.ChannelMarker()})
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
	return catalog
}

func symbolDeclarations(projection *configmap.Projection) map[string]int {
	declared := make(map[string]int)
	for _, function := range projection.Functions {
		declared[function.Name]++
	}
	for _, policy := range projection.Policies {
		declared[policy.Name]++
	}
	for _, community := range projection.Communities {
		declared[community.Name]++
	}
	for _, set := range projection.PrefixSets {
		declared[set.Name]++
	}
	for _, set := range projection.ASSets {
		declared[set.Name]++
	}
	return declared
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
