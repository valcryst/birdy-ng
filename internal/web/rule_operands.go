package web

import (
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

// The kinds name what a field of a rule takes; chain-condition-search.js reads them.
const (
	operandFunction     = "function"
	operandNumber       = "number"
	operandAddress      = "address"
	operandASSet        = "as-set"
	operandCommunitySet = "community-set"
)

const operandValueLength = 48

// ruleOperand is a name the config declares and an action can use. Detail is the value of
// a define or the parameters of a function.
type ruleOperand struct {
	Name, Kind, Detail string
	// Attribute is set for a list of communities.
	Attribute string
	Family    string
	span      birdcfg.Span
}

func (o ruleOperand) choice() builderChoiceView {
	return builderChoiceView{Value: o.Name, Label: o.Detail, Kind: o.Kind, Attribute: o.Attribute, Family: o.Family}
}

func ruleOperands(files []*birdcfg.File, projection *configmap.Projection, families map[string]string) []ruleOperand {
	var operands []ruleOperand
	for _, function := range projection.Functions {
		if signature, ok := function.ParsedSignature(); ok {
			operands = append(operands, ruleOperand{Name: function.Name, Kind: operandFunction,
				Detail: signature.ParamText, Family: families[function.Name], span: function.Span})
		}
	}
	return append(operands, operandDefines(files)...)
}

func operandDefines(files []*birdcfg.File) []ruleOperand {
	var operands []ruleOperand
	numbers := numberDefines(files)
	for _, file := range files {
		for _, node := range file.Nodes {
			if node.Kind != birdcfg.NodeDefine || len(node.Head) < 4 || node.Head[2].Text != "=" {
				continue
			}
			value := node.Head[3:]
			if kind, attribute := defineOperandKind(value, numbers); kind != "" {
				operands = append(operands, ruleOperand{Name: node.Head[1].Text, Kind: kind, Attribute: attribute,
					Detail: shortDefineValue(value), span: node.Span})
			}
		}
	}
	return operands
}

func defineOperandKind(value []birdcfg.Token, numbers map[string]bool) (kind, attribute string) {
	switch first := value[0]; {
	case len(value) == 1 && first.Kind == birdcfg.TokenNumber:
		return operandNumber, ""
	case len(value) == 1 && (first.Kind == birdcfg.TokenIPv4 || first.Kind == birdcfg.TokenIPv6):
		return operandAddress, ""
	case first.Text != "[" || len(value) < 3:
		return "", ""
	case value[1].Text == "(":
		return operandCommunitySet, communitySetAttribute(value[1:])
	case value[1].Kind == birdcfg.TokenNumber || numbers[value[1].Text]:
		return operandASSet, ""
	}
	return "", ""
}

func communitySetAttribute(entry []birdcfg.Token) string {
	if slices.Contains([]string{"rt", "ro", "generic", "unknown"}, entry[1].Text) {
		return communityExtendedAttribute
	}
	end := slices.IndexFunc(entry, func(t birdcfg.Token) bool { return t.Text == ")" })
	fields := 1
	for _, token := range entry[:max(end, 0)] {
		if token.Text == "," {
			fields++
		}
	}
	if fields == 3 {
		return communityLargeAttribute
	}
	return communityAttribute
}

func shortDefineValue(value []birdcfg.Token) string {
	var text strings.Builder
	for _, token := range value {
		text.WriteString(token.Text)
		if token.Text == "," {
			text.WriteByte(' ')
		}
		if text.Len() > operandValueLength {
			return text.String()[:operandValueLength] + "…"
		}
	}
	return text.String()
}
