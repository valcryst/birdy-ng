package web

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

const (
	builderIndentSession = "  "
	builderIndentChannel = "    "
	builderIndentFilter  = "      "
	builderMaxASN        = 1<<32 - 1
	builderMaxLimit      = 1<<32 - 1
	builderMaxStandard   = 65535
)

var (
	builderSymbolPattern      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	builderStandardTagPattern = regexp.MustCompile(`^(\d+):(\d+)$`)
	builderLargeTagPattern    = regexp.MustCompile(`^(\d+):(\d+):(\d+)$`)
	builderNumberPattern      = regexp.MustCompile(`^[0-9]+$`)
)

type builderProblem struct {
	Field   string
	Message string
}

type builderProblems []builderProblem

func (p *builderProblems) add(field, message string) {
	*p = append(*p, builderProblem{Field: field, Message: message})
}

// byField groups the refusals by field, one message per line, so a form can show the
// whole list under the control instead of the first message only.
func (p builderProblems) byField() map[string]string {
	fields := make(map[string]string, len(p))
	for _, problem := range p {
		addFieldError(fields, problem.Field, problem.Message)
	}
	return fields
}

func addFieldError(errs map[string]string, field, message string) {
	if errs[field] == "" {
		errs[field] = message
		return
	}
	errs[field] += "\n" + message
}

type builderRender struct {
	catalog  bgpTemplateCatalog
	problems builderProblems
	localAS  string
	file     string
}

// body writes the options a template block keeps between its braces. An option the
// form leaves empty writes nothing, so BIRD's own default stays in force.
func (b bgpTemplateBuilder) body(catalog bgpTemplateCatalog, file string) (string, builderProblems) {
	render := &builderRender{catalog: catalog, localAS: b.Session["localAS"], file: file}
	var lines []string
	for _, option := range bgpTemplateSessionOptions {
		lines = append(lines, render.option(option, b.Session[option.Input], option.Input, builderIndentSession)...)
	}
	if b.Session["requireRoles"] == "on" && b.Session["role"] == "" {
		render.problems.add("requireRoles", "Require roles needs a BGP role.")
	}
	lines = append(lines, render.extra(b.Extra, "extra", "", builderIndentSession)...)
	for _, channel := range b.Channels {
		if channel.Declared {
			lines = append(lines, render.channel(channel)...)
		}
	}
	return strings.Join(lines, "\n"), render.problems
}

func (r *builderRender) option(option builderOption, value, field, indent string) []string {
	if value == "" {
		return nil
	}
	if message := option.problem(value); message != "" {
		r.problems.add(field, message)
		return nil
	}
	return []string{indent + option.Statement + " " + value + ";"}
}

func (o builderOption) problem(value string) string {
	switch o.Kind {
	case builderSwitch:
		if value != "on" && value != "off" {
			return "Choose on or off."
		}
	case builderEnum:
		if !slices.Contains(o.Choices, value) {
			return "Choose one of the offered values."
		}
	case builderNumber:
		return builderNumberProblem(value, o.Min, o.Max, o.AllowZero)
	case builderASReference:
		return builderASProblem(value)
	}
	return ""
}

func builderNumberProblem(value string, low, high int64, allowZero bool) string {
	number, err := strconv.ParseInt(value, 10, 64)
	if err != nil || !builderNumberPattern.MatchString(value) {
		return "Enter a whole number."
	}
	if (number == 0 && allowZero) || (number >= low && number <= high) {
		return ""
	}
	return fmt.Sprintf("Enter a number between %d and %d.", low, high)
}

// readable explains a refusal when name is declared below the place the template
// lands in the destination, where BIRD would not know it yet.
func (r *builderRender) readable(name string) string {
	return builderReadableProblem(r.catalog, r.file, name)
}

func builderReadableProblem(catalog bgpTemplateCatalog, file, name string) string {
	if catalog.readableFrom(file, name) {
		return ""
	}
	return name + " is declared below the place this template takes in " + file + ". Choose another config file."
}

func builderASProblem(value string) string {
	if builderNumberPattern.MatchString(value) {
		return builderNumberProblem(value, 1, builderMaxASN, false)
	}
	if !builderSymbolPattern.MatchString(value) {
		return "Enter an AS number or the name of a define."
	}
	return ""
}

func (r *builderRender) channel(channel bgpTemplateChannel) []string {
	var lines []string
	for _, option := range bgpTemplateChannelOptions {
		field := builderChannelInput(channel.Family, option.Input)
		lines = append(lines, r.option(option, channel.Options[option.Input], field, builderIndentChannel)...)
	}
	for _, limit := range bgpTemplateLimitOptions {
		lines = append(lines, r.limit(channel, limit)...)
	}
	lines = append(lines, r.direction(channel, "import", channel.Import)...)
	lines = append(lines, r.direction(channel, "export", channel.Export)...)
	lines = append(lines, r.extra(channel.Extra, builderChannelInput(channel.Family, "extra"), channel.Family, builderIndentChannel)...)
	if len(lines) == 0 {
		return []string{builderIndentSession + channel.Family + ";"}
	}
	return append(append([]string{builderIndentSession + channel.Family + " {"}, lines...), builderIndentSession+"};")
}

// limit demands an action beside the number: BIRD applies disable when none is
// named, which would drop a session the operator only meant to warn about.
func (r *builderRender) limit(channel bgpTemplateChannel, limit builderLimitOption) []string {
	value := channel.Options[limit.Input]
	action := channel.Options[limit.Input+"_action"]
	field := builderChannelInput(channel.Family, limit.Input)
	switch {
	case value == "" && action == "":
		return nil
	case value == builderLimitOff && action != "":
		r.problems.add(builderChannelInput(channel.Family, limit.Input, "action"), "A limit that is off takes no action.")
	case value == builderLimitOff:
		return []string{builderIndentChannel + limit.Statement + " " + builderLimitOff + ";"}
	case value == "":
		r.problems.add(field, "Enter a limit, or clear the action.")
	case builderNumberProblem(value, 0, builderMaxLimit, false) != "":
		r.problems.add(field, builderNumberProblem(value, 0, builderMaxLimit, false))
	case !slices.Contains(builderLimitActions, action):
		r.problems.add(builderChannelInput(channel.Family, limit.Input, "action"), "Choose what happens when the limit is hit.")
	default:
		return []string{builderIndentChannel + limit.Statement + " " + value + " action " + action + ";"}
	}
	return nil
}

func (r *builderRender) extra(text, field, family, indent string) []string {
	if text == "" {
		return nil
	}
	if message := builderExtraProblem(text, family); message != "" {
		r.problems.add(field, message)
		return nil
	}
	return builderIndentLines(text, indent)
}

// builderExtraProblem reads the text back inside the block it will be written
// into, so a stray brace cannot close that block early.
func builderExtraProblem(text, family string) string {
	wrapped := "template bgp x {\n" + text + "\n}\n"
	if family != "" {
		wrapped = "template bgp x {\n" + family + " {\n" + text + "\n};\n}\n"
	}
	file, diagnostics := birdcfg.ParseFile("template extra", wrapped)
	if len(diagnostics) != 0 || len(file.Nodes) != 1 || file.Nodes[0].Kind != birdcfg.NodeTemplate {
		return "These statements do not read as BIRD code inside this block."
	}
	return ""
}

func builderIndentLines(text, indent string) []string {
	lines := strings.Split(text, "\n")
	for at, line := range lines {
		if strings.TrimSpace(line) != "" {
			lines[at] = indent + strings.TrimRight(line, " \t")
		} else {
			lines[at] = ""
		}
	}
	return lines
}
