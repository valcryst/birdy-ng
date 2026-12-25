package web

import (
	"errors"
	"net/url"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

const staticActionsPrefix = "static"

// staticRouteClause splits a route clause around its option block, the filter
// statements BIRD runs when it originates the route.
type staticRouteClause struct {
	text        string
	open, close int
	actions     []chainAction
	lines       []string
	commands    []filterRuleSource
}

func readStaticRouteClause(text string) (staticRouteClause, bool) {
	c := staticRouteClause{text: text, open: len(text), close: len(text)}
	tokens, diagnostics := birdcfg.LexConfigText("static route", text)
	if len(diagnostics) != 0 {
		return c, false
	}
	var last birdcfg.Token
	for _, token := range tokens {
		if token.Kind == birdcfg.TokenEOF {
			break
		}
		if token.Text == "{" && token.Kind == birdcfg.TokenPunctuation && c.open == len(text) {
			c.open = token.Span.Start.Offset
		}
		last = token
	}
	if c.open == len(text) {
		return c, true
	}
	if last.Text != "}" || last.Kind != birdcfg.TokenPunctuation {
		return c, false
	}
	c.close = last.Span.Start.Offset
	src := adaptivePolicyRuleWrapHead + c.body() + adaptivePolicyRuleWrapTail
	file, diagnostics := birdcfg.ParseFile("static route options", src)
	if len(diagnostics) != 0 || len(file.Nodes) != 1 {
		return c, false
	}
	nodes := file.Nodes[0].Body
	codec := chainRulesCodec{namedFilter: true}
	var ok bool
	if c.actions, ok = codec.templateActions(src, nodes); !ok {
		return c, false
	}
	for _, node := range nodes {
		c.commands = append(c.commands, filterSource(node, node))
	}
	for _, statement := range codec.renderActions("", "", c.actions) {
		c.lines = append(c.lines, statement.expand()...)
	}
	return c, len(c.lines) == len(c.commands)
}

func (c staticRouteClause) hasBlock() bool { return c.open < len(c.text) }

func (c staticRouteClause) head() string { return strings.TrimSpace(c.text[:c.open]) }

func (c staticRouteClause) body() string {
	if !c.hasBlock() {
		return ""
	}
	return c.text[c.open+1 : c.close]
}

// with returns the clause with another target and other actions. An empty head
// keeps the target as it is written.
func (c staticRouteClause) with(head string, lines []string) (string, error) {
	before := c.text[:c.open]
	if head != "" {
		before = head
		if c.hasBlock() {
			before += " "
		}
	}
	if !c.hasBlock() {
		if len(lines) == 0 {
			return before, nil
		}
		return before + " {" + staticActionBody(lines) + "}", nil
	}
	after := c.text[c.close+1:]
	if len(lines) == 0 && !filterContainsComment(c.body()) {
		return strings.TrimSpace(before) + after, nil
	}
	body, err := c.patchBody(lines)
	return before + "{" + body + "}" + after, err
}

func staticActionBody(lines []string) string {
	if len(lines) == 1 {
		return " " + lines[0] + " "
	}
	return "\n    " + strings.Join(lines, "\n    ") + "\n  "
}

// patchBody touches only the statements that differ, so comments beside the
// others stay where they are.
func (c staticRouteClause) patchBody(lines []string) (string, error) {
	body := c.body()
	if len(c.commands) == 0 {
		if len(lines) == 0 {
			return body, nil
		}
		if !filterContainsComment(body) {
			return staticActionBody(lines), nil
		}
		return strings.TrimRight(body, " \t\r\n") + "\n    " + strings.Join(lines, "\n    ") + "\n  ", nil
	}
	same := 0
	for same < min(len(c.lines), len(lines)) && c.lines[same] == lines[same] {
		same++
	}
	oldEnd, newEnd := len(c.lines), len(lines)
	for oldEnd > same && newEnd > same && c.lines[oldEnd-1] == lines[newEnd-1] {
		oldEnd--
		newEnd--
	}
	var out strings.Builder
	cursor, at := 0, same
	for ; at < min(oldEnd, newEnd); at++ {
		command := c.commands[at]
		text, ok := patchFilterTokens(body[command.start:command.end], lines[at])
		if !ok {
			return "", errors.New("This action contains a comment that the change would remove. Edit it in the BIRD block.")
		}
		out.WriteString(body[cursor:command.start] + text)
		cursor = command.end
	}
	for ; at < oldEnd; at++ {
		start, end := statementRemoval(body, c.commands[at])
		out.WriteString(body[cursor:max(cursor, start)])
		cursor = end
	}
	if newEnd > at {
		added := lines[at:newEnd]
		if at < len(c.commands) {
			start := c.commands[at].start
			separator := statementSeparator(body, start)
			out.WriteString(body[cursor:start] + strings.Join(added, separator) + separator)
			cursor = start
		} else {
			last := c.commands[at-1]
			separator, end := statementSeparator(body, last.start), last.end
			// A comment on the same line belongs to the statement before it.
			if line, _, more := strings.Cut(body[end:], "\n"); more {
				end += len(strings.TrimRight(line, " \t\r"))
				if separator == " " {
					separator = "\n    "
				}
			}
			out.WriteString(body[cursor:end] + separator + strings.Join(added, separator))
			cursor = end
		}
	}
	out.WriteString(body[cursor:])
	return out.String(), nil
}

func statementSeparator(body string, at int) string {
	line := strings.LastIndexByte(body[:at], '\n')
	if line < 0 || strings.TrimSpace(body[line:at]) != "" {
		return " "
	}
	return body[line:at]
}

func statementRemoval(body string, command filterRuleSource) (int, int) {
	start := len(strings.TrimRight(body[:command.start], " \t"))
	rest := strings.TrimLeft(body[command.end:], " \t")
	if start > 0 && body[start-1] == '\n' && !strings.HasPrefix(rest, "\n") && !strings.HasPrefix(rest, "\r\n") {
		return command.start, len(body) - len(rest)
	}
	if start > 0 && body[start-1] == '\n' {
		start--
	}
	return start, command.end
}

func postedStaticActions(form url.Values) map[int][]chainAction {
	posted := chainFieldBuilder{actions: make(map[int]map[int]chainPostedAction)}
	for key := range form {
		if split, ok := splitChainFieldKey(key, staticActionsPrefix); ok && split.rule >= 0 && split.action >= 0 {
			posted.readAction(split, strings.TrimSpace(form.Get(key)))
		}
	}
	actions := make(map[int][]chainAction, len(posted.actions))
	for route, values := range posted.actions {
		actions[route] = chainActionValues(values)
	}
	return actions
}

type staticRouteRow struct {
	staticRouteFields
	Actions []chainActionView
}

func (v staticBlockBuilder) RouteRows() []staticRouteRow {
	kinds := chainActionKindChoicesView(filterRulesPrefix)
	rows := make([]staticRouteRow, 0, len(v.Routes))
	for i, route := range v.Routes {
		row := staticRouteRow{staticRouteFields: route}
		prefix := chainRulePrefix(staticActionsPrefix, i)
		for j, action := range route.Actions {
			view := chainActionViewOf(prefix, j, action, kinds, !v.CanSave)
			view.Error = v.actionErrors[chainActionOperandField(prefix, j)]
			row.Actions = append(row.Actions, view)
		}
		rows = append(rows, row)
	}
	return rows
}

func (v staticBlockBuilder) BlankRoute() staticRouteRow {
	return staticRouteRow{staticRouteFields: staticRouteFields{Kind: "via"}}
}

func (v staticBlockBuilder) BlankAction() chainActionView {
	kinds := chainActionKindChoicesView(filterRulesPrefix)
	return chainActionViewOf(chainRulePrefix(staticActionsPrefix, 0), 0, chainAction{Kind: chainActionKind(kinds[0].Value)}, kinds, false)
}
