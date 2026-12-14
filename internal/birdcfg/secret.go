package birdcfg

import (
	"fmt"
	"slices"
	"strings"
)

// MaskedSecret is what every masked render writes, so a masked live file still
// compares equal to one.
const MaskedSecret = "********"

// MaskConfigSecrets returns cfg with the literal after `password` (a BGP, OSPF or
// RIP session) and after `secret` (a TCP-AO key) replaced by MaskedSecret.
//
// It rewrites the literals at the spans the lexer found, not their values as text: a
// two-byte secret such as "as" would otherwise mangle every unrelated diff line. An
// error means the text does not lex, and a caller that shows the config to a remote
// reader must then withhold it: an unterminated literal leaves the extent of a
// secret unknown.
func MaskConfigSecrets(cfg string) (string, error) {
	secrets, diagnostics := findConfigSecrets(cfg)
	if len(diagnostics) != 0 {
		return "", secretLexError(diagnostics[0])
	}
	return maskSecretSpans(cfg, secrets), nil
}

// RedactConfigSecrets masks what the lexer read even in a text that does not lex; a
// literal it could not close keeps its missing quote, so a masked render still fails
// `bird -p` where the real config fails.
//
// Use it only where a wrong extent is acceptable; MaskConfigSecrets is the strict form.
func RedactConfigSecrets(cfg string) string {
	// The literals the lexer did read are secrets even in a broken text.
	secrets, _ := findConfigSecrets(cfg)
	return maskSecretSpans(cfg, secrets)
}

// SecretMasker removes the config's session secrets from text without token
// boundaries, such as `bird -p` output. A config that does not lex has no masker;
// see NewSecretMasker.
type SecretMasker struct {
	// values is longest first, so a secret that contains another one is removed in
	// one piece instead of leaving its tail behind.
	values []string
}

// An error means the text does not lex and the caller must withhold it: without the
// secrets to remove, no text derived from the config can be shown.
func NewSecretMasker(cfg string) (*SecretMasker, error) {
	secrets, diagnostics := findConfigSecrets(cfg)
	if len(diagnostics) != 0 {
		return nil, secretLexError(diagnostics[0])
	}
	values := make([]string, 0, len(secrets))
	for _, secret := range secrets {
		values = append(values, secret.value)
	}
	slices.SortFunc(values, func(a, b string) int { return len(b) - len(a) })
	return &SecretMasker{values: values}, nil
}

// Values are replaced, so this is for text without the config's token boundaries.
func (m *SecretMasker) MaskText(text string) string {
	for _, value := range m.values {
		text = strings.ReplaceAll(text, value, MaskedSecret)
	}
	return text
}

// configSecret is one session secret: its value and the byte range of its literal,
// quotes included.
type configSecret struct {
	value string
	start int
	end   int
	// closed is false for a literal the lexer stopped at a line break, whose bytes
	// are the beginning of a secret without its closing quote.
	closed bool
	mask   string
}

// Follow define references so masking covers credentials stored outside the session block.
func findConfigSecrets(cfg string) ([]configSecret, []Diagnostic) {
	tokens, diagnostics := LexConfigText("bird.conf", cfg)
	operands := secretOperandRanges(tokens)
	names := identifierNames(tokens, operands)
	defines := constantDefines(tokens)
	for grown := true; grown; {
		grown = false
		for _, define := range defines {
			if _, secret := names[define.name]; !secret {
				continue
			}
			for name := range identifierNames(tokens, []tokenRange{define.value}) {
				if _, known := names[name]; !known {
					names[name] = struct{}{}
					grown = true
				}
			}
		}
	}
	for _, define := range defines {
		if _, secret := names[define.name]; secret {
			operands = append(operands, define.value)
		}
	}
	return secretLiterals(tokens, operands), diagnostics
}

type tokenRange struct{ from, to int }

type constantDefine struct {
	name  string
	value tokenRange
}

func secretOperandRanges(tokens []Token) []tokenRange {
	var ranges []tokenRange
	for i := 0; i+1 < len(tokens); i++ {
		if !carriesSessionSecret(symbolName(tokens[i])) || tokens[i+1].Text == "{" ||
			(i > 0 && tokens[i-1].Text == "define") {
			continue
		}
		start := i + 1
		end := secretTermEnd(tokens, start)
		for end+1 < len(tokens) && tokens[end].Text == "++" {
			end = secretTermEnd(tokens, end+1)
		}
		ranges = append(ranges, tokenRange{start, end})
	}
	return ranges
}

func secretTermEnd(tokens []Token, start int) int {
	if tokens[start].Text == "(" {
		return groupEnd(tokens, start)
	}
	if start+1 < len(tokens) && tokens[start+1].Text == "(" {
		return groupEnd(tokens, start+1)
	}
	return start + 1
}

// Mask through EOF if a broken group leaves the end of a secret unclear.
func groupEnd(tokens []Token, open int) int {
	depth := 0
	for i := open; i < len(tokens); i++ {
		switch tokens[i].Text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return len(tokens)
}

func constantDefines(tokens []Token) []constantDefine {
	var defines []constantDefine
	for i := 0; i+3 < len(tokens); i++ {
		if tokens[i].Kind != TokenKeyword || tokens[i].Text != "define" || tokens[i+2].Text != "=" {
			continue
		}
		end, depth := i+3, 0
		for ; end < len(tokens) && tokens[end].Kind != TokenEOF; end++ {
			text := tokens[end].Text
			if text == ";" && depth == 0 {
				break
			}
			switch text {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				depth--
			}
		}
		defines = append(defines, constantDefine{name: symbolName(tokens[i+1]), value: tokenRange{i + 3, end}})
	}
	return defines
}

func identifierNames(tokens []Token, ranges []tokenRange) map[string]struct{} {
	names := map[string]struct{}{}
	for _, r := range ranges {
		for _, token := range tokens[r.from:min(r.to, len(tokens))] {
			if token.Kind == TokenIdentifier {
				names[symbolName(token)] = struct{}{}
			}
		}
	}
	return names
}

func secretLiterals(tokens []Token, ranges []tokenRange) []configSecret {
	selected := make([]bool, len(tokens))
	for _, r := range ranges {
		for i := r.from; i < min(r.to, len(tokens)); i++ {
			selected[i] = true
		}
	}
	var secrets []configSecret
	for i, token := range tokens {
		if !selected[i] {
			continue
		}
		if secret, ok := literalSecret(token); ok {
			secrets = append(secrets, secret)
		}
	}
	return secrets
}

func literalSecret(token Token) (configSecret, bool) {
	var value, mask string
	closed := true
	switch token.Kind {
	case TokenString:
		value = strings.TrimSuffix(strings.TrimPrefix(token.Text, `"`), `"`)
		closed = len(token.Text) > 1 && strings.HasSuffix(token.Text, `"`)
		if !closed {
			value = strings.TrimPrefix(token.Text, `"`)
		}
	case TokenBytestring:
		// Kept whole: "hex:" is not a secret, but the pairs alone are short enough to
		// match inside unrelated text.
		value, mask = token.Text, maskedBytestring
	default:
		return configSecret{}, false
	}
	// An empty literal has no value to hide, and masking it would show up as a
	// change on every diff.
	if value == "" || value == bytestringHexPrefix {
		return configSecret{}, false
	}
	return configSecret{value: value, start: token.Span.Start.Offset, end: token.Span.End.Offset, closed: closed, mask: mask}, true
}

func symbolName(token Token) string {
	if token.Kind != TokenIdentifier && token.Kind != TokenKeyword {
		return ""
	}
	return strings.TrimSuffix(strings.TrimPrefix(token.Text, "'"), "'")
}

func carriesSessionSecret(key string) bool {
	return key == "password" || key == "secret" || key == "key"
}

// RestoreConfigSecretMasks keeps secret literals server-side when an editor posts
// the masked body. A masked value without a corresponding source literal is invalid.
func RestoreConfigSecretMasks(original, body string) (string, error) {
	return RebaseConfigSecretMasks(original, "", body)
}

// RebaseConfigSecretMasks restores masks against the shown revision, retaining a
// mask only if the saved revision would restore the same literal again.
func RebaseConfigSecretMasks(shown, saved, body string) (string, error) {
	before, _ := findConfigSecrets(shown)
	baseline, _ := findConfigSecrets(saved)
	after, diagnostics := findConfigSecrets(body)
	if len(diagnostics) != 0 {
		return "", secretLexError(diagnostics[0])
	}
	var out strings.Builder
	last := 0
	for i, secret := range after {
		if secret.value != MaskedSecret && secret.value != maskedBytestring {
			continue
		}
		if len(before) != len(after) {
			return "", fmt.Errorf("replace masked secrets explicitly when changing the number of secrets")
		}
		literal := shown[before[i].start:before[i].end]
		if len(baseline) == len(after) && literal == saved[baseline[i].start:baseline[i].end] {
			continue
		}
		out.WriteString(body[last:secret.start])
		out.WriteString(literal)
		last = secret.end
	}
	out.WriteString(body[last:])
	return out.String(), nil
}

// The bytes around each mask stay exactly as written.
func maskSecretSpans(cfg string, secrets []configSecret) string {
	var masked strings.Builder
	masked.Grow(len(cfg))
	last := 0
	for _, secret := range secrets {
		masked.WriteString(cfg[last:secret.start])
		masked.WriteString(maskedLiteral(secret))
		last = secret.end
	}
	masked.WriteString(cfg[last:])
	return masked.String()
}

const maskedBytestring = "hex:2a2a2a2a2a2a2a2a"

func maskedLiteral(secret configSecret) string {
	if secret.mask != "" {
		return secret.mask
	}
	if secret.closed {
		return `"` + MaskedSecret + `"`
	}
	return `"` + MaskedSecret
}

// The first lexical problem is all a caller needs to say why the text is withheld.
func secretLexError(first Diagnostic) error {
	return fmt.Errorf("mask config secrets: the text does not lex, first problem at %s", first)
}
