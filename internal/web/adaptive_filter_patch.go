package web

import (
	"errors"
	"reflect"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

var errFilterRuleStructure = errors.New("This change would replace comments inside a rule. Use BIRD block for that edit.")

func (l filterChainLayout) patch(body string, plans []chainRulePlan, fallback chainRulePlan) (string, error) {
	rules := make([][]string, len(plans))
	for i, plan := range plans {
		rules[i] = expandChainRule(plan)
	}
	matched := matchFilterRules(l.rules, rules)
	used := make([]bool, len(l.rules))
	for _, from := range matched {
		if from >= 0 {
			used[from] = true
		}
	}

	var out strings.Builder
	cursor := 0
	indent := filterIndent(body, l.fallback.start)
	if len(l.rules) != 0 {
		indent = filterIndent(body, l.rules[0].start)
	}
	for i, slot := range l.rules {
		out.WriteString(body[cursor:slot.start])
		cursor = slot.end
		switch {
		case i < len(rules) && matched[i] == i:
			out.WriteString(body[slot.start:slot.end])
		case i < len(rules) && matched[i] >= 0:
			from := l.rules[matched[i]]
			if slot.boundElse || from.boundElse || slot.comments && !used[i] {
				return "", errFilterRuleStructure
			}
			out.WriteString(body[from.start:from.end])
		case i < len(rules) && !used[i]:
			text, err := slot.patch(body, plans[i], rules[i], true)
			if err != nil {
				return "", err
			}
			out.WriteString(text)
		default:
			if slot.boundElse || slot.comments && !used[i] {
				return "", errFilterRuleStructure
			}
			if i < len(rules) {
				out.WriteString(strings.Join(rules[i], "\n"+indent))
			}
		}
	}
	out.WriteString(body[cursor:l.fallback.start])
	for i := len(l.rules); i < len(rules); i++ {
		if len(l.rules) != 0 && l.rules[len(l.rules)-1].boundElse {
			return "", errFilterRuleStructure
		}
		if from := matched[i]; from >= 0 {
			slot := l.rules[from]
			out.WriteString(body[slot.start:slot.end])
		} else {
			out.WriteString(strings.Join(rules[i], "\n"+indent))
		}
		out.WriteString("\n" + indent)
	}
	text, err := l.fallback.patch(body, fallback, expandChainPlans(nil, fallback), false)
	if err != nil {
		return "", err
	}
	if len(l.rules) != 0 && l.rules[len(l.rules)-1].boundElse && !l.bracedDefault && filterCommandCount(fallback) != len(l.fallback.commands) {
		return "", errFilterRuleStructure
	}
	out.WriteString(text)
	out.WriteString(body[l.fallback.end:])
	return out.String(), nil
}

// withoutElse writes the same rules as a flat chain. A then branch in front of an else
// always ends the filter, so its else changes nothing and only blocks edits around it.
func (l filterChainLayout) withoutElse(body string, codec chainRulesCodec) (string, filterChainLayout, bool) {
	flat := body
	if l.bracedDefault {
		tail := flat[l.fallback.end:]
		tokens, _ := birdcfg.LexConfigText("filter else end", tail)
		for _, token := range slices.Backward(tokens) {
			if token.Text == "}" {
				tail = tail[:token.Span.Start.Offset] + tail[token.Span.End.Offset:]
			}
		}
		flat = flat[:l.fallback.end] + tail
	}
	for i, slot := range slices.Backward(l.rules) {
		if !slot.boundElse {
			continue
		}
		next := l.fallback.start
		if i+1 < len(l.rules) {
			next = l.rules[i+1].start
		}
		flat = dropElse(flat, slot.end, next)
	}
	layout, ok := readFilterChain(flat, codec)
	if flat == body || !ok || !reflect.DeepEqual(layout.spec, l.spec) {
		return "", filterChainLayout{}, false
	}
	return flat, layout, true
}

func dropElse(body string, end, next int) string {
	gap, rest := body[end:next], body[next:]
	tokens, _ := birdcfg.LexConfigText("filter else", gap)
	at := slices.IndexFunc(tokens, func(t birdcfg.Token) bool { return t.Text == "else" })
	if at < 0 {
		return body
	}
	before, after := body[:end]+gap[:tokens[at].Span.Start.Offset], gap[tokens[at].Span.End.Offset:]
	if brace := tokens[at+1]; brace.Text == "{" {
		from := brace.Span.Start.Offset - tokens[at].Span.End.Offset
		after = after[:from] + after[from+1:]
	}
	if strings.TrimSpace(after) != "" {
		return before + after + rest
	}
	line := strings.LastIndexByte(after, '\n')
	if line < 0 {
		return before + rest
	}
	inner, outer := after[line:], "\n"+filterIndent(body, len(before))
	if !strings.HasSuffix(before, outer) {
		before = strings.TrimRight(before, " \t") + outer
	}
	return before + strings.ReplaceAll(rest, inner, outer)
}

func filterCommandCount(plan chainRulePlan) int {
	count := 1
	for _, statement := range plan.statements {
		count += int(statement.copies)
	}
	return count
}

func matchFilterRules(current []filterRuleSource, next [][]string) []int {
	matched := make([]int, len(next))
	used := make([]bool, len(current))
	for i, lines := range next {
		matched[i] = -1
		if i < len(current) && slices.Equal(lines, current[i].original) {
			matched[i], used[i] = i, true
		}
	}
	for i, lines := range next {
		if matched[i] >= 0 {
			continue
		}
		for j, slot := range current {
			if !used[j] && slices.Equal(lines, slot.original) {
				matched[i], used[j] = j, true
				break
			}
		}
	}
	return matched
}

func (s filterRuleSource) patch(body string, plan chainRulePlan, lines []string, conditional bool) (string, error) {
	if slices.Equal(s.original, lines) {
		return body[s.start:s.end], nil
	}
	// Rules after an else only follow it while the then branch ends the filter.
	if s.boundElse && plan.decision == chainContinue {
		return "", errFilterRuleStructure
	}
	oldStatements, newStatements := s.plan.commands(), plan.commands()
	becomesConditional := (plan.conditions == "") != (s.plan.conditions == "")
	if conditional && becomesConditional || len(newStatements) != len(oldStatements) || len(s.commands) != len(oldStatements) {
		if s.comments || s.boundElse {
			return "", errFilterRuleStructure
		}
		return strings.Join(lines, "\n"+filterIndent(body, s.start)), nil
	}

	var out strings.Builder
	cursor := s.start
	if conditional && plan.conditions != s.plan.conditions {
		start := s.condition.Start.Offset - len(adaptivePolicyRuleWrapHead)
		end := s.condition.End.Offset - len(adaptivePolicyRuleWrapHead)
		text, ok := s.patchCondition(body, plan.conditions)
		if !ok {
			return "", errFilterRuleStructure
		}
		out.WriteString(body[cursor:start])
		out.WriteString(text)
		cursor = end
	}
	for i, command := range s.commands {
		if oldStatements[i] == newStatements[i] {
			continue
		}
		slot := filterSource(command, command)
		out.WriteString(body[cursor:slot.start])
		text, ok := patchFilterTokens(body[slot.start:slot.end], newStatements[i])
		if !ok {
			return "", errFilterRuleStructure
		}
		out.WriteString(text)
		cursor = slot.end
	}
	out.WriteString(body[cursor:s.end])
	return out.String(), nil
}

func (s filterRuleSource) patchCondition(body, rendered string) (string, bool) {
	start := s.condition.Start.Offset - len(adaptivePolicyRuleWrapHead)
	end := s.condition.End.Offset - len(adaptivePolicyRuleWrapHead)
	old, oldMatch, oldOK := splitChainConditions(s.plan.conditions)
	next, nextMatch, nextOK := splitChainConditions(rendered)
	if !oldOK || !nextOK || oldMatch != nextMatch || len(old) != len(next) || len(old) != len(s.terms) {
		return rendered, !filterContainsComment(body[start:end])
	}
	var out strings.Builder
	cursor := start
	for i, term := range s.terms {
		if old[i] == next[i] {
			continue
		}
		from, to := term.Start.Offset-len(adaptivePolicyRuleWrapHead), term.End.Offset-len(adaptivePolicyRuleWrapHead)
		text, ok := patchFilterConditionTerm(body[from:to], next[i])
		if !ok {
			return "", false
		}
		out.WriteString(body[cursor:from])
		out.WriteString(text)
		cursor = to
	}
	out.WriteString(body[cursor:end])
	return out.String(), true
}

func patchFilterConditionTerm(existing, replacement string) (string, bool) {
	before, beforeGrouped := chainParens(existing)
	after, afterGrouped := chainParens(replacement)
	if afterGrouped {
		if beforeGrouped {
			inner, ok := patchFilterTokens(before, after)
			at := strings.Index(existing, before)
			return existing[:at] + inner + existing[at+len(before):], ok
		}
		if tokenized, ok := filterTokensLike(existing, after); ok {
			return tokenized, true
		}
	}
	return patchFilterTokens(existing, replacement)
}

func patchFilterTokens(existing, replacement string) (string, bool) {
	if text, ok := filterTokensLike(existing, replacement); ok {
		return text, true
	}
	return replacement, !filterContainsComment(existing)
}

func filterTokensLike(existing, replacement string) (string, bool) {
	before, _ := birdcfg.LexConfigText("filter command", existing)
	after, _ := birdcfg.LexConfigText("filter command", replacement)
	if len(before) != len(after) {
		return "", false
	}
	var out strings.Builder
	cursor := 0
	for i, token := range before[:len(before)-1] {
		if token.HasInnerComment() && token.Text != after[i].Text {
			return "", false
		}
		out.WriteString(existing[cursor:token.Span.Start.Offset])
		out.WriteString(after[i].Text)
		cursor = token.Span.End.Offset
	}
	out.WriteString(existing[cursor:])
	text := out.String()
	tokens, diagnostics := birdcfg.LexConfigText("patched command", text)
	if len(diagnostics) == 0 && slices.EqualFunc(tokens, after, func(a, b birdcfg.Token) bool {
		return a.Kind == b.Kind && a.Text == b.Text
	}) {
		return text, true
	}
	return "", false
}

func filterIndent(body string, at int) string {
	line := body[strings.LastIndexByte(body[:at], '\n')+1 : at]
	return line[:len(line)-len(strings.TrimLeft(line, " \t"))]
}

func (p chainRulePlan) commands() []string {
	var lines []string
	for _, statement := range p.statements {
		lines = append(lines, statement.expand()...)
	}
	if p.decision != chainContinue {
		lines = append(lines, p.verdict())
	}
	return lines
}
