package web

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/store"
)

var errAdaptiveProjectionUnsupported = errors.New("the body is not one the structured builder regenerates losslessly")

type adaptiveProjectionInput struct {
	Block     adaptiveBuilderBlock
	File      string
	Direction string // binding when set
}

type adaptivePolicyProjection struct {
	Form                 url.Values
	Direction            string
	Family               string
	Name                 string
	AlternativeDirection string
	Prefix               string
}

// Verify against the renderer so projecting a block cannot silently drop a custom rule or comment.
func (v adaptivePolicyBuilderView) projectStructuredPolicyBlock(in adaptiveProjectionInput) (adaptivePolicyProjection, error) {
	directions, err := adaptiveProjectionDirections(in)
	if err != nil {
		return adaptivePolicyProjection{}, adaptiveProjectionFailure(in, err)
	}
	prefix, body := leadingCommentPrefix(in.Block.Body)
	lines := adaptiveProjectionLines(body)
	var found []adaptivePolicyProjection
	var failures []error
	for _, direction := range directions {
		projection, err := v.projectBlockDirection(in, lines, direction)
		if err != nil {
			failures = append(failures, fmt.Errorf("as %s: %w", direction, err))
			continue
		}
		projection.Prefix = prefix
		found = append(found, projection)
	}
	if len(found) == 0 {
		if in.Block.Callable {
			failures = append(failures, errors.New("the function builder only builds import rules"))
		}
		return adaptivePolicyProjection{}, adaptiveProjectionFailure(in, errors.Join(failures...))
	}
	best := found[0]
	if len(found) > 1 {
		best.AlternativeDirection = found[1].Direction
	}
	return best, nil
}

func adaptiveProjectionFailure(in adaptiveProjectionInput, cause error) error {
	return fmt.Errorf("project structured policy block %s: %w: %w", in.Block.Name, errAdaptiveProjectionUnsupported, cause)
}

func adaptiveProjectionDirections(in adaptiveProjectionInput) ([]string, error) {
	switch in.Direction {
	case store.DirImport:
		return []string{store.DirImport}, nil
	case store.DirExport:
		if in.Block.Callable {
			return nil, errors.New("the function builder only builds import rules")
		}
		return []string{store.DirExport}, nil
	case "":
	default:
		return nil, fmt.Errorf("direction %q is neither import nor export", in.Direction)
	}
	if in.Block.Callable {
		return []string{store.DirImport}, nil
	}
	return []string{store.DirImport, store.DirExport}, nil
}

func adaptiveProjectionBlockName(name string) (base, family string) {
	if base, ok := strings.CutSuffix(name, "_v4"); ok {
		return base, store.FamilyV4
	}
	if base, ok := strings.CutSuffix(name, "_v6"); ok {
		return base, store.FamilyV6
	}
	return name, ""
}

func (v adaptivePolicyBuilderView) projectBlockDirection(in adaptiveProjectionInput, lines []string, direction string) (adaptivePolicyProjection, error) {
	facts, err := parseProjectedBody(lines, direction)
	if err != nil {
		return adaptivePolicyProjection{}, err
	}
	name, suffixFamily := adaptiveProjectionBlockName(in.Block.Name)
	family, err := facts.inferFamily(v.bindings, suffixFamily, in.Block.Family)
	if err != nil {
		return adaptivePolicyProjection{}, err
	}
	form, err := facts.builderForm(direction, name, family, in)
	if err != nil {
		return adaptivePolicyProjection{}, err
	}
	return v.verifyProjectedForm(in, form, direction, family, name, lines)
}

// The symbol-taken checks of a save are skipped on purpose: the block being
// projected is the name's current owner.
func (v adaptivePolicyBuilderView) verifyProjectedForm(in adaptiveProjectionInput, form url.Values,
	direction, family, name string, bodyLines []string) (adaptivePolicyProjection, error) {
	w := v
	w.Errs, w.problems = map[string]string{}, nil
	w.Callable, w.Direction, w.Name = in.Block.Callable, direction, name
	w.FamilyV4, w.FamilyV6 = family == store.FamilyV4, family == store.FamilyV6
	w.checkBuilderName()
	policy := w.readBuilderPolicy(form)
	if err := w.builderRefusal(); err != nil {
		return adaptivePolicyProjection{}, fmt.Errorf("the builder refuses the fields: %w", err)
	}
	if !adaptiveBuilderPolicySelects(policy) {
		return adaptivePolicyProjection{}, errors.New("the fields select no rule")
	}
	blocks, err := w.renderBuilderBlocks(policy)
	if err != nil {
		return adaptivePolicyProjection{}, err
	}
	rendered := slices.IndexFunc(blocks, func(block adaptiveBuilderBlock) bool { return block.Family == family })
	if rendered < 0 {
		return adaptivePolicyProjection{}, errors.New("no rule of the fields applies to the family")
	}
	if diff := adaptiveProjectionDiff(bodyLines, adaptiveProjectionLines(blocks[rendered].Body)); diff != "" {
		return adaptivePolicyProjection{}, errors.New("regenerating the fields differs from the body: " + diff)
	}
	return adaptivePolicyProjection{Form: form, Direction: direction, Family: family, Name: name}, nil
}

func adaptiveProjectionDiff(want, have []string) string {
	for at := 0; at < max(len(want), len(have)); at++ {
		switch {
		case at >= len(have):
			return fmt.Sprintf("line %d is missing: %q", at+1, want[at])
		case at >= len(want):
			return fmt.Sprintf("line %d is extra: %q", at+1, have[at])
		case want[at] != have[at]:
			return fmt.Sprintf("line %d is %q, the builder writes %q", at+1, want[at], have[at])
		}
	}
	return ""
}

// leadingCommentPrefix splits the leading blank and line-comment lines off a
// body so the structured editor can keep them without reading their text.
func leadingCommentPrefix(body string) (prefix, rest string) {
	offset := 0
	for offset < len(body) {
		lineEnd, next := len(body), len(body)
		if i := strings.IndexByte(body[offset:], '\n'); i >= 0 {
			lineEnd = offset + i
			next = lineEnd + 1
		}
		trimmed := strings.TrimSpace(body[offset:lineEnd])
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			break
		}
		offset = next
	}
	return body[:offset], body[offset:]
}

// adaptiveProjectionLines normalises only whitespace around lines, never inside
// them, so a comment survives or the comparison fails.
func adaptiveProjectionLines(body string) []string {
	var lines []string
	for _, raw := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		raw = strings.TrimRight(raw, " \t\r")
		if raw == "" {
			continue
		}
		rest := strings.TrimLeft(raw, " \t")
		columns := 0
		for _, char := range raw[:len(raw)-len(rest)] {
			if char == '\t' {
				columns = (columns/4 + 1) * 4
			} else {
				columns++
			}
		}
		lines = append(lines, strings.Repeat("\t", columns/4)+strings.Repeat(" ", columns%4)+rest)
	}
	return lines
}
