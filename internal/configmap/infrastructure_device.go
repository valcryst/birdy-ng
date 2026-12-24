package configmap

import "github.com/valcryst/birdy-ng/internal/birdcfg"

// DeviceInterface is one "interface" statement of a device protocol with the
// preferred addresses of its block, in BIRD's read order.
type DeviceInterface struct {
	Pattern   ModelValue
	Preferred []ModelValue
}

// DeviceProtocol is the read-only projection of one device protocol or
// template. Interface statements land in Blocks, which keep their preferred
// addresses, so the embedded Interfaces stays empty.
type DeviceProtocol struct {
	InfrastructureProtocol
	Blocks []DeviceInterface
}

// DeviceProtocols projects every "protocol device" and "template device" of a
// parsed config in BIRD's read order.
func DeviceProtocols(parsed *birdcfg.ParsedConfig) []DeviceProtocol {
	if parsed == nil || len(parsed.Files) == 0 {
		return nil
	}
	var out []DeviceProtocol
	for _, statement := range sourcedStatements(parsed.Files, parsed.Files[0].Nodes) {
		words := statementWords(statement.node)
		if !declaresProtocol(words, "device") {
			continue
		}
		protocol := projectDeviceProtocol(parsed.Files, statement, words)
		// Templates count too, so no device declaration can have a device parent.
		if len(out) > 0 {
			protocol.Problem = "BIRD accepts only one device protocol or template and rejects this one."
		}
		out = append(out, protocol)
	}
	return out
}

func projectDeviceProtocol(files []*birdcfg.File, statement splicedStatement, words []string) DeviceProtocol {
	name, parent, readable := infrastructureHead(words[2:])
	protocol := DeviceProtocol{InfrastructureProtocol: InfrastructureProtocol{
		Kind: words[1], IsTemplate: words[0] == "template", Name: name, Parent: parent, Span: statement.node.Span,
	}}
	switch {
	case !readable:
		protocol.Problem = "This declaration head is not read."
	case parent != "":
		protocol.Problem = "A device protocol has no possible parent; BIRD rejects this."
	}
	for _, child := range sourcedStatements(files, statement.node.Body) {
		applyDeviceStatement(files, child, &protocol)
	}
	return protocol
}

func applyDeviceStatement(files []*birdcfg.File, child splicedStatement, protocol *DeviceProtocol) {
	tokens := statementTokens(child.node)
	words := tokenTexts(tokens)
	if len(words) == 0 {
		return
	}
	key, from := words[0], 1
	switch {
	case key == "interface" && len(words) > 1:
		protocol.Blocks = append(protocol.Blocks, projectDeviceInterface(files, child, protocol))
		return
	case key == "scan" && len(words) > 2 && words[1] == "time":
		key, from = "scan time", 2
	case key == "disabled":
	case (key == "description" || key == "vrf") && len(words) > 1:
	default:
		protocol.Unsupported = append(protocol.Unsupported, unsupportedInfrastructure(child, protocol.Span))
		return
	}
	value := argumentValue(child.src, tokens, from)
	putSetting(&protocol.Settings, key, sourcedValue(value, protocol.Span))
}

func projectDeviceInterface(files []*birdcfg.File, statement splicedStatement, protocol *DeviceProtocol) DeviceInterface {
	pattern := argumentValue(statement.src, statementTokens(statement.node), 1)
	block := DeviceInterface{Pattern: sourcedValue(pattern, protocol.Span)}
	for _, child := range sourcedStatements(files, statement.node.Body) {
		tokens := statementTokens(child.node)
		if len(tokens) < 2 || tokens[0].Text != "preferred" {
			protocol.Unsupported = append(protocol.Unsupported, unsupportedInfrastructure(child, protocol.Span))
			continue
		}
		value := argumentValue(child.src, tokens, 1)
		block.Preferred = append(block.Preferred, sourcedValue(value, protocol.Span))
	}
	return block
}
