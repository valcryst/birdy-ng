package web

import (
	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
	birdconf "github.com/valcryst/birdy-ng/internal/render"
)

type adaptivePolicyFunction struct {
	Name string
	Code string
}

// CalledFunctions shows only declarations referenced by the body rendered with the form.
func (v adaptivePolicyFormView) CalledFunctions() []adaptivePolicyFunction {
	return calledFunctions(v.Body, v.functionSources)
}

// calledFunctions returns the declared functions a body calls, in call order, each
// once. A name the config declares more than once has no source here, because the
// page cannot tell which declaration BIRD would bind.
func calledFunctions(body string, sources map[string]string) []adaptivePolicyFunction {
	if len(sources) == 0 {
		return nil
	}
	tokens, diags := birdcfg.LexConfigText("filter body", body)
	if len(diags) != 0 {
		return nil
	}
	seen := make(map[string]bool)
	var functions []adaptivePolicyFunction
	for at, token := range tokens {
		if !configmap.FunctionCallAt(tokens, at) {
			continue
		}
		if code := sources[token.Text]; code != "" && !seen[token.Text] {
			seen[token.Text] = true
			functions = append(functions, adaptivePolicyFunction{Name: token.Text, Code: birdconf.MaskPasswords(code)})
		}
	}
	return functions
}

func adaptiveFunctionSources(parsed *birdcfg.ParsedConfig) map[string]string {
	sources := make(map[string]string)
	for _, file := range parsed.Files {
		for _, node := range file.Nodes {
			if node.Kind != birdcfg.NodeFunction || len(node.Head) < 2 {
				continue
			}
			name := node.Head[1].Text
			if _, ambiguous := sources[name]; ambiguous {
				sources[name] = ""
				continue
			}
			sources[name] = file.Source.Text[node.Span.Start.Offset:node.Span.End.Offset]
		}
	}
	return sources
}
