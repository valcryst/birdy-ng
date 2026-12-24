package configmap

import (
	"slices"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

const reasonPeerIncludeRestates = "an include in this block or its template may restate this setting, which birdy does not read"

// refuseLaterInclude keeps an in-place change from being undone by an include BIRD
// reads behind the statement. A statement added at the block's end needs no guard.
func (p *peerUpdate) refuseLaterInclude(statement *birdcfg.Node, field string, restates func(*birdcfg.Node) bool) bool {
	later := p.ref.node.Body[slices.Index(p.ref.node.Body, statement)+1:]
	restated := includesRestate(later, restates, make(map[*birdcfg.File]bool))
	if restated {
		p.builder.block(p.object, field, reasonPeerIncludeRestates, statement.Span)
	}
	return restated
}

// refuseAnyInclude guards a removal: an include anywhere in the block or its
// template chain may still state what the draft takes out.
func (p *peerUpdate) refuseAnyInclude(field string, restates func(*birdcfg.Node) bool) bool {
	chain := []*birdcfg.Node{p.ref.node}
	refs := p.builder.index.blocks(declaration{kind: declareTemplate, proto: "bgp", name: p.template})
	if p.template != "" && len(refs) == 1 {
		chain = append(chain, p.builder.templateChainNodes(refs[0].node)...)
	}
	seen := make(map[*birdcfg.File]bool)
	for _, node := range chain {
		if includesRestate(node.Body, restates, seen) {
			p.builder.block(p.object, field, reasonPeerIncludeRestates, node.Span)
			return true
		}
	}
	return false
}

// refuseIncludedChannel looks at the block's own includes only: BIRD lets a block
// override its template's channel but rejects a second declaration of its own.
func (p *peerUpdate) refuseIncludedChannel(family string) bool {
	stated := func(node *birdcfg.Node) bool { return isChannelStatement(node, family) }
	declared := includesRestate(p.ref.node.Body, stated, make(map[*birdcfg.File]bool))
	if declared {
		p.builder.block(p.object, "channel "+family, reasonPeerIncludeRestates, p.ref.node.Span)
	}
	return declared
}

// includesRestate follows includes only at the level of the given statements: the
// same words inside a nested block, such as a channel, set something else. An
// include that could not be resolved is a diagnostic, which refuses the whole
// draft earlier, so an empty one here is a wildcard BIRD reads nothing from.
func includesRestate(nodes []*birdcfg.Node, restates func(*birdcfg.Node) bool, seen map[*birdcfg.File]bool) bool {
	for _, node := range nodes {
		for _, file := range node.Include {
			if seen[file] {
				continue
			}
			seen[file] = true
			if slices.ContainsFunc(file.Nodes, restates) || includesRestate(file.Nodes, restates, seen) {
				return true
			}
		}
	}
	return false
}

func statesKey(key []string) func(*birdcfg.Node) bool {
	return func(node *birdcfg.Node) bool { return wordsStartWith(statementWords(node), key) }
}

// BIRD stores "direct" in the field "multihop" writes, and "local IP" in the one
// "source address" writes.
func statesValueOption(option valueOption) func(*birdcfg.Node) bool {
	stated := statesKey(option.key)
	switch option.field {
	case "multihop":
		direct := statesKey([]string{"direct"})
		return func(node *birdcfg.Node) bool { return stated(node) || direct(node) }
	case sourceAddressField:
		return func(node *birdcfg.Node) bool { return stated(node) || len(localAddressTokens(node)) != 0 }
	}
	return stated
}

// A later bare statement or block cannot undo enabling a switch, only a valued
// form such as "passive off" can.
func statesSwitchValue(kind PeerSwitch) func(*birdcfg.Node) bool {
	stated := statesKey(kind.Key())
	return func(node *birdcfg.Node) bool {
		return stated(node) && len(statementTokens(node)) > len(kind.Key())
	}
}
