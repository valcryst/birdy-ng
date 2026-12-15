package web

import (
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

type templateBodyEdit struct {
	base *bgpTemplateEdit
	*builderRender
	edits []birdcfg.Edit
}

func (e *bgpTemplateEdit) body(post bgpTemplateBuilder, catalog bgpTemplateCatalog, file string) (string, builderProblems) {
	u := templateBodyEdit{base: e, builderRender: &builderRender{catalog: catalog, localAS: post.Session["localAS"], file: file}}
	var add []string
	u.options(&add, "", bgpTemplateSessionOptions, e.base.Session, post.Session, builderIndentSession)
	u.statements("", post)
	add = append(add, u.extra(post.Extra, "extra", "", builderIndentSession)...)
	for i, old := range e.base.Channels {
		channel := post.Channels[i]
		if node := e.channels[old.Family]; node != nil {
			u.channelEdit(node, old, channel, post)
		} else if channel.Declared {
			add = append(add, u.channel(channel)...)
		}
	}
	u.insert(e.root, add, builderIndentSession)
	if len(u.problems) != 0 {
		return "", u.problems
	}
	text, err := birdcfg.ApplyEdits(e.file, u.edits)
	if err != nil {
		return "", builderProblems{{Field: "extra", Message: "These edits could not be applied to the template statements."}}
	}
	return text[len(templateEditPrefix) : len(text)-1], nil
}

func (u *templateBodyEdit) options(add *[]string, family string, options []builderOption, old, post map[string]string, indent string) {
	for _, option := range options {
		value := post[option.Input]
		if old[option.Input] == value {
			continue
		}
		field := option.Input
		if family != "" {
			field = builderChannelInput(family, field)
		}
		u.set(add, field, u.option(option, value, field, indent), indent)
	}
}

func (u *templateBodyEdit) channelEdit(node *birdcfg.Node, old, post bgpTemplateChannel, form bgpTemplateBuilder) {
	family := post.Family
	if post.Remove || !post.Declared {
		u.replace(node, "")
		return
	}
	var add []string
	u.options(&add, family, bgpTemplateChannelOptions, old.Options, post.Options, builderIndentChannel)
	for _, limit := range bgpTemplateLimitOptions {
		if old.Options[limit.Input] != post.Options[limit.Input] || old.Options[limit.Input+"_action"] != post.Options[limit.Input+"_action"] {
			u.set(&add, builderChannelInput(family, limit.Input), u.limit(post, limit), builderIndentChannel)
		}
	}
	if !sameTemplateDirection(old.Import, post.Import) {
		u.set(&add, builderChannelInput(family, "import"), u.direction(post, "import", post.Import), builderIndentChannel)
	}
	if !sameTemplateDirection(old.Export, post.Export) {
		u.set(&add, builderChannelInput(family, "export"), u.direction(post, "export", post.Export), builderIndentChannel)
	}
	u.statements(family, form)
	add = append(add, u.extra(post.Extra, builderChannelInput(family, "extra"), family, builderIndentChannel)...)
	if len(add) == 0 {
		return
	}
	if !node.Braced {
		at := node.Span.End.Offset - 1
		indent := templateLineIndent(u.base.file.Source.Text, node.Span.Start.Offset)
		if indent == "" {
			indent = builderIndentSession
		}
		text := " {\n" + templateRelativeLines(add, builderIndentChannel, indent+builderIndentSession) + "\n" + indent + "}"
		u.edits = append(u.edits, birdcfg.Edit{Span: u.span(at, at), Text: text})
		return
	}
	u.insert(node, add, builderIndentChannel)
}

func (u *templateBodyEdit) statements(family string, post bgpTemplateBuilder) {
	for _, statement := range u.base.statements[family] {
		value, posted := post.Statements[statement.Input]
		if !posted || sameTemplateFormText(value, u.base.base.Statements[statement.Input]) {
			continue
		}
		trimmed := strings.TrimSpace(value)
		if trimmed != "" {
			if _, nodes, ok := templateBuilderStatements(trimmed, family); !ok || len(nodes) != 1 {
				u.problems.add(statement.Input, "Enter one BIRD statement, or clear this field to remove it.")
				continue
			}
		}
		u.replace(statement.Node, trimmed)
	}
}

func (u *templateBodyEdit) set(add *[]string, field string, lines []string, indent string) {
	if u.base.shadowed[field] {
		u.problems.add(field, "Edit this option under Other statements.")
		return
	}
	if node := u.base.fields[field]; node != nil {
		if len(lines) == 0 {
			u.replace(node, "")
			return
		}
		prefix := templateLineIndent(u.base.file.Source.Text, node.Span.Start.Offset)
		text := templateRelativeLines(lines, indent, prefix)
		u.replace(node, strings.TrimPrefix(text, prefix))
	} else {
		*add = append(*add, lines...)
	}
}

func (u *templateBodyEdit) replace(node *birdcfg.Node, text string) {
	u.edits = append(u.edits, birdcfg.Edit{Span: node.Span, Text: text})
}

func (u *templateBodyEdit) span(start, end int) birdcfg.Span {
	return birdcfg.Span{File: u.base.file.Source.Path, Start: birdcfg.Position{Offset: start}, End: birdcfg.Position{Offset: end}}
}

func (u *templateBodyEdit) insert(node *birdcfg.Node, lines []string, indent string) {
	if len(lines) == 0 {
		return
	}
	src := u.base.file.Source.Text
	_, body, tail, ok := configmap.BGPTemplateParts(src, node)
	if !ok {
		u.problems.add("extra", "The template block cannot be extended safely.")
		return
	}
	at := node.Span.End.Offset - len(tail)
	closingIndent := templateLineIndent(src, at)
	prefix := closingIndent + builderIndentSession
	for _, child := range node.Body {
		if left := templateLineIndent(src, child.Span.Start.Offset); left != "" {
			prefix = left
			break
		}
	}
	text := templateRelativeLines(lines, indent, prefix)
	if strings.Contains(body, "\n") && src[at-len(closingIndent)-1] == '\n' {
		at -= len(closingIndent)
		text += "\n"
	} else {
		text = "\n" + text + "\n" + closingIndent
	}
	u.edits = append(u.edits, birdcfg.Edit{Span: u.span(at, at), Text: text})
}

func templateLineIndent(src string, at int) string {
	line := src[strings.LastIndexByte(src[:at], '\n')+1 : at]
	if strings.Trim(line, " \t") == "" {
		return line
	}
	return ""
}

func templateRelativeLines(lines []string, from, to string) string {
	out := make([]string, len(lines))
	for i, line := range lines {
		if line != "" {
			out[i] = to + strings.TrimPrefix(line, from)
		}
	}
	return strings.Join(out, "\n")
}

func sameTemplateDirection(a, b bgpTemplateDirection) bool {
	if a.Mode != b.Mode || a.Filter != b.Filter || !sameTemplateFormText(strings.ReplaceAll(b.Source, "\r\n", "\n"), a.Source) {
		return false
	}
	if a.Rules.Default.Decision != b.Rules.Default.Decision || !slices.Equal(a.Rules.Default.Actions, b.Rules.Default.Actions) {
		return false
	}
	return slices.EqualFunc(a.Rules.Rules, b.Rules.Rules, func(a, b chainRule) bool {
		return a.Match == b.Match && a.Decision == b.Decision && slices.Equal(a.Actions, b.Actions) &&
			slices.EqualFunc(a.Conditions, b.Conditions, sameTemplateCondition)
	})
}

func sameTemplateCondition(a, b chainCondition) bool {
	if !slices.Equal(a.Sources, b.Sources) {
		return false
	}
	return a.Kind == b.Kind && a.Not == b.Not && a.Op == b.Op && a.Position == b.Position && a.Mode == b.Mode && a.Text == b.Text
}

func sameTemplateFormText(posted, original string) bool {
	return posted == strings.ReplaceAll(original, "\r\n", "\n")
}
