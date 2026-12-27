package topology

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

const (
	routinatorImage = "docker.io/nlnetlabs/routinator:v0.16.2@sha256:425f5a6fce8e57960b89d28b7a8387b0677f789823922687686042f7ae369961"
	header          = "# Generated from topology.yml. Own additions belong into custom.d/.\n"
)

type writer struct{ strings.Builder }

func (w *writer) p(format string, args ...any) { fmt.Fprintf(w, format+"\n", args...) }

// Generate returns all files except the shared image folder. The topology must
// be valid.
func (t *Topology) Generate(image string) (map[string][]byte, error) {
	files := map[string][]byte{"compose.yml": []byte(t.compose(image))}
	for i := range t.Routers {
		r := &t.Routers[i]
		dir := "nodes/" + r.Name + "/"
		files[dir+"bird.conf"] = []byte(t.birdConf(r))
		files[dir+"defines.conf"] = []byte(t.defines(r))
		files[dir+"functions.conf"] = []byte(t.functions(r))
		files[dir+"filters.conf"] = []byte(t.filters(r))
		files[dir+"static.conf"] = []byte(static(r))
		files[dir+"templates.conf"] = []byte(t.templates(r))
		files[dir+"bgp.conf"] = []byte(t.bgp(r))
		if r.Pipes {
			files[dir+"pipes.conf"] = []byte(t.pipes(r))
		}
		if r.Feed != 0 {
			files[dir+"feed.conf"] = []byte(t.feed(r))
		}
		// BIRD refuses to start if an include pattern matches nothing.
		files[dir+"custom.d/00-empty.conf"] = []byte("# Put your own BIRD configuration into further .conf files in this folder.\n")
		files[dir+"meta.env"] = []byte(t.meta(r))
	}
	instances, err := t.instances()
	if err != nil {
		return nil, err
	}
	files["nodes/central/instances.json"] = instances
	files["nodes/central/bird.conf"] = []byte(t.central())
	files["nodes/central/meta.env"] = fmt.Appendf(nil,
		"BIRDY_INIT_ASN=%d\nBIRDY_ROUTER_ID=%s\nBIRDY_INIT_LABEL=birdy-ui\nBIRDY_READ_ONLY=0\nBIRDY_WRITABLE_COPY=0\n",
		t.Routers[0].ASN, t.addr4(0, hostUI))
	return files, nil
}

func (t *Topology) birdConf(r *Router) string {
	w := &writer{}
	w.WriteString(header)
	w.p("log stderr all;\nrouter id %s;\n", t.addr4(0, t.hostOf(r.Name)))
	if r.ROV {
		w.p("roa4 table r4;\nroa6 table r6;\n")
		w.p("protocol rpki rpki1 {\n  roa4 { table r4; };\n  roa6 { table r6; };\n  remote %s port 3323;\n  retry keep 10;\n}\n", t.addr4(0, hostRoutinator))
	}
	w.p("protocol device {\n  scan time 10;\n}\n")
	w.p("protocol direct {\n  ipv4;\n  ipv6;\n  interface \"eth*\";\n}\n")
	// A route server only passes routes on, it never forwards traffic.
	if !t.isRouteServer(r.Name) {
		where := "source != RTS_DEVICE"
		if r.Feed != 0 {
			// Nothing is behind these routes, they only cost memory in the kernel.
			where += " && proto != \"FEED\""
		}
		for _, fam := range []string{"ipv4", "ipv6"} {
			// The default buffer overflows with thousands of routes, BIRD then
			// repeats the full sync on every scan.
			w.p("protocol kernel {\n  scan time 10;\n  netlink rx buffer 33554432;\n  %s { export where %s; import none; };\n}\n", fam, where)
		}
	}
	// BIRD only knows symbols that it has already read.
	files := []string{"defines.conf", "functions.conf", "filters.conf", "static.conf"}
	if r.Pipes {
		files = append(files, "pipes.conf")
	}
	if r.Feed != 0 {
		files = append(files, "feed.conf")
	}
	for _, f := range append(files, "templates.conf", "bgp.conf", "custom.d/*.conf") {
		w.p("include \"/etc/bird/%s\";", f)
	}
	return w.String()
}

// feed receives the recorded routes from lab-feed in the same container. It is
// an iBGP session, so that attributes arrive as they were recorded.
func (t *Topology) feed(r *Router) string {
	w := &writer{}
	w.WriteString(header)
	w.p("# Every next hop leads to a blackhole, the routes are only announced.")
	for _, fam := range []int{4, 6} {
		all := map[int]string{4: "0.0.0.0/0", 6: "::/0"}[fam]
		w.p("ipv%d table feed_igp%d;", fam, fam)
		w.p("protocol static FEED_IGP%d {\n  ipv%d { table feed_igp%d; };\n  route %s blackhole;\n}\n", fam, fam, fam, all)
	}
	w.p("filter import_feed {")
	if t.marks(r) {
		w.p("  # Peers and transit providers only get own and customer routes.")
		w.p("  bgp_large_community.add(LC_FROM_CUSTOMER);")
	}
	w.p("  accept;\n}\n")
	w.p("protocol bgp FEED {\n  description \"recorded routes of AS%d\";", r.Feed)
	w.p("  local 127.0.0.1 as OWNAS;\n  neighbor 127.0.0.2 port 1790 as OWNAS;\n  multihop;")
	w.p("  hold time 0;\n  connect delay time 1;\n  allow as sets;")
	w.p("  allow local as; # the network may have prepended itself")
	for _, fam := range []int{4, 6} {
		hop := ""
		if fam == 6 {
			// BIRD misses an IPv6 address on this session otherwise.
			hop = "    next hop address ::1;\n"
		}
		w.p("  ipv%d {\n    igp table feed_igp%d;\n%s    import filter import_feed;\n    export none;\n  };", fam, fam, hop)
	}
	w.p("}")
	return w.String()
}

// collected tells whether the central UI receives the routes of a router. It
// belongs to the AS of the first one.
func (t *Topology) collected(r *Router) bool { return r.ASN == t.Routers[0].ASN }

// central is the BIRD of the central UI. It only listens and never forwards.
func (t *Topology) central() string {
	w := &writer{}
	w.p("log stderr all;\nrouter id %s;\n", t.addr4(0, hostUI))
	w.p("protocol device {\n}\n")
	for i := range t.Routers {
		r := &t.Routers[i]
		if !t.collected(r) {
			continue
		}
		for _, f := range t.collectorFamilies() {
			w.p("protocol bgp %s_V%d {\n  description \"routes of %s\";", protoName(r.Name), f.fam, r.Name)
			w.p("  local %s as %d;\n  neighbor %s as %d;\n  direct;", f.addr(0, hostUI), r.ASN, f.addr(0, t.hostOf(r.Name)), r.ASN)
			w.p("  ipv%d {\n    import all;\n    export none;\n  };\n}\n", f.fam)
		}
	}
	return w.String()
}

type collectorFamily struct {
	fam  int
	addr func(network, host int) string
}

func (t *Topology) collectorFamilies() []collectorFamily {
	return []collectorFamily{{4, t.addr4}, {6, t.addr6}}
}

// collector is the router's side of the sessions in central.
func (t *Topology) collector(r *Router) string {
	w := &writer{}
	for _, f := range t.collectorFamilies() {
		w.p("protocol bgp COLLECTOR_V%d from tpl_base {\n  description \"central Birdy-ng UI\";", f.fam)
		w.p("  local %s;\n  neighbor %s as OWNAS;\n  direct;", f.addr(0, t.hostOf(r.Name)), f.addr(0, hostUI))
		w.p("  ipv%d {\n    import none;\n    export where source ~ [ RTS_BGP, RTS_STATIC ];\n    next hop self;\n  };\n}\n", f.fam)
	}
	return w.String()
}

func family(prefix string) int {
	if netip.MustParsePrefix(prefix).Addr().Is4() {
		return 4
	}
	return 6
}

func static(r *Router) string {
	w := &writer{}
	w.WriteString(header)
	for _, fam := range []int{4, 6} {
		body := &writer{}
		for _, p := range r.Announce {
			if family(p) == fam {
				body.p("  route %s blackhole;", p)
			}
		}
		for _, route := range r.Routes {
			if family(route.Prefix) != fam {
				continue
			}
			body.p("  route %s blackhole {", route.Prefix)
			for _, asn := range slices.Backward(route.ASPath) {
				body.p("    bgp_path.prepend(%d);", asn)
			}
			body.p("  };")
		}
		if body.Len() > 0 {
			w.p("protocol static OWN_V%d {\n  ipv%d;\n%s}\n", fam, fam, body.String())
		}
	}
	return w.String()
}

// ownPrefixes covers the whole AS: a neighbor must not send back a prefix that
// another router of the same AS announces.
func (t *Topology) ownPrefixes(asn uint32, fam int) []string {
	var out []string
	for _, r := range t.Routers {
		if r.ASN != asn {
			continue
		}
		for _, p := range r.Announce {
			if family(p) == fam && !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
	}
	return out
}

func flag(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (t *Topology) meta(r *Router) string {
	s := fmt.Sprintf("BIRDY_INIT_ASN=%d\nBIRDY_ROUTER_ID=%s\nBIRDY_INIT_LABEL=%s\nBIRDY_READ_ONLY=%d\nBIRDY_WRITABLE_COPY=%d\n",
		r.ASN, t.addr4(0, t.hostOf(r.Name)), protoName(r.Name), flag(!r.Writable), flag(r.Writable))
	if r.Feed != 0 {
		s += "LAB_FEED=1\n"
	}
	return s
}

func (t *Topology) instances() ([]byte, error) {
	type instance struct {
		Name    string `json:"name"`
		Node    string `json:"node"`
		BaseURL string `json:"base_url"`
		Group   string `json:"group"`
		Tags    string `json:"tags"`
		ASN     uint32 `json:"asn"`
	}
	list := []instance{}
	for _, r := range t.Routers {
		list = append(list, instance{
			Name: protoName(r.Name), Node: r.Name, BaseURL: "http://" + r.Name + ":8080",
			Group: fmt.Sprintf("AS%d", r.ASN), Tags: strings.Join(t.roles(r.Name), ","), ASN: r.ASN,
		})
	}
	return json.MarshalIndent(list, "", "  ")
}

func (t *Topology) compose(image string) string {
	w := &writer{}
	w.p("# Generated from topology.yml.")
	w.p("x-node: &node\n  image: %s\n  cap_add: [NET_ADMIN, NET_RAW]\n", image)
	w.p("services:")
	attach := func(name string, network, host int) {
		w.p("      %s:\n        ipv4_address: %s\n        ipv6_address: %q", name, t.addr4(network, host), t.addr6(network, host))
	}
	for i, r := range t.Routers {
		w.p("  %s:\n    <<: *node\n    hostname: %s\n    command: [%s]", r.Name, r.Name, r.Name)
		w.p("    ports:\n      - \"${ROUTER_BIND_IP:-127.0.0.1}:%d:8080\"", t.UIPort+i+1)
		w.p("    volumes:\n      - %s:/var/lib/birdy\n    networks:", r.Name)
		attach("mgmt", 0, i+1)
		for n, l := range t.Links {
			if slices.Contains(l.all(), r.Name) {
				attach(l.Name, n+1, i+1)
			}
		}
	}
	if t.usesRPKI() {
		w.p("  routinator:\n    image: %s\n    hostname: routinator", routinatorImage)
		w.p("    command: [-v, --no-rir-tals, --tal=nlnetlabs-testbed, server, \"--rtr=0.0.0.0:3323\"]\n    networks:")
		attach("mgmt", 0, hostRoutinator)
	}
	w.p("  birdy-ui:\n    <<: *node\n    hostname: birdy-ui\n    command: [central]")
	w.p("    environment:\n      BIRDY_LAN_IP: \"${UI_BIND_IP:-127.0.0.1}\"")
	w.p("    ports:\n      - \"${UI_BIND_IP:-127.0.0.1}:${UI_PORT:-%d}:8080\"", t.UIPort)
	w.p("    volumes:\n      - birdy-ui:/var/lib/birdy\n    networks:")
	attach("mgmt", 0, hostUI)

	w.p("\nnetworks:")
	network := func(name string, n int) {
		w.p("  %s:\n    enable_ipv6: true\n    ipam:\n      config:", name)
		w.p("        - subnet: %s/24\n          gateway: %s", t.addr4(n, 0), t.addr4(n, hostGateway))
		w.p("        - subnet: %q\n          gateway: %q", t.addr6(n, 0)+"/64", t.addr6(n, hostGateway))
	}
	network("mgmt", 0)
	for i, l := range t.Links {
		network(l.Name, i+1)
	}
	w.p("\nvolumes:")
	for _, r := range t.Routers {
		w.p("  %s:", r.Name)
	}
	w.p("  birdy-ui:")
	return w.String()
}
