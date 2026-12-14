package birdcfg_test

import (
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// A secret is replaced where its literal stands, not by value: a two-byte password
// would otherwise rewrite every line that happens to contain those bytes.
func TestMaskConfigSecretsReplacesOnlyTheSecretLiterals(t *testing.T) {
	const cfg = `protocol bgp PEER {
	local as 65001;
	description "as";
	password "as";
	authentication ao;
	keys { key { send id 1; recv id 2; secret "ao"; }; };
}
`
	const want = `protocol bgp PEER {
	local as 65001;
	description "as";
	password "********";
	authentication ao;
	keys { key { send id 1; recv id 2; secret "********"; }; };
}
`
	got, err := birdcfg.MaskConfigSecrets(cfg)
	if err != nil {
		t.Fatalf("MaskConfigSecrets: %v", err)
	}
	if got != want {
		t.Errorf("MaskConfigSecrets:\n%s\nwant:\n%s", got, want)
	}
}

// A literal the lexer could not close leaves the extent of a secret unknown, so the
// strict path returns no text at all.
func TestMaskConfigSecretsRefusesTextThatDoesNotLex(t *testing.T) {
	got, err := birdcfg.MaskConfigSecrets("protocol bgp PEER {\n  password \"s3cret-value;\n}\n")
	if err == nil || !strings.HasPrefix(err.Error(), "mask config secrets: ") {
		t.Fatalf("MaskConfigSecrets error = %v, want a mask config secrets error", err)
	}
	if got != "" {
		t.Errorf("MaskConfigSecrets returned %q, want no text", got)
	}
}

func TestMaskConfigSecretsMasksBytestringsAndConstantExpressions(t *testing.T) {
	const cfg = `define PW = "top" + "secret";
define CHAIN = PW;
define 'ao-key' = hex:0a0b0c;
define UNRELATED = "keep";
protocol bgp PEER {
	password ("inline" + "x");
	'password' CHAIN;
	keys { key { secret 00112233445566778899; }; key { secret 'ao-key'; }; key { secret hex:aa:bb; }; };
	description "keep";
}
`
	const want = `define PW = "********" + "********";
define CHAIN = PW;
define 'ao-key' = hex:2a2a2a2a2a2a2a2a;
define UNRELATED = "keep";
protocol bgp PEER {
	password ("********" + "********");
	'password' CHAIN;
	keys { key { secret hex:2a2a2a2a2a2a2a2a; }; key { secret 'ao-key'; }; key { secret hex:2a2a2a2a2a2a2a2a; }; };
	description "keep";
}
`
	got, err := birdcfg.MaskConfigSecrets(cfg)
	if err != nil {
		t.Fatalf("MaskConfigSecrets: %v", err)
	}
	if got != want {
		t.Errorf("MaskConfigSecrets:\n%s\nwant:\n%s", got, want)
	}
	restored, err := birdcfg.RestoreConfigSecretMasks(cfg, got)
	if err != nil || restored != cfg {
		t.Errorf("RestoreConfigSecretMasks = %q, %v, want the original config", restored, err)
	}
}

func TestMaskConfigSecretsMasksUnbalancedExpressionLiterals(t *testing.T) {
	got := birdcfg.RedactConfigSecrets("protocol bgp P {\n\tpassword (\"leak\" + \"x\";\n}\n")
	if strings.Contains(got, "leak") {
		t.Errorf("RedactConfigSecrets left the literal readable: %q", got)
	}
}

func TestSecretMaskerRemovesBytestringAndDefineValues(t *testing.T) {
	masker, err := birdcfg.NewSecretMasker("define PW = \"hunter22\";\nprotocol bgp P { password PW; secret hex:cafe01; }\n")
	if err != nil {
		t.Fatalf("NewSecretMasker: %v", err)
	}
	got := masker.MaskText("bad hunter22 and hex:cafe01")
	if want := "bad ******** and ********"; got != want {
		t.Errorf("MaskText = %q, want %q", got, want)
	}
}
