package topology

import (
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

func TestStartersAreValidAndSeparate(t *testing.T) {
	seen := map[string]bool{}
	for slot := range Slots {
		s := Starter(slot)
		if err := s.Validate(); err != nil {
			t.Fatalf("slot %d: %v", slot, err)
		}
		if seen[s.Subnet] || seen[s.Subnet6] {
			t.Fatalf("slot %d reuses addresses", slot)
		}
		seen[s.Subnet], seen[s.Subnet6] = true, true
		data, err := s.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Parse(data); err != nil {
			t.Fatalf("round trip: %v", err)
		}
	}
}

func generate(t *testing.T, topo *Topology) map[string]string {
	t.Helper()
	if err := topo.Validate(); err != nil {
		t.Fatal(err)
	}
	files, err := topo.Generate("img")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for name, data := range files {
		out[name] = string(data)
	}
	return out
}

func TestSessionsMatchOnBothSides(t *testing.T) {
	files := generate(t, Starter(0))
	for file, want := range map[string][]string{
		"nodes/r1/bgp.conf": {
			"protocol bgp TRANSIT1_V4 from tpl_transit_v4 {\n  description \"transit transit1 via transit\";\n  local 10.210.2.1;\n  neighbor 10.210.2.3 as 64501;",
		},
		"nodes/r1/templates.conf": {
			"local role customer;",
			"import filter import_transit_v4;\n    export filter export_to_transit;",
			"next hop self;",
		},
		"nodes/transit1/bgp.conf": {
			"from tpl_customer_v4 {\n  description \"customer r1 via transit\";\n  local 10.210.2.3;\n  neighbor 10.210.2.1 as 64500;",
		},
		"nodes/transit1/templates.conf": {
			"local role provider;",
			"import filter import_customer_v4;\n    export filter export_to_customer;",
		},
		"nodes/rs1/templates.conf": {"local role rs_server;\n  rs client;"},
		"nodes/r1/static.conf":     {"route 198.51.100.0/24 blackhole;"},
		"nodes/transit1/static.conf": {
			"bgp_path.prepend(64496);\n    bgp_path.prepend(64508);",
		},
		// The other router of the AS announces it, r2 must still refuse it.
		"nodes/r2/defines.conf":   {"define OWN_NETS4 = [ 198.51.100.0/24 ];"},
		"nodes/r2/functions.conf": {"if net ~ OWN_NETS4 then return true;", "roa_check(r4"},
	} {
		for _, w := range want {
			if !strings.Contains(files[file], w) {
				t.Errorf("%s lacks %q:\n%s", file, w, files[file])
			}
		}
	}
	if strings.Contains(files["nodes/rs1/filters.conf"], "learned_from") || strings.Contains(files["nodes/rs1/bird.conf"], "protocol kernel") {
		t.Error("a route server must stay transparent and out of the data path")
	}
	var compose map[string]any
	if err := yaml.Unmarshal([]byte(files["compose.yml"]), &compose); err != nil {
		t.Fatal(err)
	}
}

func TestParallelLinksGetDistinctProtocolNames(t *testing.T) {
	topo := Starter(0)
	topo.Links = append(topo.Links, Link{Name: "transit-b", Type: LinkTransit, Members: []string{"r1"}, Providers: []string{"transit1"}})
	conf := generate(t, topo)["nodes/r1/bgp.conf"]
	for _, name := range []string{"TRANSIT1_TRANSIT_V4", "TRANSIT1_TRANSIT_B_V4"} {
		if strings.Count(conf, "protocol bgp "+name+" ") != 1 {
			t.Errorf("%s is missing or duplicated", name)
		}
	}
}

func TestValidateRejects(t *testing.T) {
	for name, change := range map[string]func(*Topology){
		"unknown member":    func(t *Topology) { t.Links[0].Members[0] = "nobody" },
		"ibgp across ASNs":  func(t *Topology) { t.Links[0].Members[0] = "peer1" },
		"no provider":       func(t *Topology) { t.Links[1].Providers = nil },
		"self transit":      func(t *Topology) { t.Links[1].Providers = []string{"r2"} },
		"host bits":         func(t *Topology) { t.Routers[0].Announce[0] = "198.51.100.1/24" },
		"config injection":  func(t *Topology) { t.Routers[0].Name = "r1;\n" },
		"reserved name":     func(t *Topology) { t.Routers[0].Name = "routinator" },
		"duplicate router":  func(t *Topology) { t.Routers[1].Name = "r1" },
		"keep, no rov":      func(t *Topology) { t.Routers[2].KeepInvalidV4 = true },
		"AS_TRANS":          func(t *Topology) { t.Routers[0].ASN = 23456 },
		"pathless route":    func(t *Topology) { t.Routers[2].Routes[0].ASPath = nil },
		"small subnet":      func(t *Topology) { t.Subnet = "10.0.0.0/24" },
		"piped rs":          func(t *Topology) { t.Routers[4].Pipes = true },
		"route server peer": func(t *Topology) { t.Links[2].Type = LinkPeer },
	} {
		topo := Starter(0)
		change(topo)
		if topo.Validate() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestWarnings(t *testing.T) {
	topo := Starter(0)
	if w := topo.Warnings(); len(w) != 1 || !strings.Contains(w[0], "192.0.2.0/24") {
		t.Errorf("starter: %q", w)
	}
	topo.Links = topo.Links[1:]
	topo.Routers[0].ROV, topo.Routers[1].ROV = false, false
	if w := topo.Warnings(); len(w) != 1 || !strings.Contains(w[0], "no ibgp link") {
		t.Errorf("missing mesh: %q", w)
	}
}

func TestKeptInvalidRoutesAreMarked(t *testing.T) {
	topo := Starter(0)
	topo.Routers[1].KeepInvalidV4 = true
	files := generate(t, topo)
	if n := strings.Count(files["nodes/r2/functions.conf"], "ROA_INVALID: return true;"); n != 2 {
		t.Errorf("%d of 2 functions report invalid routes:\n%s", n, files["nodes/r2/functions.conf"])
	}
	filters := files["nodes/r2/filters.conf"]
	if !strings.Contains(filters, "if is_rpki_invalid_v4() then bgp_ext_community.add((unknown 0x4300, 0, 2));") {
		t.Errorf("IPv4 is not marked:\n%s", filters)
	}
	if strings.Contains(filters, "if is_rpki_invalid_v4() then reject;") {
		t.Error("IPv4 must be kept")
	}
	if !strings.Contains(filters, "if is_rpki_invalid_v6() then reject;") {
		t.Error("IPv6 must still be rejected")
	}
}

func TestSessionStates(t *testing.T) {
	topo := &Topology{
		Subnet: "10.210.0.0/16", Subnet6: "2001:db8:210::/48",
		Routers: []Router{{Name: "r1", ASN: 1}, {Name: "a-b", ASN: 2}, {Name: "off", ASN: 3}},
		Links: []Link{
			{Name: "one", Type: LinkPeer, Members: []string{"r1", "a-b"}},
			{Name: "two", Type: LinkTransit, Members: []string{"r1"}, Providers: []string{"a-b"}},
			{Name: "three", Type: LinkPeer, Members: []string{"r1", "off"}},
		},
	}
	got := topo.Sessions(map[string]map[string]string{
		"r1":  {"A_B_ONE_V4": Established, "A_B_ONE_V6": "Active", "A_B_TWO_V4": "Active", "OFF_V4": "Active", "COLLECTOR_V4": "Active"},
		"a-b": {"R1_ONE_V4": Established, "R1_ONE_V6": "Idle", "R1_TWO_V4": Established},
	})
	want := []Session{
		{"one", "r1", "a-b", Established, "Active"},
		{"two", "r1", "a-b", Established, ""},
		{"three", "r1", "off", "", ""},
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
	if !got[0].Down() || !got[0].Up() || got[1].Down() || got[2].Down() || got[2].Up() {
		t.Errorf("wrong summary of %+v", got)
	}
	// The generator has to use the same names.
	if bgp := topo.bgp(&topo.Routers[1]); !strings.Contains(bgp, "protocol bgp R1_TWO_V6 from ") {
		t.Errorf("got:\n%s", bgp)
	}
}

func TestBogonListsSpareTheLab(t *testing.T) {
	topo := Starter(0)
	topo.Routers[2].Routes = append(topo.Routers[2].Routes, Route{Prefix: "0.0.0.0/0", ASPath: []uint32{4200000001}})
	conf := generate(t, topo)["nodes/r1/defines.conf"]
	for want, listed := range map[string]bool{
		"10.0.0.0/8+": true, "2001:db8::/32+": true, "64512..65534": true,
		"203.0.113.0/24+": false, "3fff::/20+": false, "64496..64511": false, "4200000000..": false,
	} {
		if strings.Contains(conf, want) != listed {
			t.Errorf("%s: want listed=%v in\n%s", want, listed, conf)
		}
	}
}

func TestPipesSeparateNeighbors(t *testing.T) {
	topo := Starter(0)
	topo.Routers[0].Pipes = true
	files := generate(t, topo)
	if !strings.Contains(files["nodes/r1/templates.conf"], "table tab_transit4;") || !strings.Contains(files["nodes/r1/pipes.conf"], "peer table tab_transit4;") {
		t.Errorf("transit has no table of its own:\n%s", files["nodes/r1/pipes.conf"])
	}
	if files["nodes/r2/pipes.conf"] != "" || strings.Contains(files["nodes/r2/bird.conf"], "pipes.conf") {
		t.Error("r2 did not ask for pipes")
	}
}

func TestMultiprotocolLinks(t *testing.T) {
	topo := Starter(0)
	topo.Links[1].Multiprotocol = true
	files := generate(t, topo)
	bgp, templates := files["nodes/r1/bgp.conf"], files["nodes/r1/templates.conf"]
	if !strings.Contains(bgp, "protocol bgp TRANSIT1_MP from tpl_transit_mp {") || strings.Contains(bgp, "TRANSIT1_V") {
		t.Errorf("transit needs exactly one session:\n%s", bgp)
	}
	if !strings.Contains(bgp, "protocol bgp R2_V6 from tpl_ibgp_v6 {") {
		t.Errorf("other links keep their sessions:\n%s", bgp)
	}
	_, mp, _ := strings.Cut(templates, "template bgp tpl_transit_mp ")
	if !strings.Contains(mp, "import_transit_v4;") || !strings.Contains(mp, "import_transit_v6;") {
		t.Errorf("both families need their filter:\n%s", templates)
	}
	if strings.Contains(templates, "tpl_transit_v4") {
		t.Error("unused template")
	}
	got := topo.Sessions(map[string]map[string]string{
		"r1": {"TRANSIT1_MP": "Active"}, "transit1": {"R1_MP": Established},
	})
	want := Session{"transit", "r1", "transit1", Established, Established}
	if !slices.Contains(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestCentralCollectsRoutesOfTheFirstAS(t *testing.T) {
	files := generate(t, Starter(0))
	central := files["nodes/central/bird.conf"]
	for _, want := range []string{
		"local 10.210.0.251 as 64500;\n  neighbor 10.210.0.2 as 64500;",
		"local 2001:db8:210::251 as 64500;\n  neighbor 2001:db8:210::2 as 64500;",
	} {
		if !strings.Contains(central, want) {
			t.Errorf("central lacks %q:\n%s", want, central)
		}
	}
	if n := strings.Count(central, "protocol bgp "); n != 4 {
		t.Errorf("%d sessions, want two for r1 and r2 each", n)
	}
	for router, want := range map[string]bool{"r1": true, "r2": true, "transit1": false, "peer1": false, "rs1": false} {
		if got := strings.Contains(files["nodes/"+router+"/bgp.conf"], "neighbor 10.210.0.251 as OWNAS;"); got != want {
			t.Errorf("%s has a collector session: %v", router, got)
		}
	}
}

func TestFeedIsAnnouncedToEveryNeighbor(t *testing.T) {
	topo := Starter(0)
	for i := range topo.Routers {
		if r := &topo.Routers[i]; r.ASN != 64500 {
			r.Feed = 65550
		}
	}
	files := generate(t, topo)
	for file, want := range map[string]string{
		"nodes/peer1/feed.conf":         "bgp_large_community.add(LC_FROM_CUSTOMER);",
		"nodes/peer1/bird.conf":         `export where source != RTS_DEVICE && proto != "FEED"`,
		"nodes/rs1/templates.conf":      "next hop self;",
		"nodes/transit1/meta.env":       "LAB_FEED=1",
		"nodes/transit1/templates.conf": "interpret communities off;",
		"nodes/transit1/filters.conf":   "if LC_AS_SET ~ bgp_large_community then reject;",
		"nodes/rs1/filters.conf":        "if LC_AS_SET ~ bgp_large_community then reject;",
		"nodes/rs1/defines.conf":        "define LC_AS_SET = (65536, 9774, 1);",
	} {
		if !strings.Contains(files[file], want) {
			t.Errorf("%s lacks %q:\n%s", file, want, files[file])
		}
	}
	if strings.Contains(files["nodes/rs1/feed.conf"], "LC_FROM") {
		t.Error("a route server has no such community")
	}
	if _, ok := files["nodes/r1/feed.conf"]; ok {
		t.Error("r1 has no feed")
	}
}
