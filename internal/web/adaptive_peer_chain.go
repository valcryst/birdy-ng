package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

type peerChainReader struct {
	catalog bgpTemplateCatalog
	localAS string
	file    string
}

type peerChainPage struct {
	reader peerChainReader
	parsed *birdcfg.ParsedConfig
}

func (r peerChainReader) chainBody(family, direction string, d bgpTemplateDirection, errs map[string]string) (string, bool) {
	render := &builderRender{catalog: r.catalog, localAS: r.localAS, file: r.file}
	body := render.chainBody(family, direction, d)
	if len(render.problems) != 0 {
		for _, problem := range render.problems {
			if _, seen := errs[problem.Field]; !seen {
				errs[problem.Field] = problem.Message
			}
		}
		return "", false
	}
	return strings.Join(body, "\n"), true
}

// Re-render before offering the rows so a manual edit cannot be lost in the builder.
func (r peerChainReader) chainSpec(body, family, direction string) (bgpTemplateDirection, bool) {
	if !configmap.InlineChainStated(body, family, direction) {
		return bgpTemplateDirection{}, false
	}
	spec, ok := parsePeerChainBody(body, family, direction)
	if !ok {
		return bgpTemplateDirection{}, false
	}
	rendered, ok := r.chainBody(family, direction, spec, map[string]string{})
	if !ok || canonicalChainBody(rendered) != canonicalChainBody(body) {
		return bgpTemplateDirection{}, false
	}
	return spec, true
}

func canonicalChainBody(body string) string {
	var lines []string
	for _, line := range strings.Split(body, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

func parsePeerChainBody(body, family, direction string) (bgpTemplateDirection, bool) {
	if !configmap.InlineChainStated(body, family, direction) {
		return bgpTemplateDirection{}, false
	}
	lines := strings.Split(canonicalChainBody(body), "\n")[1:]
	spec := bgpTemplateDirection{Mode: directionModeChain}
	if direction == "export" {
		return parseExportChainBody(lines, spec)
	}
	return parseImportChainBody(lines, spec)
}

func parseImportChainBody(lines []string, spec bgpTemplateDirection) (bgpTemplateDirection, bool) {
	if len(lines) == 0 || lines[len(lines)-1] != "accept;" {
		return bgpTemplateDirection{}, false
	}
	statements := lines[:len(lines)-1]
	at := 0
	for ; at < len(statements) && strings.HasPrefix(statements[at], "if !"); at++ {
		entry, ok := chainEntryOf(strings.TrimSuffix(strings.TrimPrefix(statements[at], "if !"), " then reject;"))
		if !ok {
			return bgpTemplateDirection{}, false
		}
		spec.Entries = append(spec.Entries, entry)
	}
	transforms, ok := parseChainTransforms(statements[at:])
	if !ok || len(spec.Entries) == 0 || transforms.prepends != 0 {
		return bgpTemplateDirection{}, false
	}
	return withChainTransforms(spec, transforms), true
}

func parseExportChainBody(lines []string, spec bgpTemplateDirection) (bgpTemplateDirection, bool) {
	switch {
	case len(lines) == 2 && lines[1] == "reject;" &&
		strings.HasPrefix(lines[0], "if ") && strings.HasSuffix(lines[0], " then accept;"):
		entries, ok := exportChainEntries(strings.TrimSuffix(strings.TrimPrefix(lines[0], "if "), " then accept;"))
		if !ok {
			return bgpTemplateDirection{}, false
		}
		spec.Entries = entries
		return spec, true
	case len(lines) >= 4 && lines[len(lines)-1] == "reject;" && lines[len(lines)-2] == "}" && lines[len(lines)-3] == "accept;" &&
		strings.HasPrefix(lines[0], "if ") && strings.HasSuffix(lines[0], " then {"):
		entries, ok := exportChainEntries(strings.TrimSuffix(strings.TrimPrefix(lines[0], "if "), " then {"))
		if !ok {
			return bgpTemplateDirection{}, false
		}
		transforms, ok := parseChainTransforms(lines[1 : len(lines)-3])
		if !ok {
			return bgpTemplateDirection{}, false
		}
		spec.Entries = entries
		return withChainTransforms(spec, transforms), true
	}
	return bgpTemplateDirection{}, false
}

func withChainTransforms(spec bgpTemplateDirection, transforms chainTransforms) bgpTemplateDirection {
	spec.Tags = transforms.tags
	spec.ClearCommunities, spec.ClearLargeCommunities = transforms.clearsCommunities, transforms.clearsLargeCommunities
	if transforms.prepends != 0 {
		spec.Prepend = strconv.Itoa(transforms.prepends)
		spec.PrependAS = transforms.as
	}
	return spec
}

func exportChainEntries(condition string) ([]bgpTemplateChainEntry, bool) {
	parts, ok := chainConditions(condition)
	if !ok || len(parts) == 0 {
		return nil, false
	}
	entries := make([]bgpTemplateChainEntry, 0, len(parts))
	for _, part := range parts {
		entry, ok := chainEntryOf(part)
		if !ok {
			return nil, false
		}
		entries = append(entries, entry)
	}
	return entries, true
}

func chainConditions(condition string) ([]string, bool) {
	var parts []string
	depth, start := 0, 0
	for at := 0; at < len(condition); at++ {
		switch condition[at] {
		case '(', '[', '{':
			depth++
			continue
		case ')', ']', '}':
			depth--
			continue
		}
		if depth == 0 && strings.HasPrefix(condition[at:], " || ") {
			parts = append(parts, condition[start:at])
			start = at + len(" || ")
			at = start - 1
		}
	}
	if depth != 0 {
		return nil, false
	}
	return append(parts, condition[start:]), true
}

func chainEntryOf(condition string) (bgpTemplateChainEntry, bool) {
	if expression, ok := chainParens(condition); ok {
		return bgpTemplateChainEntry{Choice: chainChoiceRaw, Expr: expression}, true
	}
	if name, ok := strings.CutSuffix(condition, "()"); ok && builderSymbolPattern.MatchString(name) {
		return bgpTemplateChainEntry{Choice: chainChoiceFunction + name}, true
	}
	return bgpTemplateChainEntry{}, false
}

func chainParens(condition string) (string, bool) {
	if !strings.HasPrefix(condition, "(") || !strings.HasSuffix(condition, ")") {
		return "", false
	}
	depth := 0
	for at := 0; at < len(condition); at++ {
		switch condition[at] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 && at != len(condition)-1 {
				return "", false
			}
		}
	}
	if depth != 0 {
		return "", false
	}
	return condition[1 : len(condition)-1], true
}

type chainTransforms struct {
	tags     []string
	prepends int
	as       string

	clearsCommunities      bool
	clearsLargeCommunities bool
}

func parseChainTransforms(lines []string) (chainTransforms, bool) {
	var out chainTransforms
	for _, line := range lines {
		switch line {
		case communityAttribute + ".empty;":
			out.clearsCommunities = true
			continue
		case communityLargeAttribute + ".empty;":
			out.clearsLargeCommunities = true
			continue
		}
		if argument, ok := strings.CutPrefix(line, "bgp_path.prepend("); ok {
			as, closed := strings.CutSuffix(argument, ");")
			if !closed || as == "" || (out.as != "" && out.as != as) {
				return chainTransforms{}, false
			}
			out.prepends, out.as = out.prepends+1, as
			continue
		}
		tag, ok := chainTagOf(line)
		if !ok {
			return chainTransforms{}, false
		}
		out.tags = append(out.tags, tag)
	}
	return out, true
}

func chainTagOf(line string) (string, bool) {
	for _, attribute := range []string{communityAttribute, communityLargeAttribute} {
		argument, ok := strings.CutPrefix(line, attribute+".add(")
		if !ok {
			continue
		}
		argument, ok = strings.CutSuffix(argument, ");")
		if !ok {
			return "", false
		}
		if fields, tuple := strings.CutPrefix(argument, "("); tuple {
			fields, ok = strings.CutSuffix(fields, ")")
			if !ok {
				return "", false
			}
			return strings.Join(strings.Split(fields, ", "), ":"), true
		}
		if !builderSymbolPattern.MatchString(argument) {
			return "", false
		}
		return argument, true
	}
	return "", false
}

type adaptivePeerChainView struct {
	Prefix       string
	Family       string
	Direction    string
	Entries      []builderEntryView
	EntryChoices []builderChoiceView
	Tags         string
	Communities  []builderChoiceView
	Prepend      string
	PrependAS    string
	Exports      bool

	ClearCommunities      bool
	ClearLargeCommunities bool

	// Hidden reports an option that does not name a chain, Locked a chain the page may
	// not write, and Off a channel that is disabled. The panel counts as disabled for
	// any of them, so its rows are never posted for a direction they do not state.
	Hidden bool
	Locked bool
	Off    bool
}

func (c adaptivePeerChainView) Disabled() bool {
	return c.Hidden || c.Locked || c.Off
}

func (c adaptivePeerChainView) Rows() []builderRowView {
	return chainRows(c.Prefix, c.Entries, c.EntryChoices, false)
}

func (c adaptivePeerChainView) BlankRow() builderRowView {
	return builderRowView{Prefix: c.Prefix, Choices: c.EntryChoices}
}

func (r peerChainReader) chainCard(family, direction string, spec bgpTemplateDirection, hidden, locked bool) adaptivePeerChainView {
	prefix := builderChannelInput(family, direction)
	card := adaptivePeerChainView{
		Prefix: prefix, Family: family, Direction: direction,
		Exports: direction == "export", Hidden: hidden, Locked: locked,
		Tags: strings.Join(spec.Tags, "\n"), Prepend: spec.Prepend, PrependAS: spec.PrependAS,
		ClearCommunities: spec.ClearCommunities, ClearLargeCommunities: spec.ClearLargeCommunities,
	}
	for _, function := range r.catalog.functionsFor(family, direction) {
		card.EntryChoices = append(card.EntryChoices, builderChoiceView{Value: chainChoiceFunction + function.Name, Label: function.Name + "()"})
	}
	card.EntryChoices = append(card.EntryChoices, builderChoiceView{Value: chainChoiceRaw, Label: "BIRD expression"})
	for _, community := range r.catalog.Communities {
		card.Communities = append(card.Communities, builderChoiceView{Value: community.Name, Label: community.Name})
	}
	for _, entry := range spec.Entries {
		card.Entries = append(card.Entries, builderEntryView{Choice: entry.Choice, Expr: entry.Expr})
	}
	if card.Exports && card.PrependAS == "" {
		card.PrependAS = r.localAS
	}
	return card
}

func (p *peerChainPage) chainField(field *adaptiveChannelFilterField, filter configmap.ChannelFilter, staged *configmap.ChannelChainDraft) {
	if p == nil {
		return
	}
	spec := bgpTemplateDirection{}
	switch {
	case staged != nil:
		field.ChainBody = staged.Body
		spec = p.readChain(field, staged.Body)
	case filter.Mode == configmap.FilterInline && filter.Origin == configmap.OriginLocal:
		if body, ok := chainBodyAt(p.parsed, filter.Span); ok {
			field.ChainBody = body
			spec = p.readChain(field, body)
		}
	}
	hidden := field.Value != directionModeChain
	if field.Editable && field.Value == directionModeChain && field.ChainBody != "" && !p.reversible(field) {
		field.Origin = "The inline chain states birdy's marker, but its body is not what the rows would write, so it stays read-only. Use the BIRD block to change it."
		field.Editable, field.Removable = false, false
		hidden = false
	}
	field.Chain = p.reader.chainCard(field.Family, field.Direction, spec, hidden, !field.Editable)
	field.Chain.Off = field.ChannelOff
}

func (p *peerChainPage) readChain(field *adaptiveChannelFilterField, body string) bgpTemplateDirection {
	spec, _ := p.reader.chainSpec(body, field.Family, field.Direction)
	return spec
}

func (p *peerChainPage) reversible(field *adaptiveChannelFilterField) bool {
	_, ok := p.reader.chainSpec(field.ChainBody, field.Family, field.Direction)
	return ok
}

func chainBodyAt(parsed *birdcfg.ParsedConfig, span birdcfg.Span) (string, bool) {
	src, node, ok := chainNodeAt(parsed, span)
	if !ok {
		return "", false
	}
	return configmap.InlineChainBody(src, node)
}

func chainNodeAt(parsed *birdcfg.ParsedConfig, span birdcfg.Span) (string, *birdcfg.Node, bool) {
	for _, file := range parsed.Files {
		if file.Source.Path != span.File {
			continue
		}
		if node := nodeWithSpan(file.Nodes, span); node != nil {
			return file.Source.Text, node, true
		}
	}
	return "", nil, false
}

func nodeWithSpan(nodes []*birdcfg.Node, span birdcfg.Span) *birdcfg.Node {
	for _, node := range nodes {
		if node.Span == span {
			return node
		}
		if found := nodeWithSpan(node.Body, span); found != nil {
			return found
		}
	}
	return nil
}

func (s *Server) peerChainCatalog(saved *birdcfg.ParsedConfig, pending configmap.Draft) bgpTemplateCatalog {
	files := saved.Files
	if draftStagesNothing(pending) {
		return newBGPTemplateCatalog(files)
	}
	if candidate, blockers, err := s.adaptiveEdits(saved, pending); err == nil && len(blockers) == 0 {
		files = candidate.parsed.Files
	}
	return newBGPTemplateCatalog(files)
}

func draftStagesNothing(draft configmap.Draft) bool {
	return draft.RouterID == nil && len(draft.Peers) == 0 && len(draft.BGPTemplates) == 0 &&
		len(draft.Policies) == 0 && len(draft.Functions) == 0 && len(draft.PrefixSets) == 0 &&
		len(draft.ASSets) == 0 && len(draft.Communities) == 0 && len(draft.StaticRoutes) == 0 &&
		len(draft.RPKIServers) == 0 && len(draft.BMPStations) == 0
}

func peerChainInputs(r *http.Request) map[string]bgpTemplateDirection {
	inputs := make(map[string]bgpTemplateDirection, 2*len(adaptiveNewPeerFamilies))
	for _, family := range adaptiveNewPeerFamilies {
		for _, direction := range adaptiveFilterDirections {
			inputs[builderChannelInput(family, direction)] = peerChainFromForm(r, family, direction)
		}
	}
	return inputs
}

func peerChainFromForm(r *http.Request, family, direction string) bgpTemplateDirection {
	if r.Form == nil {
		_ = r.ParseForm()
	}
	spec := parseBGPTemplateDirection(r.Form, family, direction)
	spec.Mode = directionModeChain
	return spec
}

func (r peerChainReader) chainDraft(form url.Values, family, direction, stated string, errs map[string]string) (*configmap.ChannelChainDraft, bool) {
	spec := parseBGPTemplateDirection(form, family, direction)
	spec.Mode = directionModeChain
	body, ok := r.chainBody(family, direction, spec, errs)
	if !ok {
		return nil, false
	}
	if canonicalChainBody(body) == canonicalChainBody(stated) {
		return nil, true
	}
	return &configmap.ChannelChainDraft{Body: body, Functions: chainFunctions(spec)}, true
}

func keepStagedChain(staged, change *configmap.ChannelChainDraft, replaced bool) *configmap.ChannelChainDraft {
	if replaced {
		return nil
	}
	return keepStagedValue(staged, change)
}

func chainFunctions(spec bgpTemplateDirection) []string {
	var functions []string
	for _, entry := range spec.Entries {
		if name, ok := strings.CutPrefix(entry.Choice, chainChoiceFunction); ok {
			functions = append(functions, name)
		}
	}
	return functions
}
