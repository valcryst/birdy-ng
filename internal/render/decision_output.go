package render

import "strings"

// In BIRD, accept and reject inside a function terminate the caller's filter.
// A chain entry must return its verdict instead.
type decisionOutput struct {
	*strings.Builder
	callable bool
}

func filterDecisionOutput(b *strings.Builder) decisionOutput {
	return decisionOutput{Builder: b}
}

func callableDecisionOutput(b *strings.Builder) decisionOutput {
	return decisionOutput{Builder: b, callable: true}
}

func (d decisionOutput) accept() string {
	if d.callable {
		return "return true;"
	}
	return "accept;"
}

func (d decisionOutput) reject(message string) string {
	switch {
	case d.callable:
		return "return false;"
	case message == "":
		return "reject;"
	}
	return `reject "` + message + `";`
}
