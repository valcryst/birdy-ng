package birdcfg_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

var lexerTokenCases = []struct {
	name string
	src  string
	want []string
}{
	{
		name: "statement",
		src:  "router id 192.0.2.1;",
		want: []string{`keyword "router"`, `identifier "id"`, `ipv4 "192.0.2.1"`, `punctuation ";"`},
	},
	{
		name: "prefix without range",
		src:  "2001:db8::/48",
		want: []string{`prefix "2001:db8::/48"`},
	},
	{
		name: "prefix range",
		src:  "198.51.100.0/24{24,25}",
		want: []string{`prefix-range "198.51.100.0/24{24,25}"`},
	},
	{
		name: "prefix range with spaces",
		src:  "192.0.2.0/24 { 24, 25 }",
		want: []string{`prefix-range "192.0.2.0/24 { 24, 25 }"`},
	},
	{
		name: "division is not a prefix",
		src:  "6/2",
		want: []string{`number "6"`, `operator "/"`, `number "2"`},
	},
	{
		name: "range operator",
		src:  "1..2",
		want: []string{`number "1"`, `operator ".."`, `number "2"`},
	},
	{
		name: "number forms",
		src:  "0x4300 249",
		want: []string{`number "0x4300"`, `number "249"`},
	},
	{
		name: "string keeps comment characters",
		src:  `password "a#b /* c */";`,
		want: []string{`identifier "password"`, `string "\"a#b /* c */\""`, `punctuation ";"`},
	},
	{
		name: "path pattern brackets",
		src:  "[= 65000 =]",
		want: []string{`operator "[="`, `number "65000"`, `operator "=]"`},
	},
	{
		name: "operators",
		src:  "a && b || !c -> d",
		want: []string{
			`identifier "a"`, `operator "&&"`, `identifier "b"`, `operator "||"`,
			`operator "!"`, `identifier "c"`, `operator "->"`, `identifier "d"`,
		},
	},
}

func TestLexConfigTextSplitsTokens(t *testing.T) {
	for _, tt := range lexerTokenCases {
		t.Run(tt.name, func(t *testing.T) {
			tokens, diags := birdcfg.LexConfigText("bird.conf", tt.src)
			if len(diags) != 0 {
				t.Fatalf("LexConfigText(%q) reported %v", tt.src, diags)
			}
			if got := describeTokens(tokens); !slices.Equal(got, tt.want) {
				t.Errorf("LexConfigText(%q) = %v, want %v", tt.src, got, tt.want)
			}
		})
	}
}

func TestLexConfigTextKeepsTriviaAndPositions(t *testing.T) {
	src := "# head\nprotocol bgp PEER {\n\tpersist; /* tail */\n}\n"
	tokens, diags := birdcfg.LexConfigText("/etc/bird/bird.conf", src)
	if len(diags) != 0 {
		t.Fatalf("LexConfigText reported %v", diags)
	}

	var rebuilt strings.Builder
	var persist *birdcfg.Token
	for i, token := range tokens {
		for _, trivia := range token.Leading {
			rebuilt.WriteString(trivia.Text)
		}
		rebuilt.WriteString(token.Text)
		if token.Text == "persist" {
			persist = &tokens[i]
		}
	}
	if got := rebuilt.String(); got != src {
		t.Fatalf("token stream rebuilt %q, want %q", got, src)
	}
	if persist == nil {
		t.Fatal("no persist token in the stream")
	}
	if got, want := persist.Span.String(), "/etc/bird/bird.conf:3:2"; got != want {
		t.Errorf("persist is at %s, want %s", got, want)
	}
	var leading strings.Builder
	for _, trivia := range persist.Leading {
		leading.WriteString(trivia.Text)
	}
	if got, want := leading.String(), "\n\t"; got != want {
		t.Errorf("persist leads with %q, want %q", got, want)
	}
}

var lexerErrorCases = []struct {
	name string
	src  string
	want []string
}{
	{
		name: "unterminated string",
		src:  "\"open",
		want: []string{`bird.conf:1:1: lex error: unterminated string`},
	},
	{
		name: "unterminated block comment",
		src:  "/* open",
		want: []string{`bird.conf:1:1: lex error: unterminated block comment`},
	},
	{
		name: "nested block comment",
		src:  "/* a /* b */",
		want: []string{`bird.conf:1:1: lex error: nested block comment`},
	},
	{
		name: "unknown character",
		src:  "a\\b",
		want: []string{`bird.conf:1:2: lex error: unknown character "\\"`},
	},
}

func TestLexConfigTextReportsLexicalErrors(t *testing.T) {
	for _, tt := range lexerErrorCases {
		t.Run(tt.name, func(t *testing.T) {
			_, diags := birdcfg.LexConfigText("bird.conf", tt.src)
			got := make([]string, 0, len(diags))
			for _, diag := range diags {
				got = append(got, diag.String())
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("LexConfigText(%q) diagnostics = %v, want %v", tt.src, got, tt.want)
			}
		})
	}
}

func describeTokens(tokens []birdcfg.Token) []string {
	out := make([]string, 0, len(tokens))
	for _, token := range tokens {
		if token.Kind == birdcfg.TokenEOF {
			continue
		}
		out = append(out, fmt.Sprintf("%s %q", tokenKindLabel(token.Kind), token.Text))
	}
	return out
}

func tokenKindLabel(kind birdcfg.TokenKind) string {
	switch kind {
	case birdcfg.TokenIdentifier:
		return "identifier"
	case birdcfg.TokenKeyword:
		return "keyword"
	case birdcfg.TokenString:
		return "string"
	case birdcfg.TokenBytestring:
		return "bytestring"
	case birdcfg.TokenNumber:
		return "number"
	case birdcfg.TokenIPv4:
		return "ipv4"
	case birdcfg.TokenIPv6:
		return "ipv6"
	case birdcfg.TokenPrefix:
		return "prefix"
	case birdcfg.TokenPrefixRange:
		return "prefix-range"
	case birdcfg.TokenOperator:
		return "operator"
	case birdcfg.TokenPunctuation:
		return "punctuation"
	case birdcfg.TokenInvalid:
		return "invalid"
	case birdcfg.TokenEOF:
		return "eof"
	}
	return fmt.Sprintf("kind(%d)", kind)
}

var lexerBytestringAndSymbolCases = []struct {
	name string
	src  string
	want []string
}{
	{
		name: "hex prefix with pairs",
		src:  "secret hex:0a1B2c;",
		want: []string{`identifier "secret"`, `bytestring "hex:0a1B2c"`, `punctuation ";"`},
	},
	{
		name: "hex prefix with colons",
		src:  "hex:00:11:22",
		want: []string{`bytestring "hex:00:11:22"`},
	},
	{
		name: "empty hex prefix",
		src:  "hex: ;",
		want: []string{`bytestring "hex:"`, `punctuation ";"`},
	},
	{
		name: "ten unprefixed pairs",
		src:  "00112233445566778899",
		want: []string{`bytestring "00112233445566778899"`},
	},
	{
		name: "ten colon separated pairs",
		src:  "00:11:22:33:44:55:66:77:88:99",
		want: []string{`bytestring "00:11:22:33:44:55:66:77:88:99"`},
	},
	{
		name: "word with a hex run stays a word",
		src:  "aabbccddeeff00112233zz",
		want: []string{`identifier "aabbccddeeff00112233zz"`},
	},
	{
		name: "quoted symbol",
		src:  "define 'my-net.v4:x' = 1;",
		want: []string{
			`keyword "define"`, `identifier "'my-net.v4:x'"`, `operator "="`, `number "1"`, `punctuation ";"`,
		},
	},
}

func TestLexConfigTextReadsBytestringsAndQuotedSymbols(t *testing.T) {
	for _, tt := range lexerBytestringAndSymbolCases {
		t.Run(tt.name, func(t *testing.T) {
			tokens, diags := birdcfg.LexConfigText("bird.conf", tt.src)
			if len(diags) != 0 {
				t.Fatalf("LexConfigText(%q) reported %v", tt.src, diags)
			}
			if got := describeTokens(tokens); !slices.Equal(got, tt.want) {
				t.Errorf("LexConfigText(%q) = %v, want %v", tt.src, got, tt.want)
			}
		})
	}
}

func TestLexConfigTextReportsBadQuotedSymbols(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"'open\nx", `bird.conf:1:1: lex error: unterminated symbol`},
		{"'a b'", `bird.conf:1:1: lex error: invalid character in quoted symbol`},
	} {
		_, diags := birdcfg.LexConfigText("bird.conf", tt.src)
		if len(diags) == 0 || diags[0].String() != tt.want {
			t.Errorf("LexConfigText(%q) diagnostics = %v, want first %q", tt.src, diags, tt.want)
		}
	}
}
