package web

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

const (
	chainPrependLimitProblem = "The generated prepend statements exceed the config editor’s size limit."
	chainNumberProblem       = "enter a whole number."
	chainNumberMissing       = "enter how many copies to prepend."
)

const chainRuleIndent = "  "

// chainActionRank is the slot an action takes in a rule. Clearing runs before adding and
// a prepend comes last, so a body birdy writes reads back as the spec it came from.
const (
	chainActionRankClearCommunity      = 1
	chainActionRankClearLargeCommunity = 2
	chainActionRankAddCommunity        = 4
	chainActionRankPrepend             = 8
)

func chainActionRank(kind chainActionKind) int {
	switch kind {
	case chainActionClearCommunity:
		return chainActionRankClearCommunity
	case chainActionClearLargeCommunity:
		return chainActionRankClearLargeCommunity
	case chainActionAddCommunity:
		return chainActionRankAddCommunity
	case chainActionPrepend:
		return chainActionRankPrepend
	}
	return 0
}

func (d bgpTemplateDirection) hasChainInput() bool {
	return !d.Rules.empty()
}

func (r *builderRender) direction(channel bgpTemplateChannel, direction string, d bgpTemplateDirection) []string {
	prefix := builderChannelInput(channel.Family, direction)
	switch d.Mode {
	case directionModeUnset:
		if !d.empty() {
			r.problems.add(prefix+"_mode", "Choose how this direction filters before filling in its rules.")
		}
		return nil
	case directionModeNone, directionModeAll:
		if d.hasChainInput() || d.Filter != "" {
			r.problems.add(prefix+"_mode", "Rules and filters only apply to a chain or a named filter.")
			return nil
		}
		return []string{builderIndentChannel + direction + " " + d.Mode + ";"}
	case directionModeFilter:
		return r.filterDirection(channel.Family, direction, d)
	case directionModeChain:
		return r.chainDirection(channel.Family, direction, d)
	}
	r.problems.add(prefix+"_mode", "Choose one of the offered modes.")
	return nil
}

func (r *builderRender) filterDirection(family, direction string, d bgpTemplateDirection) []string {
	prefix := builderChannelInput(family, direction)
	if d.hasChainInput() {
		r.problems.add(prefix+"_mode", "Rules belong to a chain, not to a named filter.")
		return nil
	}
	offered := slices.ContainsFunc(r.catalog.filtersFor(family, direction), func(filter bgpTemplateFilter) bool { return filter.Name == d.Filter })
	if !offered {
		r.problems.add(prefix+"_filter", "Choose a filter the config declares once for this channel direction.")
		return nil
	}
	if message := r.readable(d.Filter); message != "" {
		r.problems.add(prefix+"_filter", message)
		return nil
	}
	return []string{builderIndentChannel + direction + " filter " + d.Filter + ";"}
}

func (r *builderRender) chainDirection(family, direction string, d bgpTemplateDirection) []string {
	body := r.chainBody(family, direction, d)
	if body == nil {
		return nil
	}
	lines := []string{builderIndentChannel + direction + " filter {"}
	for _, line := range body {
		lines = append(lines, builderIndentFilter+line)
	}
	return append(lines, builderIndentChannel+"};")
}

func (r *builderRender) chainBody(family, direction string, d bgpTemplateDirection) []string {
	codec := chainRulesCodec{
		catalog: r.catalog, file: r.file, localAS: r.localAS,
		family: family, direction: direction,
		field: builderChannelInput(family, direction) + "_chain_box",
	}
	body, ok := renderChainBody(&codec, d.Rules)
	r.problems = append(r.problems, codec.problems...)
	if !ok {
		return nil
	}
	return body
}

// renderChainBody writes one direction's canonical body, the marker that makes it
// birdy's own included: a form reads the rules back from a body that says so, and never
// from code an operator wrote by hand. Every refusal lands on the codec.
func renderChainBody(codec *chainRulesCodec, spec chainSpec) ([]string, bool) {
	body, ok := codec.render(spec)
	if !ok {
		return nil, false
	}
	return append([]string{configmap.InlineChainComment(codec.family, codec.direction)}, body...), true
}

type chainRulesCodec struct {
	catalog        bgpTemplateCatalog
	file           string
	localAS        string
	family         string
	direction      string
	field          string
	problems       builderProblems
	peerPrefixSets map[string]bool
}

func (c chainRulesCodec) prefixSetReadable(name string) bool {
	if c.peerPrefixSets != nil {
		return c.peerPrefixSets[name]
	}
	return c.catalog.prefixSetReadableFrom(c.file, name)
}

func (c *chainRulesCodec) refuse(at, message string) {
	c.problems.add(c.field, at+": "+message)
}

// chainRulePlan is one rendered rule or default with its copy lines still unexpanded,
// so the whole direction is measured before any action line is allocated.
type chainRulePlan struct {
	conditions string
	decision   chainRuleDecision
	statements []chainActionStatement
}

func (c *chainRulesCodec) render(spec chainSpec) ([]string, bool) {
	before := len(c.problems)
	rules := make([]chainRulePlan, 0, len(spec.Rules))
	for at, rule := range spec.Rules {
		rules = append(rules, c.renderRule(at+1, rule))
	}
	defaultRule := c.renderDefault(spec.Default)
	if len(c.problems) != before {
		return nil, false
	}
	if !c.withinPrependLimit(rules, defaultRule) {
		return nil, false
	}
	return expandChainPlans(rules, defaultRule), true
}

func expandChainPlans(rules []chainRulePlan, defaultRule chainRulePlan) []string {
	var lines []string
	for _, rule := range rules {
		lines = append(lines, expandChainRule(rule)...)
	}
	for _, statement := range defaultRule.statements {
		lines = append(lines, statement.expand()...)
	}
	return append(lines, string(defaultRule.decision)+";")
}

func expandChainRule(rule chainRulePlan) []string {
	if len(rule.statements) == 0 {
		return []string{"if " + rule.conditions + " then " + string(rule.decision) + ";"}
	}
	lines := []string{"if " + rule.conditions + " then {"}
	for _, statement := range rule.statements {
		for _, action := range statement.expand() {
			lines = append(lines, chainRuleIndent+action)
		}
	}
	return append(lines, chainRuleIndent+string(rule.decision)+";", "}")
}

func (c *chainRulesCodec) renderRule(number int, rule chainRule) chainRulePlan {
	at := fmt.Sprintf("Rule %d", number)
	switch {
	case rule.Decision != chainAccept && rule.Decision != chainReject:
		c.refuse(at, "choose accept or reject.")
	case rule.Decision == chainReject && len(rule.Actions) != 0:
		c.refuse(at, "a reject rule takes no actions.")
	}
	conditions := c.renderConditions(number, rule.Conditions, rule.Match)
	actions := c.renderActions(at, rule.Actions)
	return chainRulePlan{conditions: conditions, decision: rule.Decision, statements: actions}
}

// renderConditions wraps every condition in its own pair of parentheses, the only shape
// the reader can split at depth 0. One condition carries no connector: it decides
// nothing, and the reader answers all for it.
func (c *chainRulesCodec) renderConditions(number int, conditions []chainCondition, match chainMatch) string {
	at := fmt.Sprintf("Rule %d", number)
	if len(conditions) == 0 {
		c.refuse(at, "a rule needs at least one condition.")
		return ""
	}
	if match != chainMatchAll && match != chainMatchAny {
		c.refuse(at, "choose all or any.")
	}
	terms := make([]string, 0, len(conditions))
	for index, condition := range conditions {
		term, message := c.renderCondition(condition)
		if message != "" {
			c.refuse(fmt.Sprintf("%s, condition %d", at, index+1), message)
			continue
		}
		terms = append(terms, term)
	}
	connector := " && "
	if match == chainMatchAny && len(terms) > 1 {
		connector = " || "
	}
	return strings.Join(terms, connector)
}

func (c *chainRulesCodec) renderCondition(condition chainCondition) (string, string) {
	term, message := c.conditionTerm(condition)
	if message != "" {
		return "", message
	}
	if condition.Not {
		return "!(" + term + ")", ""
	}
	return "(" + term + ")", ""
}

func (c *chainRulesCodec) conditionTerm(condition chainCondition) (string, string) {
	switch condition.Kind {
	case chainConditionFunction:
		return c.functionCondition(condition.Text)
	case chainConditionPrefixSet:
		return c.prefixSetCondition(condition.Text)
	case chainConditionPrefixLength, chainConditionPathLength:
		return c.lengthCondition(condition)
	case chainConditionCommunity:
		return c.communityCondition(condition.Text)
	case chainConditionSource:
		return routeSourceCondition(condition.Sources)
	case chainConditionExpression:
		return condition.Text, builderExpressionProblem(condition.Text)
	default:
		return "", "choose a condition kind this channel direction takes."
	}
}

func (c *chainRulesCodec) functionCondition(name string) (string, string) {
	function, declared := c.catalog.function(name)
	if !declared || !function.Marker.Fits(c.family, c.direction) {
		return "", name + " is not a function declared once with no parameters and a bool result for this channel direction."
	}
	if message := c.readable(function.Name); message != "" {
		return "", message
	}
	return function.Name + "()", ""
}

func (c *chainRulesCodec) prefixSetCondition(name string) (string, string) {
	set, declared := c.catalog.prefixSet(name)
	if !declared || set.Family != c.family {
		return "", "choose a prefix set of the " + c.family + " family."
	}
	if !c.prefixSetReadable(set.Name) {
		return "", set.Name + " is not declared before this block."
	}
	return "net ~ " + set.Name, ""
}

func (c *chainRulesCodec) lengthCondition(condition chainCondition) (string, string) {
	limit, ok := chainConditionLengthLimit(condition.Kind, c.family)
	if !ok {
		return "", "choose a condition kind this channel direction takes."
	}
	if !slices.Contains(chainConditionOpChoices(), condition.Op) {
		return "", "choose one of the offered operators."
	}
	if message := builderNumberProblem(condition.Text, 0, limit, true); message != "" {
		return "", message
	}
	attribute := "net.len "
	if condition.Kind == chainConditionPathLength {
		attribute = "bgp_path.len "
	}
	return attribute + condition.Op + " " + condition.Text, ""
}

func (c *chainRulesCodec) renderDefault(d chainDefault) chainRulePlan {
	switch {
	case d.Decision != chainAccept && d.Decision != chainReject:
		c.refuse("Default", "choose accept or reject.")
	case d.Decision == chainReject && len(d.Actions) != 0:
		c.refuse("Default", "a reject default takes no actions.")
	}
	return chainRulePlan{decision: d.Decision, statements: c.renderActions("Default", d.Actions)}
}

type chainActionStatement struct {
	rank   int
	line   string
	copies int64
}

func (s chainActionStatement) expand() []string {
	lines := make([]string, 0, s.copies)
	for range s.copies {
		lines = append(lines, s.line)
	}
	return lines
}

func (c *chainRulesCodec) renderActions(at string, actions []chainAction) []chainActionStatement {
	statements := make([]chainActionStatement, 0, len(actions))
	stated := make(map[chainActionKind]bool, len(actions))
	for index, action := range actions {
		statement, message := c.actionStatement(action)
		if message == "" && stated[action.Kind] && !chainActionRepeats(action.Kind) {
			message = "this action stands at most once in a rule."
		}
		if message != "" {
			c.refuse(fmt.Sprintf("%s, action %d", at, index+1), message)
			continue
		}
		stated[action.Kind] = true
		statements = append(statements, statement)
	}
	return emittedChainActions(statements)
}

// emittedChainActions drops a prepend with zero copies, because its body states no
// action at all, then orders the rest the way the canonical body writes them.
func emittedChainActions(statements []chainActionStatement) []chainActionStatement {
	emitted := make([]chainActionStatement, 0, len(statements))
	for _, statement := range statements {
		if statement.copies > 0 {
			emitted = append(emitted, statement)
		}
	}
	slices.SortStableFunc(emitted, func(a, b chainActionStatement) int { return a.rank - b.rank })
	return emitted
}

// withinPrependLimit bounds the copy lines of the whole direction, not just one action,
// because every rule adds to the same filter body. Each count is compared with the
// bytes left before the multiplication, so an int64 count cannot wrap into a total
// that looks small. The indentation counted is the one the template writer adds.
func (c *chainRulesCodec) withinPrependLimit(rules []chainRulePlan, defaultRule chainRulePlan) bool {
	remaining := int64(maxRawConfig)
	for _, rule := range rules {
		if !c.chargePrependLines(rule.statements, len(builderIndentFilter)+len(chainRuleIndent), &remaining) {
			return false
		}
	}
	return c.chargePrependLines(defaultRule.statements, len(builderIndentFilter), &remaining)
}

func (c *chainRulesCodec) chargePrependLines(statements []chainActionStatement, indent int, remaining *int64) bool {
	for _, statement := range statements {
		if statement.rank != chainActionRankPrepend {
			continue
		}
		lineBytes := int64(indent + len(statement.line) + 1)
		if statement.copies > *remaining/lineBytes {
			c.problems.add(c.field, chainPrependLimitProblem)
			return false
		}
		*remaining -= statement.copies * lineBytes
	}
	return true
}

func (c *chainRulesCodec) actionStatement(action chainAction) (chainActionStatement, string) {
	if action.Kind == chainActionPrepend && c.direction != "export" {
		return chainActionStatement{}, "prepending applies to what we announce."
	}
	if !slices.Contains(chainActionKindChoices(c.direction), action.Kind) {
		return chainActionStatement{}, "choose an action this channel direction takes."
	}
	statement := chainActionStatement{rank: chainActionRank(action.Kind), copies: 1}
	switch action.Kind {
	case chainActionClearCommunity:
		statement.line = communityAttribute + ".empty;"
	case chainActionClearLargeCommunity:
		statement.line = communityLargeAttribute + ".empty;"
	case chainActionAddCommunity:
		line, message := c.communityActionLine(action.Text)
		if message != "" {
			return chainActionStatement{}, message
		}
		statement.line = line
	case chainActionPrepend:
		as, message := c.prependAS(action.Text)
		if message != "" {
			return chainActionStatement{}, message
		}
		if action.Number == chainMissingNumber {
			return chainActionStatement{}, chainNumberMissing
		}
		if action.Number < 0 {
			return chainActionStatement{}, chainNumberProblem
		}
		if action.Number > math.MaxUint32 {
			return chainActionStatement{}, fmt.Sprintf("enter a number between 0 and %d.", int64(math.MaxUint32))
		}
		statement.line, statement.copies = "bgp_path.prepend("+as+");", action.Number
	}
	return statement, ""
}

func chainActionRepeats(kind chainActionKind) bool {
	return kind == chainActionAddCommunity
}

func (c *chainRulesCodec) communityActionLine(value string) (string, string) {
	if community, ok := c.catalog.community(value); ok {
		if message := c.readable(value); message != "" {
			return "", message
		}
		return community.Attribute + ".add(" + value + ");", ""
	}
	if match := builderStandardTagPattern.FindStringSubmatch(value); match != nil {
		return communityStatement(communityAttribute, builderMaxStandard, match[1:])
	}
	if match := builderLargeTagPattern.FindStringSubmatch(value); match != nil {
		return communityStatement(communityLargeAttribute, builderMaxASN, match[1:])
	}
	if strings.HasPrefix(value, "(") {
		return tupleTagStatement(value)
	}
	return "", "not a named community of the config, nor a literal a:b or a:b:c, nor a tuple like (65000, 666)."
}

func (c *chainRulesCodec) prependAS(text string) (string, string) {
	if text == "" {
		if c.localAS == "" {
			return "", "Enter the AS to prepend, or set the local AS above."
		}
		text = c.localAS
	}
	if message := builderASProblem(text); message != "" {
		return "", message
	}
	return text, ""
}

func (c *chainRulesCodec) readable(name string) string {
	return builderReadableProblem(c.catalog, c.file, name)
}

// builderExpressionProblem keeps a raw entry to one expression: a statement
// separator, a comment or a stray brace would let it end the condition it is written
// into. Braces stay legal inside a set literal such as [ 192.0.2.0/24{24,28} ].
func builderExpressionProblem(expression string) string {
	if expression == "" {
		return "enter a BIRD expression."
	}
	tokens, diagnostics := birdcfg.LexConfigText("chain expression", expression)
	if len(diagnostics) != 0 {
		return "the expression does not read as BIRD code."
	}
	if strings.ContainsAny(expression, "\r\n") {
		return "the expression must fit on one line."
	}
	var open []string
	for _, token := range tokens {
		for _, trivia := range token.Leading {
			if trivia.Kind != birdcfg.TriviaWhitespace {
				return "the expression must not contain a comment."
			}
		}
		if token.Text == ";" {
			return "the expression must be one condition, without ;."
		}
		if token.Text == "{" && !slices.Contains(open, "]") {
			return "braces in an expression belong inside [ ]."
		}
		var ok bool
		open, ok = chainDelimiterStep(open, token.Text)
		if !ok {
			return "the parentheses, brackets or braces of the expression do not match."
		}
	}
	if len(open) != 0 {
		return "the parentheses, brackets or braces of the expression do not match."
	}
	return ""
}

// tupleTagStatement takes the tuple a policy's community fields take, so one spelling
// of a literal works in both places.
func tupleTagStatement(tag string) (string, string) {
	value, problem := adaptiveCommunityTuple(tag)
	if problem != "" {
		return "", problem
	}
	fields := []string{strconv.FormatInt(value.A, 10), strconv.FormatInt(value.B, 10)}
	if !value.Large {
		return communityStatement(communityAttribute, builderMaxStandard, fields)
	}
	return communityStatement(communityLargeAttribute, builderMaxASN, append(fields, strconv.FormatInt(value.C, 10)))
}

func communityStatement(attribute string, limit int64, fields []string) (string, string) {
	for _, field := range fields {
		if builderNumberProblem(field, 0, limit, false) != "" {
			return "", fmt.Sprintf("each field is a number from 0 to %d.", limit)
		}
	}
	return attribute + ".add((" + strings.Join(fields, ", ") + "));", ""
}
