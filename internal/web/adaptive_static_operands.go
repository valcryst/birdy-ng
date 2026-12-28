package web

import (
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

func (v staticBlockBuilder) OperandLists() chainRulesView {
	lists := v.operands
	for _, choices := range [][]builderChoiceView{lists.Communities, lists.Operands} {
		for i := range choices {
			choices[i].Hidden = choices[i].VisibleIn != "" && !v.visibleInFile(choices[i])
		}
	}
	return lists
}

func (v staticBlockBuilder) visibleInFile(choice builderChoiceView) bool {
	for at, file := range v.Files {
		if file.Path == v.File {
			return strings.Contains(choice.VisibleIn, ","+strconv.Itoa(at)+",")
		}
	}
	return false
}

// staticOperandLists offers the names BIRD has read before the block at the given span.
// A new block has no place yet, so its names follow the destination file.
func staticOperandLists(parsed *birdcfg.ParsedConfig, files []adaptivePolicyFile, block birdcfg.Span) chainRulesView {
	catalog, order := newBGPTemplateCatalog(parsed.Files), newReadOrder(parsed.Files)
	reader := peerChainReader{catalog: catalog}
	if at, ok := order.at(block); ok {
		reader.symbols = catalog.chainSymbolsBefore(order, at)
	}
	lists := chainRulesView{
		Prefix:      staticActionsPrefix,
		Communities: reader.visible(reader.communityChoices()),
		Operands:    reader.visible(reader.operandChoices("")),
	}
	for at, file := range files {
		names := catalog.chainSymbolsBefore(order, order.fileEnd[file.Path])
		for _, choices := range [][]builderChoiceView{lists.Communities, lists.Operands} {
			for i := range choices {
				if choices[i].VisibleIn == "" {
					choices[i].VisibleIn = ","
				}
				if names[choices[i].Value] {
					choices[i].VisibleIn += strconv.Itoa(at) + ","
				}
			}
		}
	}
	return lists
}
