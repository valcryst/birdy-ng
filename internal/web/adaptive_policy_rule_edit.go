package web

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

const adaptivePolicyRuleDigestKey = "ruleDigest"

const adaptivePolicyRuleFieldPrefix = "ruleField"

// Filter and function bodies share a command grammar.
const (
	adaptivePolicyRuleWrapHead = "filter rule_body {\n"
	adaptivePolicyRuleWrapTail = "\n}\n"
)

var (
	errAdaptivePolicyRuleUnparsable = errors.New("the body cannot be split into rule fields")
	errAdaptivePolicyRuleStale      = errors.New("the rule fields no longer match the stored body")
	errAdaptivePolicyRuleInvalid    = errors.New("the rule fields are invalid")
)

type adaptivePolicyRuleKind string

const (
	adaptivePolicyRuleCondition   adaptivePolicyRuleKind = "condition"
	adaptivePolicyRuleReturnValue adaptivePolicyRuleKind = "return"
	adaptivePolicyRuleStatement   adaptivePolicyRuleKind = "statement"
)

// Verbatim pieces never round-trip through the form, so comments and separators survive unchanged.
type adaptivePolicyRulePart struct {
	Text    string
	IsField bool

	Key    string
	Label  string
	Kind   adaptivePolicyRuleKind
	Branch string
	Depth  int
	Value  string
	Error  string

	original string
}

func (p adaptivePolicyRulePart) Multiline() bool {
	return p.Kind == adaptivePolicyRuleStatement || strings.ContainsAny(p.Value, "\r\n")
}

type adaptivePolicyRuleEdit struct {
	Name      string
	Signature string
	Digest    string
	Parts     []adaptivePolicyRulePart
}

func (e adaptivePolicyRuleEdit) Fields() []adaptivePolicyRulePart {
	var fields []adaptivePolicyRulePart
	for _, part := range e.Parts {
		if part.IsField {
			fields = append(fields, part)
		}
	}
	return fields
}

func (e adaptivePolicyRuleEdit) Body() string {
	var body strings.Builder
	for _, part := range e.Parts {
		if part.IsField {
			body.WriteString(part.Value)
		} else {
			body.WriteString(part.Text)
		}
	}
	return body.String()
}

func newAdaptivePolicyRuleEdit(block adaptiveBuilderBlock) (adaptivePolicyRuleEdit, error) {
	parts, err := splitAdaptivePolicyRuleBody(block.Body)
	if err != nil {
		return adaptivePolicyRuleEdit{}, fmt.Errorf("split rule fields of %s: %w", block.Name, err)
	}
	edit := adaptivePolicyRuleEdit{
		Name: block.Name, Signature: block.Signature,
		Digest: adaptivePolicyRuleDigest(block.Body), Parts: parts,
	}
	if len(edit.Fields()) == 0 {
		return adaptivePolicyRuleEdit{}, fmt.Errorf("split rule fields of %s: %w: the body has no statement", block.Name, errAdaptivePolicyRuleUnparsable)
	}
	return edit, nil
}

func (e adaptivePolicyRuleEdit) applyPostedValues(form url.Values) (adaptivePolicyRuleEdit, string, error) {
	if form.Get(adaptivePolicyRuleDigestKey) != e.Digest {
		return e, "", fmt.Errorf("apply rule fields of %s: %w: the body changed since the form was opened", e.Name, errAdaptivePolicyRuleStale)
	}
	posted := e
	posted.Parts = append([]adaptivePolicyRulePart(nil), e.Parts...)
	if err := posted.readPostedValues(form); err != nil {
		return posted, "", err
	}
	if err := posted.checkSameStructure(); err != nil {
		return posted, "", err
	}
	return posted, posted.Body(), nil
}

func (e *adaptivePolicyRuleEdit) readPostedValues(form url.Values) error {
	invalid := 0
	for i := range e.Parts {
		part := &e.Parts[i]
		if !part.IsField {
			continue
		}
		values, ok := form[part.Key]
		if !ok || len(values) != 1 {
			return fmt.Errorf("apply rule fields of %s: %w: expected one value for %s", e.Name, errAdaptivePolicyRuleStale, part.Key)
		}
		// Browsers normalize textarea line breaks to CRLF regardless of the stored line endings.
		value := strings.ReplaceAll(values[0], "\r\n", "\n")
		if value == strings.ReplaceAll(part.original, "\r\n", "\n") {
			continue
		}
		value = strings.TrimSpace(value)
		part.Value, part.Error = value, ""
		if value == "" {
			part.Error = "This field cannot be empty."
			invalid++
		}
	}
	if invalid > 0 {
		return fmt.Errorf("apply rule fields of %s: %w: %d empty fields", e.Name, errAdaptivePolicyRuleInvalid, invalid)
	}
	return nil
}

// A field must not add statements or swallow adjacent syntax.
func (e *adaptivePolicyRuleEdit) checkSameStructure() error {
	body := e.Body()
	parts, err := splitAdaptivePolicyRuleBody(body)
	if err == nil && sameAdaptivePolicyRuleLayout(e.Parts, parts) {
		return nil
	}
	reason := "the edited fields no longer read back as the same conditions, values and statements"
	if err != nil {
		reason = err.Error()
	}
	if changed := e.changedFieldIndexes(); len(changed) == 1 {
		e.Parts[changed[0]].Error = "This value must stay one " + string(e.Parts[changed[0]].Kind) + "."
	}
	return fmt.Errorf("apply rule fields of %s: %w: %s", e.Name, errAdaptivePolicyRuleInvalid, reason)
}

func (e adaptivePolicyRuleEdit) changedFieldIndexes() []int {
	var changed []int
	for i, part := range e.Parts {
		if part.IsField && part.Value != part.original {
			changed = append(changed, i)
		}
	}
	return changed
}

func sameAdaptivePolicyRuleLayout(want, have []adaptivePolicyRulePart) bool {
	if len(want) != len(have) {
		return false
	}
	for i := range want {
		a, b := want[i], have[i]
		if a.IsField != b.IsField || a.Text != b.Text || a.Kind != b.Kind || a.Branch != b.Branch || a.Depth != b.Depth {
			return false
		}
	}
	return true
}

func adaptivePolicyRuleDigest(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:])
}

func splitAdaptivePolicyRuleBody(body string) ([]adaptivePolicyRulePart, error) {
	source := adaptivePolicyRuleWrapHead + body + adaptivePolicyRuleWrapTail
	file, diagnostics := birdcfg.ParseFile("rule_body", source)
	if len(diagnostics) > 0 {
		return nil, fmt.Errorf("%w: %s", errAdaptivePolicyRuleUnparsable, diagnostics[0])
	}
	if len(file.Nodes) != 1 || file.Nodes[0].Kind != birdcfg.NodeFilter {
		return nil, fmt.Errorf("%w: the body does not read as one block", errAdaptivePolicyRuleUnparsable)
	}
	walker := adaptivePolicyRuleWalker{source: source, cursor: len(adaptivePolicyRuleWrapHead), limit: len(source) - len(adaptivePolicyRuleWrapTail)}
	walker.statements(file.Nodes[0].Body, "", 0)
	return walker.finish()
}

type adaptivePolicyRuleWalker struct {
	source string
	cursor int
	limit  int
	fields int
	parts  []adaptivePolicyRulePart
	err    error
}

func (w *adaptivePolicyRuleWalker) finish() ([]adaptivePolicyRulePart, error) {
	if w.err != nil {
		return nil, w.err
	}
	w.addVerbatim(w.limit)
	return w.parts, nil
}

func (w *adaptivePolicyRuleWalker) addVerbatim(end int) {
	if end > w.cursor {
		w.parts = append(w.parts, adaptivePolicyRulePart{Text: w.source[w.cursor:end]})
		w.cursor = end
	}
}

func (w *adaptivePolicyRuleWalker) addField(start, end int, kind adaptivePolicyRuleKind, branch string, depth int) {
	if w.err != nil {
		return
	}
	if start < w.cursor || end <= start || end > w.limit {
		w.err = fmt.Errorf("%w: the span %d-%d is out of order", errAdaptivePolicyRuleUnparsable, start, end)
		return
	}
	w.addVerbatim(start)
	value := w.source[start:end]
	w.parts = append(w.parts, adaptivePolicyRulePart{
		IsField: true, Key: adaptivePolicyRuleFieldPrefix + strconv.Itoa(w.fields), Label: adaptivePolicyRuleLabel(kind),
		Kind: kind, Branch: branch, Depth: depth, Value: value, original: value,
	})
	w.fields++
	w.cursor = end
}

func adaptivePolicyRuleLabel(kind adaptivePolicyRuleKind) string {
	switch kind {
	case adaptivePolicyRuleCondition:
		return "If condition"
	case adaptivePolicyRuleReturnValue:
		return "Return value"
	}
	return "Statement"
}

func (w *adaptivePolicyRuleWalker) statement(node *birdcfg.Node, branch string, depth int) {
	switch {
	case node.Kind == birdcfg.NodeIf && node.Expr != nil:
		span := node.Expr.ExprSpan()
		w.addField(span.Start.Offset, span.End.Offset, adaptivePolicyRuleCondition, branch, depth)
		w.statements(node.Body, "then", depth+1)
		w.statements(node.Else, "else", depth+1)
	case node.Kind == birdcfg.NodeReturn && node.Expr != nil:
		span := node.Expr.ExprSpan()
		w.addField(span.Start.Offset, span.End.Offset, adaptivePolicyRuleReturnValue, branch, depth)
	case node.Kind == birdcfg.NodeBlock && node.Braced && len(node.Head) == 0:
		w.statements(node.Body, branch, depth)
	default:
		start, end := w.statementText(node)
		w.addField(start, end, adaptivePolicyRuleStatement, branch, depth)
	}
}

func (w *adaptivePolicyRuleWalker) statements(nodes []*birdcfg.Node, branch string, depth int) {
	for _, node := range nodes {
		w.statement(node, branch, depth)
	}
}

func (w *adaptivePolicyRuleWalker) statementText(node *birdcfg.Node) (int, int) {
	start, end := node.Span.Start.Offset, node.Span.End.Offset
	if end > start && end <= len(w.source) && w.source[end-1] == ';' {
		end--
	}
	for end > start && strings.ContainsRune(" \t\r\n", rune(w.source[end-1])) {
		end--
	}
	return start, end
}
