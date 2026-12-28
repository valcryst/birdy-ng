package birdcfg

import (
	"strings"
	"testing"
)

// An option missing from the tables makes the whole config unreadable, so each one BIRD
// 3.3.4 documents for these protocols has to parse.
func TestParseFileAcceptsDocumentedProtocolOptions(t *testing.T) {
	common := []string{
		`disabled on;`, `restart time 5;`, `debug all;`, `debug { states };`, `mrtdump all;`, `router id 192.0.2.1;`,
		`hostname "h";`, `description "d";`, `vrf "v";`, `vrf default;`, `thread group g;`,
	}
	for _, protocol := range []string{
		"bfd", "bgp a", "bmp", "device", "direct", "kernel k", "ospf v2 o", "pipe p", "radv", "rpki r", "static s",
	} {
		for _, option := range common {
			assertParses(t, "protocol "+protocol+" { "+option+" }\n")
		}
	}

	for _, tt := range []struct {
		block   string
		options []string
	}{
		{"protocol bfd { @ }", []string{`accept ipv4 direct;`, `express thread group g;`}},
		{"protocol bgp a { @ }", []string{`disable after cease on;`, `disable after cease { cease, prefix limit hit };`}},
		{"protocol bmp { @ }", []string{`local address 192.0.2.1;`, `system description "d";`, `system name "n";`}},
		{"protocol ospf v2 o { @ }", []string{`vpn pe on;`}},
		{"protocol ospf v2 o { area 0 { @ }; }", []string{
			`stub cost 1;`, `stubnet 192.0.2.0/24;`, `stubnet 192.0.2.0/24 { hidden on; summary on; cost 5; };`,
		}},
		{`protocol ospf v2 o { area 0 { interface "e" { @ }; }; }`, []string{
			`ecmp weight 5;`, `link lsa suppression on;`, `neighbors { 192.0.2.1 eligible; };`, `rx buffer large;`,
			`tx class 0xc0;`, `tx dscp 48;`, `tx priority 7;`, `passwords { password "x"; };`,
		}},
		{`protocol radv { interface "e" { @ }; }`, []string{
			`router discovery on;`, `rdnss local on;`, `prefix ::/0 { skip on; pd preferred on; };`,
		}},
	} {
		for _, option := range tt.options {
			assertParses(t, strings.Replace(tt.block, "@", option, 1)+"\n")
		}
	}
}

func assertParses(t *testing.T, config string) {
	t.Helper()
	if _, diagnostics := ParseFile("bird.conf", config); len(diagnostics) != 0 {
		t.Errorf("%s: %s", strings.TrimSpace(config), diagnostics[0].Message)
	}
}
