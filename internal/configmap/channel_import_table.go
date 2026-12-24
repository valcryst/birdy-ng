package configmap

import "github.com/valcryst/birdy-ng/internal/birdcfg"

const reasonImportTableKept = "BIRD keeps the import table a template switched on, so a later off has no effect"

func projectChannelImportTable(src string, node *birdcfg.Node, channel *Channel) {
	value := channelSwitchValue(src, node, 2)
	takeEffectiveValue(&channel.ImportTable, value, &channel.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
}

// EffectiveImportTable is unsupported where the template chain cannot be resolved.
func (s BGPSession) EffectiveImportTable(family string) ModelValue {
	if s.InheritanceProblem != "" {
		return ModelValue{Origin: OriginUnsupported, Reason: s.InheritanceProblem, Span: s.Span}
	}
	for _, channel := range s.Channels {
		if channel.Family == family {
			return channel.ImportTable
		}
	}
	return ModelValue{}
}

// BIRD sets the Adj-RIB-In bit whenever a template or protocol channel closes with the
// import table on and never clears it, so inheriting differs from other switches.
func inheritImportTable(local, inherited ModelValue, template string) ModelValue {
	unknown := inherited.Origin == OriginUnsupported
	if local.Origin == 0 || local.Value == "on" || (inherited.Value != "on" && !unknown) {
		return inheritValue(local, inherited, template)
	}
	kept := inheritValue(ModelValue{}, inherited, template)
	if !unknown {
		kept.Reason = reasonImportTableKept
	}
	return kept
}
