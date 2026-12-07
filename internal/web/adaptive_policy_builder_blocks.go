package web

import (
	"fmt"
	"strings"

	"github.com/valcryst/birdy-ng/internal/configmap"
	birdconf "github.com/valcryst/birdy-ng/internal/render"
	"github.com/valcryst/birdy-ng/internal/store"
)

type adaptiveBuilderBlock struct {
	Family    string
	Name      string
	Source    string
	Body      string
	Signature string
	Callable  bool
}

func (b adaptiveBuilderBlock) kind() string {
	if b.Callable {
		return "function"
	}
	return "filter"
}

func (v *adaptivePolicyBuilderView) renderBuilderFamily(spec birdconf.StructuredPolicy) ([]adaptiveBuilderBlock, error) {
	if v.Callable {
		functions, err := birdconf.RenderStructuredPolicyFunctions(spec)
		if err != nil {
			return nil, fmt.Errorf("render the structured function: %w", err)
		}
		blocks := make([]adaptiveBuilderBlock, len(functions))
		for i, function := range functions {
			blocks[i] = adaptiveBuilderBlock{
				Family: function.Family, Name: function.Name, Source: function.Source,
				Body: function.Body, Signature: function.Signature, Callable: true,
			}
		}
		return blocks, nil
	}
	filters, err := birdconf.RenderStructuredPolicy(spec)
	if err != nil {
		return nil, fmt.Errorf("render the structured filter: %w", err)
	}
	blocks := make([]adaptiveBuilderBlock, len(filters))
	for i, filter := range filters {
		body, err := adaptiveStructuredFilterBody(filter)
		if err != nil {
			return nil, err
		}
		blocks[i] = adaptiveBuilderBlock{Family: filter.Family, Name: filter.Name, Source: filter.Source, Body: body}
	}
	return blocks, nil
}

func adaptiveBuilderDraft(file string, blocks []adaptiveBuilderBlock,
	definition *store.CommunityDef) (configmap.Draft, error) {
	draft := configmap.Draft{}
	if definition != nil {
		draft.Communities = []configmap.CommunityDraft{{
			Name:  definition.Name,
			Kind:  configmap.ChangeCreate,
			Value: definition.Value().BIRD(),
		}}
	}
	for _, block := range blocks {
		body := block.Body
		if block.Callable {
			signature := block.Signature
			draft.Functions = append(draft.Functions, configmap.FunctionDraft{
				Name: block.Name, Kind: configmap.ChangeCreate, File: file, Signature: &signature, Body: &body,
			})
			continue
		}
		draft.Policies = append(draft.Policies, configmap.PolicyDraft{
			Name:       block.Name,
			Kind:       configmap.ChangeCreate,
			File:       file,
			Body:       &body,
			Structured: true,
		})
	}
	return draft, nil
}

func adaptiveStructuredFilterBody(filter birdconf.PolicyFilter) (string, error) {
	rest, ok := strings.CutPrefix(filter.Source, "filter "+filter.Name+"\n{\n")
	if !ok {
		return "", fmt.Errorf("split the rendered filter %s: the block header is missing", filter.Name)
	}
	body, ok := strings.CutSuffix(rest, "}\n\n")
	if !ok {
		return "", fmt.Errorf("split the rendered filter %s: the block is not closed", filter.Name)
	}
	return configmap.TrimFilterBody(body), nil
}

// The define opens the entry file and the blocks follow in the chosen one; the preview
// keeps that order so a reader checks a symbol before the block naming it.
func adaptiveBuilderPreview(blocks []adaptiveBuilderBlock, definition *store.CommunityDef) string {
	var preview strings.Builder
	if definition != nil {
		fmt.Fprintf(&preview, "define %s = %s;\n\n", definition.Name, definition.Value().BIRD())
	}
	for _, block := range blocks {
		preview.WriteString(block.Source)
	}
	return strings.TrimRight(preview.String(), "\n") + "\n"
}
