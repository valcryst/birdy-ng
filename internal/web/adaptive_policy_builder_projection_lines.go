package web

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/store"
)

// Patterns match both the filter and the function spelling of a verdict; the
// verification render decides which one the block really is.
const (
	projectionSymbol    = `(` + birdc.SymbolNamePattern + `)`
	projectionCommunity = `(\([0-9]+, [0-9]+(?:, [0-9]+)?\)|` + birdc.SymbolNamePattern + `)`
	projectionAnyRoute  = `(0\.0\.0\.0/0|::/0)`
	projectionAttribute = `(bgp_community|bgp_large_community)`
	projectionReject    = `(?:reject(?: "[^"]*")?;|return false;)`
	projectionAccept    = `(?:accept;|return true;)`
	projectionLengths   = `net\.len [<>] [0-9]+(?: \|\| net\.len [<>] [0-9]+)*`
)

type projectedFacts struct {
	defaultRoute string
	anyRoute     string
	hostBits     int

	bogonSet, allowSet, originSet, bogonASSet string
	asPathLen                                 int
	ownASN                                    int64
	rejectOwnASN                              bool
	acceptBlackhole                           bool
	rov, roaTable, rovLogTag                  string
	minLen, maxLen                            int
	localPref                                 int64

	clearStandard, clearLarge bool
	removes, adds, matches    []string

	announceSet        string
	announceDefault    bool
	announceEverything bool
	permitCommunities  []string

	accepted bool
}

type projectionRule struct {
	pattern *regexp.Regexp
	apply   func(f *projectedFacts, m []string, c *projectionCursor) error
}

type projectionCursor struct {
	lines []string
	at    int
}

func (c *projectionCursor) peek() (string, bool) {
	if c.at >= len(c.lines) {
		return "", false
	}
	return c.lines[c.at], true
}

func (c *projectionCursor) done() bool { return c.at >= len(c.lines) }

func (c *projectionCursor) take(pattern *regexp.Regexp) ([]string, bool) {
	line, ok := c.peek()
	if !ok {
		return nil, false
	}
	m := pattern.FindStringSubmatch(line)
	if m == nil {
		return nil, false
	}
	c.at++
	return m, true
}

func (c *projectionCursor) expect(pattern *regexp.Regexp, what string) ([]string, error) {
	if m, ok := c.take(pattern); ok {
		return m, nil
	}
	return nil, c.unsupported("expected " + what)
}

func (c *projectionCursor) unsupported(detail string) error {
	if line, ok := c.peek(); ok {
		return fmt.Errorf("line %d %q: %s", c.at+1, line, detail)
	}
	return errors.New("the body ends early: " + detail)
}

func (c *projectionCursor) takeRule(f *projectedFacts, rule projectionRule) (bool, error) {
	m, ok := c.take(rule.pattern)
	if !ok {
		return false, nil
	}
	return true, rule.apply(f, m, c)
}

func (c *projectionCursor) runRules(f *projectedFacts, rules []projectionRule, stop func() bool) error {
	for !c.done() && !stop() {
		line, _ := c.peek()
		rule, ok := findProjectionRule(rules, line)
		if !ok {
			return c.unsupported("no builder rule writes this line; hand-written source stays as it is")
		}
		if _, err := c.takeRule(f, rule); err != nil {
			return err
		}
	}
	return nil
}

func findProjectionRule(rules []projectionRule, line string) (projectionRule, bool) {
	for _, rule := range rules {
		if rule.pattern.MatchString(line) {
			return rule, true
		}
	}
	return projectionRule{}, false
}

func projectionLine(body string) *regexp.Regexp { return regexp.MustCompile("^" + body + "$") }

func setProjectedOnce(target *string, value, what string) error {
	if *target != "" && *target != value {
		return errors.New(what + " is written twice, which the builder cannot express")
	}
	*target = value
	return nil
}

func setProjectedNumber(target *int, text, what string) error {
	number, err := strconv.Atoi(text)
	if err != nil {
		return fmt.Errorf("%s %q is not a number: %w", what, text, err)
	}
	if *target != 0 {
		return errors.New(what + " is written twice, which the builder cannot express")
	}
	*target = number
	return nil
}

func projectionStringRule(pattern string, apply func(f *projectedFacts, m []string) error) projectionRule {
	return projectionRule{
		pattern: projectionLine(pattern),
		apply:   func(f *projectedFacts, m []string, _ *projectionCursor) error { return apply(f, m) },
	}
}

func projectionActionRules(indent string) []projectionRule {
	return []projectionRule{
		projectionStringRule(indent+`bgp_community\.empty;`, func(f *projectedFacts, _ []string) error {
			f.clearStandard = true
			return nil
		}),
		projectionStringRule(indent+`bgp_large_community\.empty;`, func(f *projectedFacts, _ []string) error {
			f.clearLarge = true
			return nil
		}),
		projectionStringRule(indent+projectionAttribute+`\.delete\(`+projectionCommunity+`\);`, func(f *projectedFacts, m []string) error {
			f.removes = append(f.removes, m[2])
			return nil
		}),
		projectionStringRule(indent+projectionAttribute+`\.add\(`+projectionCommunity+`\);`, func(f *projectedFacts, m []string) error {
			f.adds = append(f.adds, m[2])
			return nil
		}),
	}
}

var (
	projectionBogonRule = projectionStringRule(`\tif net ~ `+projectionSymbol+` then `+projectionReject, func(f *projectedFacts, m []string) error {
		return setProjectedOnce(&f.bogonSet, m[1], "the bogon prefix set")
	})
	projectionAcceptRule = projectionStringRule(`\t`+projectionAccept, func(f *projectedFacts, _ []string) error {
		f.accepted = true
		return nil
	})
	projectionExportAcceptRule = projectionStringRule(`\t\t`+projectionAccept, func(f *projectedFacts, _ []string) error {
		f.accepted = true
		return nil
	})
	projectionActionsFlat   = projectionActionRules(`\t`)
	projectionActionsInside = projectionActionRules(`\t\t`)
	projectionImportRules   = append(projectionImportOnlyRules(), projectionActionsFlat...)
)

func projectionImportOnlyRules() []projectionRule {
	return []projectionRule{
		projectionStringRule(`\tif net = `+projectionAnyRoute+` then `+projectionReject, func(f *projectedFacts, m []string) error {
			f.anyRoute = m[1]
			return setProjectedOnce(&f.defaultRoute, "reject", "the default route mode")
		}),
		projectionStringRule(`\tif net != `+projectionAnyRoute+` then `+projectionReject+`\t# only the default route is accepted`, func(f *projectedFacts, m []string) error {
			f.anyRoute = m[1]
			return setProjectedOnce(&f.defaultRoute, "only", "the default route mode")
		}),
		projectionStringRule(`\t# the default route is accepted like any other prefix`, func(f *projectedFacts, _ []string) error {
			return setProjectedOnce(&f.defaultRoute, "accept", "the default route mode")
		}),
		projectionBogonRule,
		projectionStringRule(`\tif `+projectionCommunity+` ~ `+projectionAttribute+` then `+projectionReject, func(f *projectedFacts, m []string) error {
			f.matches = append(f.matches, m[1])
			return nil
		}),
		projectionStringRule(`\tif ! \(net ~ `+projectionSymbol+`\) then `+projectionReject+`\t# not in `+projectionSymbol, func(f *projectedFacts, m []string) error {
			return setProjectedSet(&f.allowSet, m, "the accept-only set")
		}),
		projectionStringRule(`\tif ! \(bgp_path\.last ~ `+projectionSymbol+`\) then `+projectionReject+`\t# origin AS not in `+projectionSymbol, func(f *projectedFacts, m []string) error {
			return setProjectedSet(&f.originSet, m, "the origin AS set")
		}),
		projectionStringRule(`\tif bgp_path\.len > ([0-9]+) then `+projectionReject, func(f *projectedFacts, m []string) error {
			return setProjectedNumber(&f.asPathLen, m[1], "the AS path limit")
		}),
		projectionStringRule(`\tif bgp_path ~ \[([0-9]+)\] then `+projectionReject, func(f *projectedFacts, m []string) error {
			asn, err := strconv.ParseInt(m[1], 10, 64)
			if err != nil || f.rejectOwnASN {
				return errors.New("the own AS check is unreadable or written twice")
			}
			f.ownASN, f.rejectOwnASN = asn, true
			return nil
		}),
		projectionStringRule(`\tif bgp_path ~ `+projectionSymbol+` then `+projectionReject, func(f *projectedFacts, m []string) error {
			return setProjectedOnce(&f.bogonASSet, m[1], "the reserved AS set")
		}),
		{pattern: projectionLine(`\tif \(65535, 666\) ~ bgp_community then \{`), apply: applyProjectedBlackhole},
		projectionStringRule(`\tif roa_check\(`+projectionSymbol+`, net, bgp_path\.last\) = ROA_INVALID then `+projectionReject, func(f *projectedFacts, m []string) error {
			f.roaTable = m[1]
			return setProjectedOnce(&f.rov, "reject", "the ROV mode")
		}),
		projectionStringRule(`\tif (`+projectionLengths+`) then `+projectionReject, func(f *projectedFacts, m []string) error {
			return setProjectedLengths(f, m[1])
		}),
		projectionStringRule(`\tif net != `+projectionAnyRoute+` && \((`+projectionLengths+`)\) then `+projectionReject, func(f *projectedFacts, m []string) error {
			f.anyRoute = m[1]
			return setProjectedLengths(f, m[2])
		}),
		projectionStringRule(`\tbgp_local_pref = ([0-9]+);`, func(f *projectedFacts, m []string) error {
			pref, err := strconv.ParseInt(m[1], 10, 64)
			if err != nil || f.localPref != 0 {
				return errors.New("the local preference is unreadable or written twice")
			}
			f.localPref = pref
			return nil
		}),
		projectionStringRule(`\tif roa_check\(`+projectionSymbol+`, net, bgp_path\.last\) = ROA_INVALID then `+projectionAttribute+`\.add\(`+projectionCommunity+`\);`, applyProjectedROALog),
		projectionAcceptRule,
	}
}

func setProjectedSet(target *string, m []string, what string) error {
	if m[1] != m[2] {
		return errors.New(what + " names two sets in one line")
	}
	return setProjectedOnce(target, m[1], what)
}

func setProjectedLengths(f *projectedFacts, condition string) error {
	if f.minLen != 0 || f.maxLen != 0 {
		return errors.New("the prefix length window is written twice")
	}
	for _, part := range strings.Split(condition, " || ") {
		var operator string
		var bound int
		if _, err := fmt.Sscanf(part, "net.len %s %d", &operator, &bound); err != nil {
			return fmt.Errorf("the prefix length condition %q is unreadable: %w", part, err)
		}
		target := &f.minLen
		if operator == ">" {
			target = &f.maxLen
		}
		if *target != 0 {
			return errors.New("the prefix length window repeats a bound")
		}
		*target = bound
	}
	return nil
}

var (
	projectionBlackholeHost = projectionLine(`\t\tif net\.len != ([0-9]+) then ` + projectionReject)
	projectionBlackholeSink = projectionLine(`\t\tdest = RTD_BLACKHOLE;`)
	projectionBlackholeDone = projectionLine(`\t\t` + projectionAccept)
	projectionBlockClose    = projectionLine(`\t\}`)
)

func applyProjectedBlackhole(f *projectedFacts, _ []string, c *projectionCursor) error {
	host, err := c.expect(projectionBlackholeHost, "the host-route check of a blackhole request")
	if err != nil {
		return err
	}
	bits, err := strconv.Atoi(host[1])
	if err != nil || f.acceptBlackhole {
		return errors.New("the blackhole request is unreadable or written twice")
	}
	for _, step := range []struct {
		pattern *regexp.Regexp
		what    string
	}{
		{projectionBlackholeSink, "dest = RTD_BLACKHOLE;"},
		{projectionBlackholeDone, "the verdict of a blackhole request"},
		{projectionBlockClose, "the closing brace of the blackhole request"},
	} {
		if _, err := c.expect(step.pattern, step.what); err != nil {
			return err
		}
	}
	f.acceptBlackhole, f.hostBits = true, bits
	return nil
}

// The renderer writes the delete for the log tag, so it is no remove entry of the
// operator's.
func applyProjectedROALog(f *projectedFacts, m []string) error {
	tag := m[3]
	last := len(f.removes) - 1
	if last < 0 || f.removes[last] != tag {
		return errors.New("the log-only ROV tag is not preceded by the delete of the same community")
	}
	f.removes = f.removes[:last]
	f.roaTable, f.rovLogTag = m[1], tag
	return setProjectedOnce(&f.rov, "log", "the ROV mode")
}

// Line order is not checked here: the verification render fails on any line that
// sits where the builder would not put it.
func parseProjectedBody(lines []string, direction string) (projectedFacts, error) {
	if direction == store.DirExport {
		return parseProjectedExport(lines)
	}
	var f projectedFacts
	c := &projectionCursor{lines: lines}
	if err := c.runRules(&f, projectionImportRules, func() bool { return f.accepted }); err != nil {
		return projectedFacts{}, err
	}
	if !f.accepted {
		return projectedFacts{}, errors.New("the body does not end in the accept verdict")
	}
	if !c.done() {
		return projectedFacts{}, c.unsupported("a statement follows the final verdict")
	}
	return f, nil
}

var (
	projectionExportNote     = projectionStringRule(`\t# `+projectionSymbol+` is empty, so it permits nothing yet`, setProjectedNote)
	projectionExportNoPermit = projectionLine(`\t` + projectionReject + `\t# this policy names no route to announce`)
	projectionExportBranch   = projectionLine(`\tif (.+) then \{`)
	projectionExportClosing  = projectionLine(`\t` + projectionReject + `\t# not permitted by this policy`)
	projectionPermitSet      = regexp.MustCompile(`^net ~ ` + projectionSymbol + `$`)
	projectionPermitDefault  = regexp.MustCompile(`^net = ` + projectionAnyRoute + `$`)
	projectionPermitMarker   = regexp.MustCompile(`^` + projectionCommunity + ` ~ ` + projectionAttribute + `$`)
)

func setProjectedNote(f *projectedFacts, m []string) error {
	return setProjectedOnce(&f.announceSet, m[1], "the announced prefix set")
}

func parseProjectedExport(lines []string) (projectedFacts, error) {
	var f projectedFacts
	c := &projectionCursor{lines: lines}
	if _, err := c.takeRule(&f, projectionBogonRule); err != nil {
		return projectedFacts{}, err
	}
	if everything, ok := parseProjectedEverything(f, c); ok {
		return everything, nil
	}
	for {
		noted, err := c.takeRule(&f, projectionExportNote)
		if err != nil {
			return projectedFacts{}, err
		}
		if !noted {
			break
		}
	}
	if err := parseProjectedPermits(&f, c); err != nil {
		return projectedFacts{}, err
	}
	if !c.done() {
		return projectedFacts{}, c.unsupported("a statement follows the closing reject")
	}
	return f, nil
}

// A failed try leaves the cursor where it found it.
func parseProjectedEverything(f projectedFacts, c *projectionCursor) (projectedFacts, bool) {
	trial, start := f, c.at
	rules := append(append([]projectionRule{}, projectionActionsFlat...), projectionAcceptRule)
	if err := c.runRules(&trial, rules, func() bool { return trial.accepted }); err != nil || !trial.accepted || !c.done() {
		c.at = start
		return projectedFacts{}, false
	}
	trial.announceEverything = true
	return trial, true
}

func parseProjectedPermits(f *projectedFacts, c *projectionCursor) error {
	if _, ok := c.take(projectionExportNoPermit); ok {
		return nil
	}
	branch, err := c.expect(projectionExportBranch, "the permit branch, or the reject that names no route to announce")
	if err != nil {
		return err
	}
	if err := parseProjectedConditions(f, branch[1]); err != nil {
		return err
	}
	rules := append(append([]projectionRule{}, projectionActionsInside...), projectionExportAcceptRule)
	if err := c.runRules(f, rules, func() bool { return f.accepted }); err != nil {
		return err
	}
	if !f.accepted {
		return errors.New("the permit branch does not end in the accept verdict")
	}
	if _, err := c.expect(projectionBlockClose, "the closing brace of the permit branch"); err != nil {
		return err
	}
	_, err = c.expect(projectionExportClosing, "the closing reject of an export policy")
	return err
}

func parseProjectedConditions(f *projectedFacts, text string) error {
	conditions := strings.Split(text, " || ")
	for _, condition := range conditions {
		if len(conditions) > 1 {
			inner, wrapped := strings.CutPrefix(condition, "(")
			inner, closed := strings.CutSuffix(inner, ")")
			if !wrapped || !closed {
				return fmt.Errorf("permit condition %q is not parenthesised", condition)
			}
			condition = inner
		}
		if err := parseProjectedCondition(f, condition); err != nil {
			return err
		}
	}
	return nil
}

func parseProjectedCondition(f *projectedFacts, condition string) error {
	if m := projectionPermitDefault.FindStringSubmatch(condition); m != nil {
		f.announceDefault, f.anyRoute = true, m[1]
		return nil
	}
	if m := projectionPermitSet.FindStringSubmatch(condition); m != nil {
		return setProjectedOnce(&f.announceSet, m[1], "the announced prefix set")
	}
	if m := projectionPermitMarker.FindStringSubmatch(condition); m != nil {
		f.permitCommunities = append(f.permitCommunities, m[1])
		return nil
	}
	return fmt.Errorf("permit condition %q is not one the builder writes", condition)
}
