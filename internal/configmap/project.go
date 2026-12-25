package configmap

import "github.com/valcryst/birdy-ng/internal/birdcfg"

// ProjectConfig builds the model projection of one parsed config tree. It is a
// pure read: no file, database or daemon is touched, and the parsed config is
// not modified. A nil config projects to an empty Projection.
func ProjectConfig(parsed *birdcfg.ParsedConfig) *Projection {
	projection := &Projection{}
	if parsed == nil {
		return projection
	}
	global := globalFiles(parsed.Files)
	for _, file := range parsed.Files {
		if global[file] {
			projection.projectFile(file)
		}
	}
	projection.inferBoolResults(parsed.Files)
	projection.resolvePeerTemplates()
	return projection
}

// globalFiles are the entry file and those it includes outside every block; a
// fragment included only inside one states nothing at top level.
func globalFiles(files []*birdcfg.File) map[*birdcfg.File]bool {
	global := make(map[*birdcfg.File]bool, len(files))
	var visit func(*birdcfg.File)
	visit = func(file *birdcfg.File) {
		if file == nil || global[file] {
			return
		}
		global[file] = true
		for _, node := range file.Nodes {
			for _, included := range node.Include {
				visit(included)
			}
		}
	}
	if len(files) > 0 {
		visit(files[0])
	}
	return global
}

func (p *Projection) projectFile(file *birdcfg.File) {
	if file == nil || file.Source == nil {
		return
	}
	for _, node := range file.Nodes {
		p.projectTopLevel(file.Source.Text, node)
	}
}

// projectTopLevel sends every top-level statement to its rubric. An include is
// structure, not a model object: its files are already in ParsedConfig.Files,
// so it is not repeated as unsupported.
func (p *Projection) projectTopLevel(src string, node *birdcfg.Node) {
	switch key := headKey(node); key {
	case "include":
		return
	case "router":
		p.projectRouterID(src, node)
	case "define", "protocol", "template", "filter":
		p.projectDeclaration(src, node)
	case "function":
		p.projectFunction(src, node)
	case "log", "cli":
		p.Unsupported = append(p.Unsupported, unsupportedWhole(src, node, topLevelReason(key)))
	case "table", "ipv4", "ipv6", "roa4", "roa6":
		p.Unsupported = append(p.Unsupported, unsupportedWhole(src, node, reasonNoTableModel))
	default:
		p.Unsupported = append(p.Unsupported, unsupportedWhole(src, node, reasonNotModeled))
	}
}

func topLevelReason(key string) string {
	switch key {
	case "log":
		return reasonNoLogModel
	}
	return reasonNoCLIModel
}

func (p *Projection) projectDeclaration(src string, node *birdcfg.Node) {
	switch headKey(node) {
	case "define":
		p.projectDefine(src, node)
	case "protocol":
		p.projectProtocol(src, node)
	case "template":
		p.projectTemplate(src, node)
	case "filter":
		p.projectPolicy(src, node)
	}
}

func (p *Projection) projectProtocol(src string, node *birdcfg.Node) {
	words := statementWords(node)
	if len(words) < 2 {
		p.Unsupported = append(p.Unsupported, unsupportedWhole(src, node, reasonNoProtocolModel))
		return
	}
	switch words[1] {
	case "bgp":
		p.projectBGPSession(src, node, false)
	case "static":
		p.projectStaticProtocol(src, node)
	case "rpki":
		p.projectRPKIServer(src, node)
	case "bmp":
		p.projectBMPStation(src, node)
	default:
		p.Unsupported = append(p.Unsupported, unsupportedWhole(src, node, reasonNoProtocolModel))
	}
}

func (p *Projection) projectTemplate(src string, node *birdcfg.Node) {
	words := statementWords(node)
	if len(words) >= 2 && words[1] == "bgp" {
		p.projectBGPSession(src, node, true)
		return
	}
	p.Unsupported = append(p.Unsupported, unsupportedWhole(src, node, reasonNoProtocolModel))
}

func (p *Projection) projectRouterID(src string, node *birdcfg.Node) {
	tokens := statementTokens(node)
	words := tokenTexts(tokens)
	if len(words) != 3 || words[1] != "id" {
		p.Unsupported = append(p.Unsupported, unsupportedWhole(src, node, reasonNotModeled))
		return
	}
	value := ModelValue{Value: tokens[2].Text, Origin: OriginLocal, Span: tokens[2].Span}
	takeValue(&p.Settings.RouterID, value, &p.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
}

func (p *Projection) projectPolicy(src string, node *birdcfg.Node) {
	words := statementWords(node)
	declaresLocals := len(words) > 2 && words[len(words)-1] == ";"
	if len(words) != 2 && !declaresLocals || !isBlock(src, node) {
		p.Unsupported = append(p.Unsupported, unsupportedWhole(src, node, reasonNotModeled))
		return
	}
	p.Policies = append(p.Policies, Policy{
		Name:   words[1],
		Span:   node.Span,
		Body:   unsupportedConstruct(src, node, UnsupportedBlock, reasonFilterCode),
		Text:   filterBodyText(src, node),
		Header: filterHeader(src, node),
	})
}

type templateResolver struct {
	projection *Projection
	byName     map[string][]int
	locals     []BGPSession
	state      []uint8
}

func (p *Projection) resolvePeerTemplates() {
	byName := make(map[string][]int, len(p.PeerTemplates))
	for at := range p.PeerTemplates {
		name := p.PeerTemplates[at].Name
		byName[name] = append(byName[name], at)
	}
	r := templateResolver{projection: p, byName: byName, locals: append([]BGPSession(nil), p.PeerTemplates...), state: make([]uint8, len(p.PeerTemplates))}
	for at := range p.PeerTemplates {
		r.resolve(at)
	}
	for at := range p.Peers {
		p.resolvePeerTemplate(&p.Peers[at], &r)
	}
}

func (r *templateResolver) resolve(at int) (BGPSession, string) {
	if r.state[at] == 1 {
		return r.locals[at], reasonTemplateCycle
	}
	if r.state[at] == 2 {
		return r.projection.PeerTemplates[at], r.projection.PeerTemplates[at].InheritanceProblem
	}
	r.state[at] = 1
	session := r.locals[at]
	problem := session.InheritanceProblem
	if problem == "" && session.Template != "" {
		session, problem = r.resolveParent(session)
	}
	session.InheritanceProblem = problem
	r.projection.PeerTemplates[at] = session
	r.state[at] = 2
	return session, problem
}

func (r *templateResolver) resolveParent(session BGPSession) (BGPSession, string) {
	matches := r.byName[session.Template]
	switch len(matches) {
	case 0:
		return session, reasonTemplateMissing
	case 1:
	default:
		return session, reasonTemplateDuplicate
	}
	parent, problem := r.resolve(matches[0])
	if problem != "" {
		// A partial chain cannot establish an effective configuration.
		if problem == reasonTemplateCycle {
			return session, reasonTemplateCycle
		}
		return session, reasonTemplateChain
	}
	return mergePeerWithTemplate(session, parent), ""
}

func (p *Projection) resolvePeerTemplate(peer *BGPSession, r *templateResolver) {
	if peer.Template == "" {
		return
	}
	matches := r.byName[peer.Template]
	switch len(matches) {
	case 0:
		reportTemplateProblem(peer, reasonTemplateMissing)
	case 1:
		template, problem := r.resolve(matches[0])
		*peer = mergePeerWithTemplate(*peer, template)
		if problem != "" {
			reportTemplateProblem(peer, reasonTemplateChain)
		}
	default:
		reportTemplateProblem(peer, reasonTemplateDuplicate)
	}
}

// reportTemplateProblem keeps the first reason in InheritanceProblem, the one
// closest to the peer's own head, and lists every reason as unsupported.
func reportTemplateProblem(peer *BGPSession, reason string) {
	if peer.InheritanceProblem == "" {
		peer.InheritanceProblem = reason
	}
	peer.Unsupported = append(peer.Unsupported, UnsupportedConstruct{
		Kind:   UnsupportedStatement,
		Text:   peer.head,
		Reason: reason,
		Origin: OriginLocal,
		Span:   peer.Span,
	})
}
