package configmap

import (
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// FunctionSignature is the part of a function head a chain needs: how many
// parameters it takes and the type it returns. BIRD 3.3.4 has no default parameter
// values, so a function is only callable without arguments when it takes none.
type FunctionSignature struct {
	Params     int
	ParamText  string
	ReturnType string
}

// ParsedSignature reads Signature as the config writes it. ok is false for a head
// the lexer cannot read, so a caller never treats it as callable on a guess.
func (f Function) ParsedSignature() (FunctionSignature, bool) {
	tokens, diagnostics := birdcfg.LexConfigText("function signature", f.Signature)
	if len(diagnostics) != 0 || len(tokens) < 3 || tokens[0].Text != "(" {
		return FunctionSignature{}, false
	}
	signature := FunctionSignature{}
	depth := 1
	closed := 0
	for at := 1; at < len(tokens) && closed == 0; at++ {
		switch tokens[at].Text {
		case "(":
			depth++
		case ")":
			depth--
			if depth == 0 {
				closed = at
			}
		case ";":
			signature.Params++
		}
	}
	if closed == 0 {
		return FunctionSignature{}, false
	}
	if closed > 1 {
		signature.Params++
		inner := f.Signature[tokens[0].Span.End.Offset:tokens[closed].Span.Start.Offset]
		signature.ParamText = strings.Join(strings.Fields(inner), " ")
	}
	if closed+2 < len(tokens) && tokens[closed+1].Text == "->" {
		signature.ReturnType = tokens[closed+2].Text
	}
	return signature, true
}

// CallableBool reports whether a filter can call the function with no arguments
// and use the result as a condition.
func (f Function) CallableBool() bool {
	signature, ok := f.BoolSignature()
	return ok && signature.Params == 0
}

// BoolSignature is ok only for a function whose result can stand as a condition.
func (f Function) BoolSignature() (FunctionSignature, bool) {
	signature, ok := f.ParsedSignature()
	return signature, ok && (signature.ReturnType == "bool" || f.inferredBool)
}

// FunctionCallAt reports a name directly followed by an opening parenthesis and not
// reached through a dot, which is a member access rather than a function.
func FunctionCallAt(tokens []birdcfg.Token, at int) bool {
	if at+1 >= len(tokens) || tokens[at].Kind != birdcfg.TokenIdentifier {
		return false
	}
	next := tokens[at+1]
	if next.Kind != birdcfg.TokenPunctuation || next.Text != "(" {
		return false
	}
	return at == 0 || tokens[at-1].Text != "."
}

func bodyCallsFunction(body, name string) bool {
	tokens, diagnostics := birdcfg.LexConfigText("filter body", body)
	if len(diagnostics) != 0 {
		return false
	}
	for at := range tokens {
		if tokens[at].Text == name && FunctionCallAt(tokens, at) {
			return true
		}
	}
	return false
}
