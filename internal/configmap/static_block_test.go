package configmap_test

import (
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const staticBlocksConfig = `router id 192.0.2.1;
protocol static PLAIN4 {
  description "keep this option";
  ipv4 {
    # keep channel note
    table T_LAB;
    preference 100;
  };
  check link;
  igp table IGP4;
  route 0.0.0.0/0 via 198.51.100.130;
  route 10.0.0.0/8 via 198.51.100.10 weight 2 via 198.51.100.20 bfd via 192.0.2.1;
  route 203.0.113.0/24 blackhole;
  route 10.2.0.0/24 via "arc0";
  route 10.2.2.0/24 via 192.0.2.1 dev "eth0" onlink;
  route 10.3.0.0/24 recursive 192.0.2.1;
  route 10.4.0.0/24 prohibit;
  route 10.5.0.0/24 unreachable;
  route 10.6.0.0/24 drop;
  route 10.7.0.0/24 reject;
  route 10.8.0.0/24 blackhole {
    igp_metric = 10;
  };
  route 10.9.0.0/24 via 198.51.100.100 { # keep filter note
    ospf_metric1 = 20;
  };
  route 10.9.0.0/24 blackhole;
}
protocol static {
  ipv6;
  route 2001:db8:10::/48 via 2001:db8:1::1;
  route ::/0 unreachable;
  route 2001:db8:20::/48 via fe80::10%eth0;
  route 2001:db8:30::/48 via fe80::20%'eth1.60';
}
`

func TestStaticBlocksProjectDocsRoutesAndRoundTrip(t *testing.T) {
	parsed, _ := parseConfigFiles(t, birdConf(staticBlocksConfig))

	blocks := configmap.StaticBlocks(parsed)

	requireEqual(t, "static blocks", len(blocks), 2)
	plain, anonymous := blocks[0], blocks[1]
	assertEqual(t, "plain name", plain.Name, "PLAIN4")
	assertEqual(t, "plain family", plain.Family, "ipv4")
	assertEqual(t, "plain table", plain.Table, "T_LAB")
	assertEqual(t, "plain igp table", plain.IGPTable, "IGP4")
	assertEqual(t, "plain check link", plain.CheckLink, "on")
	assertEqual(t, "plain form problem", plain.FormProblem, "")
	assertEqual(t, "plain offset", plain.Offset, strings.Index(staticBlocksConfig, "protocol static PLAIN4"))
	assertEqual(t, "plain file hash present", plain.FileHash != "", true)
	requireEqual(t, "plain routes", len(plain.Routes), 13)
	assertEqual(t, "default route prefix", plain.Routes[0].Prefix, "0.0.0.0/0")
	assertEqual(t, "default route clause", plain.Routes[0].Clause, "via 198.51.100.130")
	assertEqual(t, "multipath clause", plain.Routes[1].Clause,
		"via 198.51.100.10 weight 2 via 198.51.100.20 bfd via 192.0.2.1")
	assertEqual(t, "blackhole clause", plain.Routes[2].Clause, "blackhole")
	assertEqual(t, "interface clause", plain.Routes[3].Clause, `via "arc0"`)
	assertEqual(t, "nexthop options clause", plain.Routes[4].Clause, `via 192.0.2.1 dev "eth0" onlink`)
	assertEqual(t, "recursive clause", plain.Routes[5].Clause, "recursive 192.0.2.1")
	assertEqual(t, "prohibit clause", plain.Routes[6].Clause, "prohibit")
	assertEqual(t, "unreachable clause", plain.Routes[7].Clause, "unreachable")
	assertEqual(t, "drop clause", plain.Routes[8].Clause, "drop")
	assertEqual(t, "reject clause", plain.Routes[9].Clause, "reject")
	assertEqual(t, "filter block clause", plain.Routes[10].Clause, "blackhole {\n    igp_metric = 10;\n  }")
	assertEqual(t, "per-route filter clause", plain.Routes[11].Clause, "via 198.51.100.100 { # keep filter note\n    ospf_metric1 = 20;\n  }")
	assertEqual(t, "duplicate prefix", plain.Routes[12].Prefix, "10.9.0.0/24")
	assertEqual(t, "duplicate prefix clause", plain.Routes[12].Clause, "blackhole")

	assertEqual(t, "anonymous name", anonymous.Name, "")
	assertEqual(t, "anonymous family", anonymous.Family, "ipv6")
	assertEqual(t, "anonymous table", anonymous.Table, "")
	assertEqual(t, "anonymous form problem", anonymous.FormProblem, "")
	requireEqual(t, "anonymous routes", len(anonymous.Routes), 4)
	assertEqual(t, "ipv6 default route", anonymous.Routes[1].Prefix, "::/0")
	assertEqual(t, "ipv6 link-local clause", anonymous.Routes[2].Clause, "via fe80::10%eth0")
	assertEqual(t, "ipv6 quoted scope clause", anonymous.Routes[3].Clause, "via fe80::20%'eth1.60'")

	for _, block := range blocks {
		got, ok := configmap.ParseStaticBlock(block.Code)
		if !ok {
			t.Fatalf("ParseStaticBlock refused %q", block.Code)
		}
		assertEqual(t, "round trip name", got.Name, block.Name)
		assertEqual(t, "round trip family", got.Family, block.Family)
		assertEqual(t, "round trip table", got.Table, block.Table)
		assertEqual(t, "round trip igp table", got.IGPTable, block.IGPTable)
		assertEqual(t, "round trip check link", got.CheckLink, block.CheckLink)
		assertEqual(t, "round trip code", got.Code, block.Code)
		assertEqual(t, "round trip route count", len(got.Routes), len(block.Routes))
	}
}

func TestStaticBlocksOfferOtherStaticTypesAsSource(t *testing.T) {
	const src = `protocol static FLOW4 {
  flow4;
  route flow4 {
    dst 10.0.0.0/8;
    port > 24 && < 30;
  };
}
protocol static ASPA {
  aspa;
  route aspa 64500 providers 64501, 64502;
}
protocol static MPLS {
  ipv6;
  mpls;
  route 2001:db8:1:1/64 mpls 100 via 2001:db8:1:2::1/64 mpls 200;
}
`
	parsed, _ := parseConfigFiles(t, birdConf(src))

	blocks := configmap.StaticBlocks(parsed)

	requireEqual(t, "static blocks", len(blocks), 3)
	assertStrings(t, "families", []string{blocks[0].Family, blocks[1].Family, blocks[2].Family},
		[]string{"flow4", "aspa", "ipv6"})
	const sourceOnly = "the form covers IPv4, IPv6 and ROA routes; edit any other type as a BIRD block"
	for at, block := range blocks {
		assertEqual(t, "form problem", block.FormProblem, sourceOnly)
		assertEqual(t, "read only", block.ReadOnly, false)
		assertEqual(t, "code", block.Code, "protocol static "+strings.TrimSpace(strings.Split(src, "protocol static ")[at+1]))
		got, ok := configmap.ParseStaticBlock(block.Code)
		if !ok || got.FormProblem != sourceOnly {
			t.Errorf("ParseStaticBlock of block %d = %+v, %v; want a source-only block", at, got, ok)
		}
	}
	if _, err := blocks[0].Build("FLOW4", "flow4", "", "", "", nil); err == nil {
		t.Error("Build accepted a read-only flow block")
	}
}

func TestStaticBlockBuildEditsROARoutes(t *testing.T) {
	const src = `protocol static ROA4 {
  roa4 { table r4; };
  route 192.0.2.0/24 max 24 as 64500;     # documentation
  route 198.51.100.0/24 max MAXLEN as (64000 + 501);
}`
	block, ok := configmap.ParseStaticBlock(src)
	if !ok || block.FormProblem != "" {
		t.Fatalf("ParseStaticBlock = %+v, %v; want a block the form can edit", block, ok)
	}
	routes := append([]configmap.StaticBlockRoute{}, block.Routes...)
	routes[0].Clause = "max 25 as 64500"
	got, err := block.Build("ROA4", "roa4", "r4", "", "", routes)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "edited block", got, strings.Replace(src, "max 24 as", "max 25 as", 1))

	for name, test := range map[string]struct {
		family string
		route  configmap.StaticBlockRoute
		want   string
	}{
		"no origin":      {"roa4", configmap.StaticBlockRoute{Prefix: "192.0.2.0/24", Clause: "max 24 as"}, "a max length and an origin AS"},
		"no max length":  {"roa4", configmap.StaticBlockRoute{Prefix: "192.0.2.0/24", Clause: "max as 64500"}, "a max length and an origin AS"},
		"next hop":       {"roa4", configmap.StaticBlockRoute{Prefix: "192.0.2.0/24", Clause: "blackhole"}, "a max length and an origin AS"},
		"other family":   {"roa6", configmap.StaticBlockRoute{Prefix: "192.0.2.0/24", Clause: "max 24 as 64500"}, "address family"},
		"ROA in a route": {"ipv4", configmap.StaticBlockRoute{Prefix: "192.0.2.0/24", Clause: "max 24 as 64500"}, "static route model"},
	} {
		if _, err := (configmap.StaticBlock{}).Build("NEW", test.family, "", "", "", []configmap.StaticBlockRoute{test.route}); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: Build error = %v, want containing %q", name, err, test.want)
		}
	}
}

func TestStaticBlocksMarkIncludedBlocksReadOnly(t *testing.T) {
	const src = `template static BASE4 {
  ipv4;
}
protocol static INHERITED4 from BASE4 {
  route 192.0.2.0/24 blackhole;
}
protocol static INCLUDED4 {
  ipv4;
  include "included-block.conf";
}
protocol static PLAIN4 {
  ipv4;
}
`
	parsed, _ := parseConfigFiles(t, map[string]string{
		"bird.conf":           src,
		"included-block.conf": "route 198.51.100.0/24 blackhole;\n",
	})

	blocks := configmap.StaticBlocks(parsed)

	requireEqual(t, "static blocks", len(blocks), 3)
	inherited, included, plain := blocks[0], blocks[1], blocks[2]
	assertEqual(t, "inherited name", inherited.Name, "INHERITED4")
	assertEqual(t, "inherited form problem", inherited.FormProblem,
		"the config inherits this static block from a template, so edit the source")
	assertEqual(t, "inherited read only", inherited.ReadOnly, false)
	assertEqual(t, "included name", included.Name, "INCLUDED4")
	assertEqual(t, "included form problem", included.FormProblem,
		"the block carries an include, which the draft does not allow")
	assertEqual(t, "included read only", included.ReadOnly, true)
	assertEqual(t, "plain form problem", plain.FormProblem, "")
	assertEqual(t, "plain read only", plain.ReadOnly, false)

	assertRefused(t, parsed, configmap.Draft{StaticBlocks: []configmap.StaticBlockDraft{{
		Kind: configmap.ChangeDelete, File: included.File, FileHash: included.FileHash, Offset: included.Offset,
	}}}, "the block carries an include, which the draft does not allow")
}

func TestStaticBlocksKeepDualFamilyIGPTablesSourceEditable(t *testing.T) {
	const src = `ipv4 table IGPV4;
ipv6 table IGPV6;
protocol static DUAL4 {
  ipv4;
  igp table IGPV4;
  igp table IGPV6;
  route 192.0.2.0/24 via 192.0.2.1;
}
`
	const wantProblem = "the block declares more than one IGP table; the form edits a single table, so edit the source"
	const wantCode = `protocol static DUAL4 {
  ipv4;
  igp table IGPV4;
  igp table IGPV6;
  route 192.0.2.0/24 via 192.0.2.1;
}`
	parsed, root := parseConfigFiles(t, birdConf(src))

	block := configmap.StaticBlocks(parsed)[0]

	assertEqual(t, "form problem", block.FormProblem, wantProblem)
	assertEqual(t, "read only", block.ReadOnly, false)
	assertEqual(t, "first igp table", block.IGPTable, "IGPV4")
	assertEqual(t, "code", block.Code, wantCode)
	parsedBlock, ok := configmap.ParseStaticBlock(block.Code)
	if !ok {
		t.Fatalf("ParseStaticBlock refused %q", block.Code)
	}
	assertEqual(t, "parsed form problem", parsedBlock.FormProblem, wantProblem)
	assertEqual(t, "parsed read only", parsedBlock.ReadOnly, false)
	assertEqual(t, "parsed igp table", parsedBlock.IGPTable, "IGPV4")

	updated := with(block.Code, "via 192.0.2.1", "blackhole")
	candidate := applyDraft(t, parsed, root, configmap.Draft{StaticBlocks: []configmap.StaticBlockDraft{{
		Kind: configmap.ChangeUpdate, File: block.File, FileHash: block.FileHash, Offset: block.Offset,
		Name: "DUAL4", Block: updated,
	}}})
	want := with(src, "route 192.0.2.0/24 via 192.0.2.1;", "route 192.0.2.0/24 blackhole;")
	if got := candidate["bird.conf"]; got != want {
		t.Errorf("bird.conf after source edit:\n%s\nwant:\n%s", got, want)
	}
}

func TestStaticBlockBuildRendersNewBlockAndValidatesInput(t *testing.T) {
	routes := []configmap.StaticBlockRoute{
		{Prefix: "0.0.0.0/0", Clause: "via 198.51.100.130"},
		{Prefix: "10.0.0.0/8", Clause: "via 198.51.100.10 weight 2 via 198.51.100.20 bfd"},
		{Prefix: "203.0.113.0/24", Clause: "blackhole"},
		{Prefix: "10.9.0.0/24", Clause: `via "arc0"`},
	}
	got, err := (configmap.StaticBlock{}).Build("LAB4", "ipv4", "T_LAB", "IGP4", "on", routes)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	want := `protocol static LAB4 {
  ipv4 { table T_LAB; };
  check link on;
  igp table IGP4;
  route 0.0.0.0/0 via 198.51.100.130;
  route 10.0.0.0/8 via 198.51.100.10 weight 2 via 198.51.100.20 bfd;
  route 203.0.113.0/24 blackhole;
  route 10.9.0.0/24 via "arc0";
}`
	if got != want {
		t.Errorf("Build =\n%s\nwant:\n%s", got, want)
	}
	plain, err := (configmap.StaticBlock{}).Build("EMPTY6", "ipv6", "", "", "", []configmap.StaticBlockRoute{
		{Prefix: "::/0", Clause: "unreachable"},
		{Prefix: "2001:db8:10::/48", Clause: "via 2001:db8:1::1"},
	})
	if err != nil {
		t.Fatalf("Build IPv6: %v", err)
	}
	const wantPlain = `protocol static EMPTY6 {
  ipv6;
  route ::/0 unreachable;
  route 2001:db8:10::/48 via 2001:db8:1::1;
}`
	if plain != wantPlain {
		t.Errorf("Build IPv6 =\n%s\nwant:\n%s", plain, wantPlain)
	}

	invalid := []struct {
		name     string
		build    func() (string, error)
		contains string
	}{
		{
			name: "new block without a name",
			build: func() (string, error) {
				return (configmap.StaticBlock{}).Build("", "ipv4", "", "", "", nil)
			},
			contains: "a new static block needs a name",
		},
		{
			name: "family without form fields",
			build: func() (string, error) {
				return (configmap.StaticBlock{}).Build("FLOW", "flow4", "", "", "", nil)
			},
			contains: "edits only IPv4, IPv6 and ROA",
		},
		{
			name: "route of the other family",
			build: func() (string, error) {
				return (configmap.StaticBlock{}).Build("LAB4", "ipv4", "", "", "", []configmap.StaticBlockRoute{
					{Prefix: "2001:db8::/48", Clause: "blackhole"},
				})
			},
			contains: "the route's address family is not the one the protocol declares",
		},
		{
			name: "prefix with host bits",
			build: func() (string, error) {
				return (configmap.StaticBlock{}).Build("LAB4", "ipv4", "", "", "", []configmap.StaticBlockRoute{
					{Prefix: "192.0.2.1/24", Clause: "blackhole"},
				})
			},
			contains: "the value is not a single prefix",
		},
		{
			name: "route without a documented action",
			build: func() (string, error) {
				return (configmap.StaticBlock{}).Build("LAB4", "ipv4", "", "", "", []configmap.StaticBlockRoute{
					{Prefix: "192.0.2.0/24", Clause: "bogus 192.0.2.1"},
				})
			},
			contains: "birdy's static route model takes via",
		},
		{
			name: "route clause that injects another statement",
			build: func() (string, error) {
				return (configmap.StaticBlock{}).Build("LAB4", "ipv4", "", "", "", []configmap.StaticBlockRoute{
					{Prefix: "192.0.2.0/24", Clause: "blackhole; route 203.0.113.0/24 blackhole"},
				})
			},
			contains: "the route clause does not parse as BIRD statements",
		},
		{
			name: "route clause that closes the block",
			build: func() (string, error) {
				return (configmap.StaticBlock{}).Build("LAB4", "ipv4", "", "", "", []configmap.StaticBlockRoute{
					{Prefix: "192.0.2.0/24", Clause: "blackhole; }\nprotocol device {"},
				})
			},
			contains: "the route clause does not parse as BIRD statements",
		},
		{
			name: "check link value not a switch",
			build: func() (string, error) {
				return (configmap.StaticBlock{}).Build("LAB4", "ipv4", "", "", "maybe", nil)
			},
			contains: "the value is not one of the values BIRD takes for this option",
		},
	}
	for _, test := range invalid {
		t.Run(test.name, func(t *testing.T) {
			_, err := test.build()
			if err == nil || !strings.Contains(err.Error(), test.contains) {
				t.Fatalf("Build error = %v, want containing %q", err, test.contains)
			}
		})
	}

	for _, text := range []string{
		"protocol static P;",
		"protocol static P extra {}",
		"protocol static P {}\nprotocol static Q {}",
		"protocol static P {}\ninclude \"other.conf\";",
		"protocol static P {\n  include \"other.conf\";\n}",
		"template static P {}",
		"protocol static P {\n  route 192.0.2.0/24 blackhole;",
	} {
		if _, ok := configmap.ParseStaticBlock(text); ok {
			t.Errorf("ParseStaticBlock accepted %q", text)
		}
	}
}

const preservableStaticBlock = `protocol static KEEP4 {
  description "keep me";
  ipv4 {
    # keep channel note
    table T_OLD;
    preference 100;
  };
  check link; # keep check comment
  igp table IGP_OLD;
  # keep block note
  route 192.0.2.0/24 via 192.0.2.1; # keep route comment
  route 198.51.100.0/24 blackhole {
    igp_metric = 10; # keep filter comment
  };
  route 198.18.0.0/15 reject;
}
`

func TestStaticBlockBuildPreservesBytesDuringTargetedEdits(t *testing.T) {
	parsed, _ := parseConfigFiles(t, birdConf(preservableStaticBlock))
	block := configmap.StaticBlocks(parsed)[0]
	routes := []configmap.StaticBlockRoute{
		{Prefix: "192.0.2.0/24", Clause: "unreachable"},
		{Prefix: "198.51.100.0/24", Clause: "blackhole {\n    igp_metric = 10; # keep filter comment\n  }"},
		{Prefix: "198.18.0.0/15", Clause: "reject"},
		{Prefix: "203.0.113.0/24", Clause: "via 192.0.2.9"},
	}

	got, err := block.Build("KEEP4_NEW", "ipv4", "T_NEW", "IGP_NEW", "off", routes)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	want := `protocol static KEEP4_NEW {
  description "keep me";
  ipv4 {
    # keep channel note
    table T_NEW;
    preference 100;
  };
  check link off; # keep check comment
  igp table IGP_NEW;
  # keep block note
  route 192.0.2.0/24 unreachable; # keep route comment
  route 198.51.100.0/24 blackhole {
    igp_metric = 10; # keep filter comment
  };
  route 198.18.0.0/15 reject;
  route 203.0.113.0/24 via 192.0.2.9;
}`
	if got != want {
		t.Errorf("Build =\n%s\nwant:\n%s", got, want)
	}

	cleared, err := block.Build("KEEP4", "ipv4", "", "", "", []configmap.StaticBlockRoute{
		{Prefix: "198.18.0.0/15", Clause: "reject"},
	})
	if err != nil {
		t.Fatalf("Build clearing options and routes: %v", err)
	}
	wantCleared := `protocol static KEEP4 {
  description "keep me";
  ipv4 {
    # keep channel note
    preference 100;
  };
  # keep check comment
  # keep block note
  # keep route comment
  route 198.18.0.0/15 reject;
}`
	if cleared != wantCleared {
		t.Errorf("Build cleared =\n%s\nwant:\n%s", cleared, wantCleared)
	}
}

func TestStaticBlockBuildEditsChannelsAndOptions(t *testing.T) {
	cases := []struct {
		name      string
		source    string
		family    string
		table     string
		igpTable  string
		checkLink string
		want      string
	}{
		{
			name:   "table added to a bare channel",
			source: "protocol static S {\n  ipv4;\n  route 192.0.2.0/24 blackhole;\n}",
			family: "ipv4",
			table:  "T_NEW",
			want:   "protocol static S {\n  ipv4 { table T_NEW; };\n  route 192.0.2.0/24 blackhole;\n}",
		},
		{
			name:   "table cleared from a one-table channel",
			source: "protocol static S {\n  ipv4 { table T_OLD; };\n  route 192.0.2.0/24 blackhole;\n}",
			family: "ipv4",
			want:   "protocol static S {\n  ipv4;\n  route 192.0.2.0/24 blackhole;\n}",
		},
		{
			name:   "family changes while channel options and comments stay",
			source: "protocol static S {\n  ipv4 {\n    # keep\n    table T;\n    preference 100;\n  };\n  route 192.0.2.0/24 blackhole;\n}",
			family: "ipv6",
			table:  "T",
			want:   "protocol static S {\n  ipv6 {\n    # keep\n    table T;\n    preference 100;\n  };\n  route 2001:db8::/48 blackhole;\n}",
		},
		{
			name:      "options inserted before the first route",
			source:    "protocol static S {\n  ipv4;\n  # keep route note\n  route 192.0.2.0/24 blackhole;\n}",
			family:    "ipv4",
			igpTable:  "IGP4",
			checkLink: "on",
			want:      "protocol static S {\n  ipv4;\n  # keep route note\n  check link on;\n  igp table IGP4;\n  route 192.0.2.0/24 blackhole;\n}",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			parsed, _ := parseConfigFiles(t, birdConf(test.source))
			block := configmap.StaticBlocks(parsed)[0]
			routes := block.Routes
			if test.family != block.Family && len(routes) != 0 {
				routes = []configmap.StaticBlockRoute{{Prefix: "2001:db8::/48", Clause: "blackhole"}}
			}
			got, err := block.Build("S", test.family, test.table, test.igpTable, test.checkLink, routes)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			if got != test.want {
				t.Errorf("Build =\n%s\nwant:\n%s", got, test.want)
			}
		})
	}
}

func TestStaticBlockBuildInsertsOptionWhereDeletedRouteStood(t *testing.T) {
	const source = `protocol static S {
  ipv4;
  route 192.0.2.0/24 blackhole;
  route 198.51.100.0/24 blackhole;
}
`
	parsed, _ := parseConfigFiles(t, birdConf(source))
	block := configmap.StaticBlocks(parsed)[0]

	got, err := block.Build("S", "ipv4", "", "IGP4", "", []configmap.StaticBlockRoute{
		{Prefix: "198.51.100.0/24", Clause: "blackhole"},
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	want := `protocol static S {
  ipv4;
  igp table IGP4;
  route 198.51.100.0/24 blackhole;
}`
	if got != want {
		t.Errorf("Build =\n%s\nwant:\n%s", got, want)
	}
}
