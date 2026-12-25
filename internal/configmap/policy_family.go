package configmap

import "github.com/valcryst/birdy-ng/internal/birdcfg"

// FilterFamilies maps each filter declared once to the address family its own
// ROA check fixes. An empty family leaves the filter assignable to both.
func FilterFamilies(parsed *birdcfg.ParsedConfig) map[string]string {
	return policyFamilies(parsed, declareFilter, (*configIndex).roaPolicyFamily)
}

// FunctionFamilies maps each function declared once to the address family its
// prefix and ROA checks fix. An empty family leaves the function callable from both.
func FunctionFamilies(parsed *birdcfg.ParsedConfig) map[string]string {
	return policyFamilies(parsed, declareFunction, (*configIndex).functionFamily)
}

func policyFamilies(parsed *birdcfg.ParsedConfig, kind declarationKind, familyOf func(*configIndex, *birdcfg.Node) string) map[string]string {
	index, err := newConfigIndex(parsed)
	if err != nil {
		return nil
	}
	families := make(map[string]string)
	for key, refs := range index.decls {
		if key.kind == kind && len(refs) == 1 {
			families[key.name] = familyOf(index, refs[0].node)
		}
	}
	return families
}

// PolicyFamilyFits reports whether a declaration whose own checks fix
// policyFamily can serve a channel of channelFamily. An empty family fits both.
func PolicyFamilyFits(policyFamily, channelFamily string) bool {
	return policyFamily == "" || policyFamily == channelFamily
}

// channelFamily reports whether the word names a unicast channel birdy writes.
func channelFamily(family string) bool {
	return family == "ipv4" || family == "ipv6"
}
