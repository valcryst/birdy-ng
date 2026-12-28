package web

import (
	"fmt"
	"math"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const (
	builderIndentSession = "  "
	builderIndentChannel = "    "
	builderIndentFilter  = "      "
	builderMaxASN        = 1<<32 - 1
	builderMaxLimit      = 1<<32 - 1
)

var (
	builderSymbolPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	builderNumberPattern = regexp.MustCompile(`^[0-9]+$`)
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
	render.hops(b)
	var lines []string
	for _, option := range bgpTemplateSessionOptions {
		lines = append(lines, render.option(option, b.Session[option.Input], option.Input, builderIndentSession)...)
	}
	if b.Session["requireRoles"] == "on" && b.Session["role"] == "" {
		render.problems.add("requireRoles", "Require roles needs a BGP role.")
	}
	for _, channel := range b.Channels {
		if channel.Declared {
			lines = append(lines, render.channel(channel)...)
		}
	}
	return strings.Join(lines, "\n"), render.problems
}

func (r *builderRender) hops(b bgpTemplateBuilder) {
	if b.HopsMissing {
		r.problems.add(multihopField, "Enter the hop count.")
	}
}

func (r *builderRender) option(option builderOption, value, field, indent string) []string {
	if value == "" {
		return nil
	}
	if message := option.problem(value); message != "" {
		r.problems.add(field, message)
		return nil
	}
	if option.Input == "multihop" && value == "direct" {
		return []string{indent + "direct;"}
	}
	switch {
	case option.Kind == builderASCount && value == configmap.LocalASUnlimited:
		return []string{indent + option.Statement + ";"}
	case option.Kind == builderText:
		value = `"` + value + `"`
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
		if o.Input == "multihop" && value == "direct" {
			return ""
		}
		return builderNumberProblem(value, o.Min, o.Max, o.AllowZero)
	case builderASReference:
		return builderASProblem(value)
	case builderSymbol:
		if !builderSymbolPattern.MatchString(value) {
			return "Enter a BIRD symbol."
		}
	case builderAddress:
		if ip, err := netip.ParseAddr(value); err != nil || ip.Zone() != "" {
			return "Enter an IPv4 or IPv6 address."
		}
	case builderRouterID:
		return builderRouterIDProblem(value)
	case builderASCount:
		if value != configmap.LocalASUnlimited && builderNumberProblem(value, 0, math.MaxInt32, false) != "" {
			return "Enter a number or " + configmap.LocalASUnlimited + "."
		}
	case builderText:
		if strings.ContainsAny(value, "\"\r\n") {
			return "Quotes and line breaks are not allowed here."
		}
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

func builderRouterIDProblem(value string) string {
	if builderNumberPattern.MatchString(value) {
		return builderNumberProblem(value, 1, math.MaxUint32, false)
	}
	if ip, err := netip.ParseAddr(value); (err != nil || !ip.Is4()) && !builderSymbolPattern.MatchString(value) {
		return "Enter an IPv4 address, a number or the name of a define."
	}
	return ""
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
		value := channel.Options[option.Input]
		if !bgpTemplateChannelOptionAllowed(channel.Family, option.Input) {
			if value != "" {
				r.problems.add(field, builderChannelOptionProblem(channel.Family, option))
			}
			continue
		}
		lines = append(lines, r.option(option, value, field, builderIndentChannel)...)
	}
	for _, limit := range bgpTemplateLimitOptions {
		lines = append(lines, r.limit(channel, limit)...)
	}
	lines = append(lines, r.direction(channel, "import", channel.Import)...)
	lines = append(lines, r.direction(channel, "export", channel.Export)...)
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
	case value == "":
		return nil
	case value == builderLimitOff:
		return []string{builderIndentChannel + limit.Statement + " " + builderLimitOff + ";"}
	case builderNumberProblem(value, 0, builderMaxLimit, false) != "":
		r.problems.add(field, builderNumberProblem(value, 0, builderMaxLimit, false))
	case !slices.Contains(configmap.LimitActions(), action):
		r.problems.add(builderChannelInput(channel.Family, limit.Input, "action"), "Choose what happens when the limit is hit.")
	default:
		return []string{builderIndentChannel + limit.Statement + " " + value + " action " + action + ";"}
	}
	return nil
}
