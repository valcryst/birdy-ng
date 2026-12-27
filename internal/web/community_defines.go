package web

import (
	"slices"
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
			if attribute, value := communityDefine(node, numbers); attribute != "" {
				communities = append(communities, bgpTemplateCommunity{
					Name: node.Head[1].Text, Attribute: attribute, Value: value, span: node.Span,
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

// communityDefine reads what the projection does not: extended communities, and pairs or
// triples in which a define stands for a number.
func communityDefine(node *birdcfg.Node, numbers map[string]bool) (attribute, value string) {
	if node.Kind != birdcfg.NodeDefine || len(node.Head) != 8 && len(node.Head) != 10 || node.Head[2].Text != "=" {
		return "", ""
	}
	tuple := node.Head[3:]
	if tuple[0].Text != "(" || tuple[len(tuple)-1].Text != ")" {
		return "", ""
	}
	var fields []string
	symbolic := false
	for i, token := range tuple[1 : len(tuple)-1] {
		if i%2 == 1 {
			if token.Text != "," {
				return "", ""
			}
			continue
		}
		if i == 0 && len(tuple) == 7 && slices.Contains([]string{"rt", "ro", "generic"}, token.Text) {
			attribute = communityExtendedAttribute
		} else if token.Kind != birdcfg.TokenNumber {
			if !numbers[token.Text] {
				return "", ""
			}
			symbolic = true
		}
		fields = append(fields, token.Text)
	}
	value = "(" + strings.Join(fields, ", ") + ")"
	if attribute == "" && symbolic {
		attribute = communityAttributeOf(value)
	}
	return attribute, value
}
