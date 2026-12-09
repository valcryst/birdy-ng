package web

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

func (d bgpTemplateDirection) hasChainInput() bool {
	return len(d.Entries) != 0 || len(d.Tags) != 0 || d.Prepend != "" || d.PrependAS != "" ||
		d.ClearCommunities || d.ClearLargeCommunities
}

func (r *builderRender) direction(channel bgpTemplateChannel, direction string, d bgpTemplateDirection) []string {
	prefix := builderChannelInput(channel.Family, direction)
	switch d.Mode {
	case directionModeUnset:
		if !d.empty() {
			r.problems.add(prefix+"_mode", "Choose how this direction filters before filling in its entries.")
		}
		return nil
	case directionModeNone, directionModeAll:
		if d.hasChainInput() || d.Filter != "" {
			r.problems.add(prefix+"_mode", "Entries, tags and filters only apply to a chain or a named filter.")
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
		r.problems.add(prefix+"_mode", "Entries and tags belong to a chain, not to a named filter.")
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

// chainDirection writes an inline filter. An import chain rejects at the first
// entry that fails, so every entry has to pass; an export chain accepts at the first
// entry that passes, and rejects when none does.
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

// chainBody writes the statements between an inline filter's braces, so a template's
// channel and a peer's channel apply one reading of the entries, tags and prepend.
// Every problem lands on the field family_direction_* and yields nil.
func (r *builderRender) chainBody(family, direction string, d bgpTemplateDirection) []string {
	prefix := builderChannelInput(family, direction)
	before := len(r.problems)
	if len(d.Entries) == 0 {
		r.problems.add(prefix+"_chain_box", "Add at least one entry, or choose another mode.")
	}
	conditions := make([]string, 0, len(d.Entries))
	for at, entry := range d.Entries {
		condition, message := r.entryCondition(family, direction, entry)
		if message != "" {
			r.problems.add(prefix+"_chain_box", fmt.Sprintf("Entry %d: %s", at+1, message))
			continue
		}
		conditions = append(conditions, condition)
	}
	transforms := r.transforms(family, direction, d)
	if len(r.problems) != before {
		return nil
	}
	body := importFilterBody(conditions, transforms)
	if direction == "export" {
		body = exportFilterBody(conditions, transforms)
	}
	// The marker is what makes the chain birdy's own: a form reads the rows back from a
	// body that says so, and never from code an operator wrote by hand.
	return append([]string{configmap.InlineChainComment(family, direction)}, body...)
}

func importFilterBody(conditions, transforms []string) []string {
	var body []string
	for _, condition := range conditions {
		body = append(body, "if !"+condition+" then reject;")
	}
	body = append(body, transforms...)
	return append(body, "accept;")
}

func exportFilterBody(conditions, transforms []string) []string {
	permit := "if " + strings.Join(conditions, " || ")
	if len(transforms) == 0 {
		return []string{permit + " then accept;", "reject;"}
	}
	body := []string{permit + " then {"}
	for _, transform := range transforms {
		body = append(body, "  "+transform)
	}
	return append(body, "  accept;", "}", "reject;")
}

func (r *builderRender) entryCondition(family, direction string, entry bgpTemplateChainEntry) (string, string) {
	if name, isFunction := strings.CutPrefix(entry.Choice, chainChoiceFunction); isFunction {
		function, ok := r.catalog.function(name)
		if !ok || !function.Marker.Fits(family, direction) {
			return "", name + " is not a function declared once with no parameters and a bool result for this channel direction."
		}
		if message := r.readable(function.Name); message != "" {
			return "", message
		}
		return function.Name + "()", ""
	}
	if entry.Choice != chainChoiceRaw {
		return "", "choose a function or a BIRD expression."
	}
	if message := builderExpressionProblem(entry.Expr); message != "" {
		return "", message
	}
	return "(" + entry.Expr + ")", ""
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
	var parentheses, brackets, braces int
	for _, token := range tokens {
		for _, trivia := range token.Leading {
			if trivia.Kind != birdcfg.TriviaWhitespace {
				return "the expression must not contain a comment."
			}
		}
		switch token.Text {
		case ";":
			return "the expression must be one condition, without ;."
		case "(":
			parentheses++
		case ")":
			parentheses--
		case "[", "[=":
			brackets++
		case "]", "=]":
			brackets--
		case "{":
			braces++
		case "}":
			braces--
		}
		if parentheses < 0 || brackets < 0 || braces < 0 || (braces > 0 && brackets == 0) {
			return "the expression must be one condition: parentheses, brackets and braces have to pair up, and braces belong inside [ ]."
		}
	}
	if parentheses != 0 || brackets != 0 || braces != 0 {
		return "the parentheses, brackets or braces of the expression do not match."
	}
	return ""
}

func (r *builderRender) transforms(family, direction string, d bgpTemplateDirection) []string {
	prefix := builderChannelInput(family, direction)
	var statements []string
	// Clearing runs before the tags, so a marker the peer is meant to drop cannot
	// come back with the same chain's own additions.
	if d.ClearCommunities {
		statements = append(statements, communityAttribute+".empty;")
	}
	if d.ClearLargeCommunities {
		statements = append(statements, communityLargeAttribute+".empty;")
	}
	if direction == "import" && (d.Prepend != "" || d.PrependAS != "") {
		r.problems.add(prefix+"_prepend", "AS path prepend applies to what we announce.")
	} else {
		statements = append(statements, r.prepend(prefix, d)...)
	}
	for _, tag := range d.Tags {
		if statement, message := r.tagStatement(tag); message != "" {
			r.problems.add(prefix+"_tags", fmt.Sprintf("%s: %s", tag, message))
		} else {
			statements = append(statements, statement)
		}
	}
	return statements
}

// prepend adds copies on top of the one BIRD puts in front of the path itself on an
// eBGP export, so a count of 2 reaches the neighbor as three.
func (r *builderRender) prepend(prefix string, d bgpTemplateDirection) []string {
	if d.Prepend == "" {
		if d.PrependAS != "" {
			r.problems.add(prefix+"_prepend", "Enter how many copies to prepend, or clear the AS.")
		}
		return nil
	}
	count, err := strconv.ParseUint(d.Prepend, 10, 32)
	if err != nil {
		r.problems.add(prefix+"_prepend", "Enter a whole number of copies.")
		return nil
	}
	if count == 0 {
		return nil
	}
	asn := d.PrependAS
	if asn == "" {
		asn = r.localAS
	}
	if asn == "" {
		r.problems.add(prefix+"_prepend_as", "Enter the AS to prepend, or set the local AS above.")
		return nil
	}
	if message := builderASProblem(asn); message != "" {
		r.problems.add(prefix+"_prepend_as", message)
		return nil
	}
	statement := "bgp_path.prepend(" + asn + ");"
	if count > uint64(maxRawConfig/(len(builderIndentFilter)+len(statement)+1)) {
		r.problems.add(prefix+"_prepend", "The generated prepend statements exceed the config editor’s size limit.")
		return nil
	}
	statements := make([]string, count)
	for at := range statements {
		statements[at] = statement
	}
	return statements
}

func (r *builderRender) tagStatement(tag string) (string, string) {
	if community, ok := r.catalog.community(tag); ok {
		if message := r.readable(tag); message != "" {
			return "", message
		}
		return community.Attribute + ".add(" + tag + ");", ""
	}
	if match := builderStandardTagPattern.FindStringSubmatch(tag); match != nil {
		return communityStatement(communityAttribute, builderMaxStandard, match[1:])
	}
	if match := builderLargeTagPattern.FindStringSubmatch(tag); match != nil {
		return communityStatement(communityLargeAttribute, builderMaxASN, match[1:])
	}
	if strings.HasPrefix(tag, "(") {
		return tupleTagStatement(tag)
	}
	return "", "not a named community of the config, nor a literal a:b or a:b:c, nor a tuple like (65000, 666)."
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
