package web

import (
	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

type adaptivePipeTemplate struct {
	parent   string
	policies [2]configmap.PipePolicy
}

// adaptivePipeUsers maps the named filters protocol pipes apply in each direction,
// following pipe templates when a protocol states no policy of its own.
func adaptivePipeUsers(parsed *birdcfg.ParsedConfig) (imports, exports map[string][]adaptivePolicyPeerUse) {
	imports = make(map[string][]adaptivePolicyPeerUse)
	exports = make(map[string][]adaptivePolicyPeerUse)
	if parsed == nil {
		return imports, exports
	}
	templates := adaptivePipeTemplates(parsed)
	for _, pipe := range configmap.Pipes(parsed) {
		own, err := configmap.ParsePipePolicies(pipe.Body)
		if err != nil {
			continue
		}
		policies := adaptiveEffectivePipePolicies(pipe.Template, own, templates)
		use := adaptivePolicyPeerUse{Name: adaptivePipeName(pipe), Href: pipesPath}
		for at, users := range []map[string][]adaptivePolicyPeerUse{imports, exports} {
			if name := policies[at].Filter.Name; policies[at].Filter.Kind == configmap.PipeFilterNamed && name != "" {
				users[name] = appendPolicyPeerUse(users[name], use)
			}
		}
	}
	return imports, exports
}

func adaptivePipeTemplates(parsed *birdcfg.ParsedConfig) map[string]adaptivePipeTemplate {
	templates := make(map[string]adaptivePipeTemplate)
	for _, file := range parsed.Files {
		if file == nil || file.Source == nil {
			continue
		}
		for _, node := range file.Nodes {
			if node.Kind != birdcfg.NodeTemplate {
				continue
			}
			name, parent, ok := adaptivePipeTemplateIdentity(node)
			if !ok {
				continue
			}
			template := adaptivePipeTemplate{parent: parent}
			if body, ok := configmap.PipeBodyText(file.Source.Text, node); ok {
				template.policies, _ = configmap.ParsePipePolicies(body)
			}
			templates[name] = template
		}
	}
	return templates
}

func adaptivePipeTemplateIdentity(node *birdcfg.Node) (name, parent string, ok bool) {
	words := make([]string, 0, len(node.Head))
	for _, token := range node.Head {
		words = append(words, token.Text)
	}
	if len(words) < 3 || words[0] != "template" || words[1] != "pipe" {
		return "", "", false
	}
	if len(words) == 3 {
		return words[2], "", true
	}
	if len(words) == 5 && words[3] == "from" {
		return words[2], words[4], true
	}
	return "", "", false
}

func adaptiveEffectivePipePolicies(parent string, own [2]configmap.PipePolicy,
	templates map[string]adaptivePipeTemplate) [2]configmap.PipePolicy {
	effective := own
	visited := make(map[string]bool)
	for parent != "" && !visited[parent] {
		visited[parent] = true
		template, ok := templates[parent]
		if !ok {
			break
		}
		for at := range effective {
			if effective[at].Filter.Kind == configmap.PipeFilterUnset {
				effective[at] = template.policies[at]
			}
		}
		parent = template.parent
	}
	return effective
}

func adaptivePipeName(pipe configmap.Pipe) string {
	if pipe.Name != "" {
		return pipe.Name
	}
	return "Anonymous pipe"
}

func mergePolicyUsers(dst, src map[string][]adaptivePolicyPeerUse) {
	for name, uses := range src {
		for _, use := range uses {
			dst[name] = appendPolicyPeerUse(dst[name], use)
		}
	}
}
