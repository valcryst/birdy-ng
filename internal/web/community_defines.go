package web

import (
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

// communityDefines lists the defines a rule can name as one community. The projection only
// has those written in numbers, because the library edits them; (OWNAS, 1, 4) is as valid.
func communityDefines(files []*birdcfg.File, projection *configmap.Projection) []bgpTemplateCommunity {
	var communities []bgpTemplateCommunity
	for _, community := range projection.Communities {
		if attribute := communityAttributeOf(community.Value.Value); attribute != "" {
			communities = append(communities, bgpTemplateCommunity{
				Name: community.Name, Attribute: attribute, Value: community.Value.Value, span: community.Span,
			})
		}
	}
	numbers := numberDefines(files)
	for _, file := range files {
		for _, node := range file.Nodes {
			if value, ok := symbolicCommunity(node, numbers); ok {
				communities = append(communities, bgpTemplateCommunity{
					Name: node.Head[1].Text, Attribute: communityAttributeOf(value), Value: value, span: node.Span,
				})
			}
		}
	}
	return communities
}

func numberDefines(files []*birdcfg.File) map[string]bool {
	numbers := make(map[string]bool)
	for _, file := range files {
		for _, node := range file.Nodes {
			if node.Kind == birdcfg.NodeDefine && len(node.Head) == 4 && node.Head[3].Kind == birdcfg.TokenNumber {
				numbers[node.Head[1].Text] = true
			}
		}
	}
	return numbers
}

// symbolicCommunity reads a pair or triple in which a define stands for a number. Anything
// else in a field, like the "rt" of an extended community, makes it another type.
func symbolicCommunity(node *birdcfg.Node, numbers map[string]bool) (string, bool) {
	if node.Kind != birdcfg.NodeDefine || len(node.Head) != 8 && len(node.Head) != 10 || node.Head[2].Text != "=" {
		return "", false
	}
	tuple := node.Head[3:]
	if tuple[0].Text != "(" || tuple[len(tuple)-1].Text != ")" {
		return "", false
	}
	var fields []string
	symbolic := false
	for i, token := range tuple[1 : len(tuple)-1] {
		if i%2 == 1 {
			if token.Text != "," {
				return "", false
			}
			continue
		}
		if token.Kind != birdcfg.TokenNumber {
			if !numbers[token.Text] {
				return "", false
			}
			symbolic = true
		}
		fields = append(fields, token.Text)
	}
	return "(" + strings.Join(fields, ", ") + ")", symbolic
}
