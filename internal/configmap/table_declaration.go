package configmap

import (
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// TableDeclaration is one top-level table declaration: the network type and the
// name it declares. BIRD keeps every table in one symbol namespace, so two
// declarations of the same name are a config BIRD refuses.
type TableDeclaration struct {
	Family string
	Name   string
	Span   birdcfg.Span
}

// TableDeclarations lists the top-level table declarations of a config in the
// order the config reads them, every network type included. A draft that writes a
// channel binds one of these declarations; it never adds a table of its own.
func TableDeclarations(parsed *birdcfg.ParsedConfig) []TableDeclaration {
	return TableDeclarationsBefore(parsed, birdcfg.Span{})
}

func TableDeclarationsBefore(parsed *birdcfg.ParsedConfig, limit birdcfg.Span) []TableDeclaration {
	if parsed == nil || parsed.Root == nil {
		return nil
	}
	var tables []TableDeclaration
	collectTableDeclarations(&tables, parsed.Root, limit)
	return tables
}

func collectTableDeclarations(tables *[]TableDeclaration, file *birdcfg.File, limit birdcfg.Span) bool {
	for _, node := range file.Nodes {
		if node.Span == limit {
			return false
		}
		switch node.Kind {
		case birdcfg.NodeInclude:
			for _, child := range node.Include {
				if !collectTableDeclarations(tables, child, limit) {
					return false
				}
			}
		case birdcfg.NodeTable:
			if family, name := tableDeclaration(node); name != "" {
				*tables = append(*tables, TableDeclaration{Family: family, Name: name, Span: node.Span})
			}
		}
	}
	return true
}

func tableDeclaration(node *birdcfg.Node) (family, name string) {
	words := statementWords(node)
	if n := len(words); n > 0 && words[n-1] == "sorted" {
		words = words[:n-1]
	}
	at := len(words) - 2
	if at < 1 || words[at] != "table" {
		return "", ""
	}
	// "ipv6 sadr" is the only network type spelled with two words.
	family = strings.Join(words[:at], " ")
	if at > 1 && family != "ipv6 sadr" {
		return "", ""
	}
	return family, words[at+1]
}
