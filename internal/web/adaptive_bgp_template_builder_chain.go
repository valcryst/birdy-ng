package web

import (
	"fmt"
	"math"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

const (
	chainPrependLimitProblem = "The generated prepend statements exceed the config editor’s size limit."
	chainNumberProblem       = "enter a whole number."
	chainNumberMissing       = "enter how many copies to prepend."
	chainScalarNumberProblem = "enter a number from 0 to 4294967295. A change like bgp_med + 10 also works."
)

const chainRuleIndent = "  "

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
	offered := slices.ContainsFunc(r.catalog.filtersFor(family), func(filter bgpTemplateFilter) bool { return filter.Name == d.Filter })
	if !offered {
		r.problems.add(prefix+"_filter", "Choose a filter the config declares once for this address family.")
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
	body, ok := codec.render(d.Rules)
	r.problems = append(r.problems, codec.problems...)
	if !ok {
		return nil
	}
	return body
}

type chainRulesCodec struct {
	catalog   bgpTemplateCatalog
	file      string
	localAS   string
	family    string
	direction string
	field     string
	pipe      bool
	// actions overrides the direction as the set of actions the rules may use.
	actions          string
	namedFilter      bool
	validationTables []configmap.TableDeclaration
	problems         builderProblems
	peerSymbols      map[string]bool
}

func (c chainRulesCodec) chainSymbolReadable(name string) bool {
	if c.peerSymbols != nil {
		return c.peerSymbols[name]
	}
	return c.catalog.chainSymbolReadableFrom(c.file, name)
}

func (c *chainRulesCodec) refuse(at, message string) {
	c.problems.add(c.field, at+": "+message)
}

// chainRulePlan is one rendered rule or default with its copy lines still unexpanded,
// so the whole direction is measured before any action line is allocated.
type chainRulePlan struct {
	conditions string
	decision   chainRuleDecision
	message    string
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
	if !c.withinActionLimit(rules, defaultRule) {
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
	return append(lines, defaultRule.verdict())
}

func expandChainRule(rule chainRulePlan) []string {
	if rule.conditions == "" {
		var lines []string
		for _, statement := range rule.statements {
			lines = append(lines, statement.expand()...)
		}
		return lines
	}
	if len(rule.statements) == 0 {
		return []string{"if " + rule.conditions + " then " + rule.verdict()}
	}
	lines := []string{"if " + rule.conditions + " then {"}
	for _, statement := range rule.statements {
		for _, action := range statement.expand() {
			lines = append(lines, chainRuleIndent+action)
		}
	}
	if rule.decision != chainContinue {
		lines = append(lines, chainRuleIndent+rule.verdict())
	}
	return append(lines, "}")
}

func (p chainRulePlan) verdict() string {
	text := string(p.decision)
	if p.message != "" {
		text += " " + p.message
	}
	return text + ";"
}

func (c *chainRulesCodec) renderLogMessage(at, expression string, text *string) string {
	if text != nil && *text != "" {
		if strings.ContainsAny(*text, "\"\r\n\x00") {
			c.refuse(at, "a log message cannot contain double quotes, line breaks or NUL.")
			return ""
		}
		expression = "\"" + *text + "\""
	}
	if expression != "" {
		if !c.namedFilter {
			c.refuse(at, "a log message is not available here.")
		} else if problem := builderExpressionProblem(expression); problem != "" {
			c.refuse(at, problem)
		}
	}
	return expression
}

func (c *chainRulesCodec) renderRule(number int, rule chainRule) chainRulePlan {
	at := fmt.Sprintf("Rule %d", number)
	switch {
	case rule.Decision == chainContinue && c.namedFilter:
		if len(rule.Actions) == 0 {
			c.refuse(at, "add an action, or choose accept or reject.")
		}
		if rule.Message != "" || rule.LogText != nil && *rule.LogText != "" {
			c.refuse(at, "a log message needs accept or reject.")
		}
	case rule.Decision != chainAccept && rule.Decision != chainReject:
		c.refuse(at, "choose accept or reject.")
	case rule.Decision == chainReject && len(rule.Actions) != 0 && !c.namedFilter:
		c.refuse(at, "a reject rule takes no actions.")
	}
	var conditions string
	if always := len(rule.Conditions) == 0 && rule.Decision == chainContinue && c.namedFilter; !always {
		conditions = c.renderConditions(number, rule.Conditions, rule.Match)
	}
	actions := c.renderActions(at, chainRulePrefix(filterRulesPrefix, number-1), rule.Actions)
	message := c.renderLogMessage(at, rule.Message, rule.LogText)
	return chainRulePlan{conditions: conditions, decision: rule.Decision, message: message, statements: actions}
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
	case chainConditionPrefix:
		if !(c.pipe || c.namedFilter) || !slices.Contains([]string{"=", "!="}, condition.Op) {
			return "", "choose a prefix comparison."
		}
		if err := pipePrefixProblem(condition.Text, c.family); err != nil {
			return "", err.Error()
		}
		return "net " + condition.Op + " " + condition.Text, ""
	case chainConditionPathPattern:
		return pathPatternCondition(condition.Text)
	case chainConditionPathSet:
		return c.pathSetCondition("bgp_path", condition.Text)
	case chainConditionASPosition:
		return c.asPositionCondition(condition)
	case chainConditionPrefixLength, chainConditionPathLength:
		return c.lengthCondition(condition)
	case chainConditionCommunity:
		return c.communityCondition(condition.Text)
	case chainConditionSource:
		return routeSourceCondition(condition.Sources)
	case chainConditionROA, chainConditionASPA:
		return c.validationCondition(condition)
	case chainConditionExpression:
		return condition.Text, builderExpressionProblem(condition.Text)
	default:
		return "", "choose a condition kind this channel direction takes."
	}
}

func (c *chainRulesCodec) functionCondition(name string) (string, string) {
	function, declared := c.catalog.function(name)
	if !declared || !c.namedFilter && !configmap.PolicyFamilyFits(function.Family, c.family) {
		return "", name + " is not a function declared once with no parameters and a bool result for this address family."
	}
	if message := c.readable(function.Name); message != "" {
		return "", message
	}
	return function.Name + "()", ""
}

func (c *chainRulesCodec) prefixSetCondition(name string) (string, string) {
	set, declared := c.catalog.prefixSet(name)
	if !declared || !c.namedFilter && set.Family != c.family {
		return "", "choose a prefix set of the " + c.family + " family."
	}
	if !c.chainSymbolReadable(set.Name) {
		return "", set.Name + " is not declared before this block."
	}
	return "net ~ " + set.Name, ""
}

func (c *chainRulesCodec) lengthCondition(condition chainCondition) (string, string) {
	limit, ok := c.conditionLengthLimit(condition.Kind)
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
	case d.Decision == chainReject && len(d.Actions) != 0 && !c.namedFilter:
		c.refuse("Default", "a reject default takes no actions.")
	}
	message := c.renderLogMessage("Default", d.Message, d.LogText)
	return chainRulePlan{decision: d.Decision, message: message, statements: c.renderActions("Default", filterRulesPrefix+"_default", d.Actions)}
}

type chainActionStatement struct {
	kind   chainActionKind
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

func (c *chainRulesCodec) renderActions(at, prefix string, actions []chainAction) []chainActionStatement {
	statements := make([]chainActionStatement, 0, len(actions))
	stated := make(map[chainActionKind]bool, len(actions))
	for index, action := range actions {
		statement, message := c.actionStatement(action)
		if message == "" && stated[action.Kind] && action.Kind.communityMethod() == "" && action.Kind != chainActionCall && !c.namedFilter {
			message = "this action stands at most once in a rule."
		}
		if message != "" {
			if _, community := filterCommunityKind(action.Kind); c.namedFilter && (community || action.Kind == chainActionCall) {
				c.problems.add(chainActionOperandField(prefix, index), message)
			} else {
				c.refuse(fmt.Sprintf("%s, action %d", at, index+1), message)
			}
			continue
		}
		stated[action.Kind] = true
		if statement.copies > 0 {
			statements = append(statements, statement)
		}
	}
	return statements
}

// Bound action text across the direction before expanding any prepend copies.
func (c *chainRulesCodec) withinActionLimit(rules []chainRulePlan, defaultRule chainRulePlan) bool {
	remaining := int64(maxRawConfig)
	for _, rule := range rules {
		if !c.chargeActionLines(rule.statements, len(builderIndentFilter)+len(chainRuleIndent), &remaining) {
			return false
		}
	}
	return c.chargeActionLines(defaultRule.statements, len(builderIndentFilter), &remaining)
}

func (c *chainRulesCodec) chargeActionLines(statements []chainActionStatement, indent int, remaining *int64) bool {
	for _, statement := range statements {
		lineBytes := int64(indent + len(statement.line) + 1)
		if statement.copies > *remaining/lineBytes {
			message := "The generated actions exceed the config editor’s size limit."
			if statement.kind == chainActionPrepend {
				message = chainPrependLimitProblem
			}
			c.problems.add(c.field, message)
			return false
		}
		*remaining -= statement.copies * lineBytes
	}
	return true
}

func (c *chainRulesCodec) actionStatement(action chainAction) (chainActionStatement, string) {
	direction := c.direction
	if c.namedFilter {
		if community, ok := filterCommunityKind(action.Kind); ok {
			line, problem := community.statement(action.Text)
			return chainActionStatement{kind: action.Kind, line: line, copies: 1}, problem
		}
		direction = filterRulesPrefix
	} else if c.actions != "" {
		direction = c.actions
	} else if c.pipe {
		direction = "pipe"
	}
	if !slices.Contains(chainActionKindChoices(direction), action.Kind) {
		return chainActionStatement{}, chainActionDirectionProblem(action.Kind)
	}
	statement := chainActionStatement{kind: action.Kind, copies: 1}
	var problem string
	switch action.Kind {
	case chainActionClearCommunity:
		statement.line = communityAttribute + ".empty;"
	case chainActionClearLargeCommunity:
		statement.line = communityLargeAttribute + ".empty;"
	case chainActionAddCommunity, chainActionDeleteCommunity:
		statement.line, problem = c.communityActionLine(action)
	case chainActionPrepend:
		statement.line, statement.copies, problem = c.prependActionLine(action)
	case chainActionCall:
		statement.line, problem = callActionLine(action.Text)
	case chainActionSourceAddress:
		statement.line, problem = c.sourceAddressLine(action.Text)
	default:
		statement.line, problem = scalarActionLine(action)
	}
	return statement, problem
}

func chainActionDirectionProblem(kind chainActionKind) string {
	switch kind {
	case chainActionLocalPref:
		return "local preference applies to what we accept."
	case chainActionPreference:
		return "route preference applies to what we accept."
	case chainActionMED:
		return "MED applies to what we announce."
	case chainActionPrepend:
		return "prepending applies to what we announce."
	}
	return "choose an action this channel direction takes."
}

func callActionLine(text string) (string, string) {
	const problem = "enter one function call like my_function(100), without ;."
	if builderExpressionProblem(text) != "" {
		return "", problem
	}
	line := text + ";"
	file, diagnostics := birdcfg.ParseFile("filter call", adaptivePolicyRuleWrapHead+line+adaptivePolicyRuleWrapTail)
	if len(diagnostics) != 0 || len(file.Nodes) != 1 || len(file.Nodes[0].Body) != 1 {
		return "", problem
	}
	node := file.Nodes[0].Body[0]
	call, ok := node.Expr.(*birdcfg.ExprCall)
	if !ok || node.Kind != birdcfg.NodeStatement || len(node.Head) != 0 {
		return "", problem
	}
	if _, named := call.Callee.(*birdcfg.ExprIdent); !named {
		return "", problem
	}
	return line, ""
}

func (c *chainRulesCodec) sourceAddressLine(text string) (string, string) {
	addr, err := netip.ParseAddr(text)
	switch {
	case err != nil && !birdc.SymbolName(text):
		return "", "enter one of the router's own IP addresses, or a define."
	case err == nil && addr.Is4() != (c.family == "ipv4"):
		return "", "the source address must match the " + c.family + " channel."
	}
	return krtSourceAddress + " = " + text + ";", ""
}

const krtSourceAddress = "krt_prefsrc"

var chainRelativeValuePattern = regexp.MustCompile(`^([a-z_]+)\s*([+-])\s*([A-Za-z_][A-Za-z0-9_]*|[0-9]+)$`)

// relativeScalarValue takes a change of the attribute itself, nothing else: any other
// text in the number field is more likely a typo than an expression.
func relativeScalarValue(kind chainActionKind, text string) (string, bool) {
	match := chainRelativeValuePattern.FindStringSubmatch(text)
	if match == nil || match[1] != kind.scalarAttribute() {
		return "", false
	}
	if !builderSymbolPattern.MatchString(match[3]) && builderNumberProblem(match[3], 0, math.MaxUint32, false) != "" {
		return "", false
	}
	return strings.Join(match[1:], " "), true
}

func scalarActionLine(action chainAction) (string, string) {
	if value, ok := relativeScalarValue(action.Kind, action.Text); ok {
		return action.Kind.scalarAttribute() + " = " + value + ";", ""
	}
	if action.Number < 0 || action.Number > math.MaxUint32 {
		return "", chainScalarNumberProblem
	}
	return action.Kind.scalarAttribute() + " = " + strconv.FormatInt(action.Number, 10) + ";", ""
}

func (c *chainRulesCodec) communityActionLine(action chainAction) (string, string) {
	attribute, operand, problem := c.communityOperand(action.Text,
		"not a named community of the config, nor a literal a:b or a:b:c, nor a tuple like (65000, 666).")
	if problem != "" {
		return "", problem
	}
	return attribute + "." + action.Kind.communityMethod() + "(" + operand + ");", ""
}

func (c *chainRulesCodec) prependActionLine(action chainAction) (string, int64, string) {
	as, message := c.prependAS(action.Text)
	if message != "" {
		return "", 0, message
	}
	switch {
	case action.Number == chainMissingNumber:
		return "", 0, chainNumberMissing
	case action.Number < 0:
		return "", 0, chainNumberProblem
	case action.Number > math.MaxUint32:
		return "", 0, fmt.Sprintf("enter a number between 0 and %d.", int64(math.MaxUint32))
	}
	return "bgp_path.prepend(" + as + ");", action.Number, ""
}

func (c *chainRulesCodec) prependAS(text string) (string, string) {
	if text == "" {
		if c.pipe || c.namedFilter {
			return "", "Enter the AS to prepend."
		}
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
	return chainExpressionProblem(expression, "expression")
}

func chainExpressionProblem(expression, subject string) string {
	if strings.TrimSpace(expression) == "" {
		return "enter a BIRD " + subject + "."
	}
	tokens, diagnostics := birdcfg.LexConfigText("chain "+subject, expression)
	if len(diagnostics) != 0 {
		return "the " + subject + " does not read as BIRD code."
	}
	if strings.ContainsAny(expression, "\r\n") {
		return "the " + subject + " must fit on one line."
	}
	var open []string
	for _, token := range tokens {
		if token.HasComment() {
			return "the " + subject + " must not contain a comment."
		}
		if token.Text == ";" {
			return "the " + subject + " must be one condition, without ;."
		}
		if token.Text == "{" && !slices.Contains(open, "]") {
			return "braces in the " + subject + " belong inside [ ]."
		}
		var ok bool
		open, ok = chainDelimiterStep(open, token.Text)
		if !ok {
			return "the parentheses, brackets or braces of the " + subject + " do not match."
		}
	}
	if len(open) != 0 {
		return "the parentheses, brackets or braces of the " + subject + " do not match."
	}
	return ""
}
