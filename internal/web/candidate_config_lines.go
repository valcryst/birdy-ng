package web

import "strings"

// candidateLine is one line of the masked candidate, numbered the way bird -p
// counts it.
type candidateLine struct {
	Number int
	Text   string
}

func candidateLines(text string) []candidateLine {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	out := make([]candidateLine, len(lines))
	for i, line := range lines {
		out[i] = candidateLine{Number: i + 1, Text: line}
	}
	return out
}
