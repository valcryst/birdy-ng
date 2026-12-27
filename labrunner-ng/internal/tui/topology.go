package tui

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/config"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/core"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/topology"
)

// topoView caches the topology on screen, it would be read from disk for every
// frame otherwise.
type topoView struct {
	mapView
	lab    string
	topo   *topology.Topology
	err    error
	scroll int // of the list
	// preview is set while the overview shows the map.
	preview bool
}

func (a *app) loadTopology(lab config.Lab) {
	if a.topo.lab != lab.ID {
		topo, err := a.svc.Topology(lab.ID)
		if err != nil {
			topo = nil
		}
		a.topo = topoView{lab: lab.ID, topo: topo, err: err, mapView: a.topo.renewed()}
	}
}

func (a *app) topologyList(w, h int) []string {
	topo := a.topo.topo
	lines := []string{a.th.faint.Render("ROUTERS")}
	nameW := 0
	for _, r := range topo.Routers {
		nameW = max(nameW, len(r.Name))
	}
	for _, r := range topo.Routers {
		lines = append(lines, fit(a.th.text.Bold(true).Render(fit(r.Name, nameW))+a.th.accent.Render(fmt.Sprintf("  AS%-10d", r.ASN))+
			a.th.muted.Render(fmt.Sprintf(" port %d", topo.Port(r.Name)))+a.th.muted.Render(routerFacts(r)), w))
	}
	lines = append(lines, "", a.th.faint.Render("LINKS"))
	for _, l := range topo.Links {
		lines = append(lines, a.diagram(topo, l, w)...)
	}
	for _, warning := range topo.Warnings() {
		lines = append(lines, "")
		lines = append(lines, a.paragraph(a.th.warn, "! "+warning, w)...)
	}
	a.topo.scroll = min(a.topo.scroll, max(len(lines)-h, 0))
	return lines
}

func routerFacts(r topology.Router) string {
	s := ""
	if r.ROV {
		s += " · ROV"
	}
	if r.Writable {
		s += " · writable"
	}
	if r.Feed != 0 {
		s += " · routes of AS" + strconv.FormatUint(uint64(r.Feed), 10)
	}
	if n := r.Prefixes(); n > 0 {
		s += " · " + itoa(n) + " prefixes"
	}
	return s
}

var linkText = map[string]string{
	topology.LinkIBGP:    "iBGP full mesh",
	topology.LinkTransit: "transit",
	topology.LinkPeer:    "private peering",
	topology.LinkIX:      "internet exchange",
}

// diagram draws one link with the upstream side on the left.
func (a *app) diagram(topo *topology.Topology, l topology.Link, w int) []string {
	node := func(name string) string {
		for _, r := range topo.Routers {
			if r.Name == name {
				return a.th.text.Render(name) + a.th.faint.Render(" AS"+strconv.FormatUint(uint64(r.ASN), 10))
			}
		}
		return a.th.bad.Render(name)
	}
	lines := []string{fit(a.th.accent.Render(l.Name)+a.th.muted.Render("  "+linkText[l.Type]), w)}
	upstream, arrow := l.Providers, " ──▶ "
	if l.Type == topology.LinkIX {
		upstream, arrow = l.RouteServers, " ─── "
	}
	if len(upstream) == 0 {
		var parts []string
		for _, m := range l.Members {
			parts = append(parts, node(m))
		}
		return append(lines, fit("  "+strings.Join(parts, a.th.muted.Render(" ─── ")), w))
	}
	leftW := 0
	for _, u := range upstream {
		leftW = max(leftW, ansi.StringWidth(node(u)))
	}
	for i := range max(len(upstream), len(l.Members)) {
		left, mid, right := "", "     ", ""
		if i < len(upstream) {
			left = node(upstream[i])
		}
		if i < len(l.Members) {
			right = node(l.Members[i])
		}
		if i == 0 {
			mid = arrow
		}
		lines = append(lines, fit("  "+fit(left, leftW)+a.th.muted.Render(mid)+right, w))
	}
	return lines
}

// topoEditor changes a copy. Every accepted change leaves it valid, so it can
// be saved at any time.
type topoEditor struct {
	lab      string
	topo     *topology.Topology
	onDisk   []byte
	changed  bool
	undo     []*topology.Topology
	cursor   int // routers first, then links
	offset   int
	saving   bool
	warnings []string
}

func (a *app) openTopology(id string) tea.Cmd {
	text, err := a.svc.TopologyText(id)
	if err != nil {
		a.showError("Cannot open the topology", err)
		return nil
	}
	topo, err := topology.Parse(text)
	if err != nil {
		a.push(&message{title: "The topology is not valid", body: err.Error(), bad: true, choices: []choice{
			{label: "Repair in $EDITOR", run: func() tea.Cmd { return a.editTopologyText(id, text) }}, {label: "Close"},
		}})
		return nil
	}
	a.push(&topoEditor{lab: id, topo: topo, onDisk: text, warnings: topo.Warnings()})
	return nil
}

func (a *app) editTopologyText(id string, text []byte) tea.Cmd {
	return a.edit(text, func(edited []byte) (after, error) {
		kept, err := a.svc.UpdateTopology(id, edited)
		return func() tea.Cmd { return a.topologySaved(id, kept) }, err
	})
}

func (a *app) topologySaved(id string, kept []string) tea.Cmd {
	cmd := a.changed(id, "Saved the topology")
	body := "The new topology takes effect with a rebuild. It stops the lab, builds the image and starts it again."
	if len(kept) > 0 {
		body += "\n\nThese files have your own changes and were not updated:\n  " + strings.Join(kept, "\n  ")
	}
	a.confirm("Rebuild "+id+" now?", body, "Rebuild", false, func() tea.Cmd {
		return a.start(core.Request{Lab: id, Action: "rebuild"})
	})
	return cmd
}

func (e *topoEditor) full() bool { return true }

func (e *topoEditor) count() int { return len(e.topo.Routers) + len(e.topo.Links) }

func (e *topoEditor) move(n int) { e.cursor = min(max(e.cursor+n, 0), max(e.count()-1, 0)) }

func (e *topoEditor) router() (int, bool) { return e.cursor, e.cursor < len(e.topo.Routers) }

func (e *topoEditor) link() (int, bool) {
	i := e.cursor - len(e.topo.Routers)
	return i, i >= 0 && i < len(e.topo.Links)
}

func (e *topoEditor) apply(change func(*topology.Topology)) error {
	next, cursor := e.topo.Clone(), e.cursor
	change(next)
	if err := next.Validate(); err != nil {
		e.cursor = cursor
		return err
	}
	e.undo = append(e.undo, e.topo)
	e.topo, e.changed, e.warnings = next, true, next.Warnings()
	e.move(0)
	return nil
}

func (e *topoEditor) update(a *app, msg tea.Msg) tea.Cmd {
	if e.saving {
		return nil
	}
	switch msg := msg.(type) {
	case tea.MouseWheelMsg:
		e.move(wheelDelta(msg) / 3)
	case tea.KeyPressMsg:
		return e.key(a, msg.String())
	}
	return nil
}

func (e *topoEditor) key(a *app, s string) tea.Cmd {
	switch s {
	case "up", "k":
		e.move(-1)
	case "down", "j":
		e.move(1)
	case "home", "g":
		e.move(-e.count())
	case "end", "G":
		e.move(e.count())
	case "tab", "shift+tab":
		if _, ok := e.router(); ok && len(e.topo.Links) > 0 {
			e.cursor = len(e.topo.Routers)
		} else {
			e.cursor = 0
		}
	case "enter", "space", "e":
		return e.edit(a)
	case "r":
		return a.openForm(e.routerForm(-1))
	case "l":
		return a.openForm(e.linkForm(-1))
	case "n":
		return a.openForm(e.networkForm())
	case "delete", "backspace", "x":
		e.remove(a)
	case "z", "ctrl+z":
		if n := len(e.undo); n > 0 {
			e.topo, e.undo = e.undo[n-1], e.undo[:n-1]
			e.warnings = e.topo.Warnings()
			e.changed = len(e.undo) > 0
			e.move(0)
			return a.toast(toastInfo, "Undone")
		}
		return a.toast(toastInfo, "Nothing to undo")
	case "ctrl+s", "s":
		return e.save(a, false)
	case "E":
		if e.changed {
			return a.toast(toastWarn, "Save or undo your changes before you open the file in $EDITOR")
		}
		a.close(e)
		return a.editTopologyText(e.lab, e.onDisk)
	case "?", "f1":
		a.push(e.help())
	case "esc", "q":
		if !e.changed {
			a.close(e)
			return nil
		}
		a.push(&message{title: "Save the topology?", body: "You have unsaved changes.", choices: []choice{
			{label: "Save", run: func() tea.Cmd { return e.save(a, false) }},
			{label: "Discard", danger: true, run: func() tea.Cmd { a.close(e); return nil }},
			{label: "Keep editing"},
		}})
	}
	return nil
}

func (e *topoEditor) help() *message {
	return &message{title: "Topology keys", choices: []choice{{label: "Close"}}, body: `  ↑ ↓      choose a router or link
  tab      jump between routers and links
  enter    edit it
  r        add a router
  l        add a link
  n        addresses and ports of the lab
  delete   remove the router or link
  z        undo
  s        save
  E        edit the file in $EDITOR
  esc      leave

Link types
  ibgp     all members share one ASN and form a full mesh
  transit  members buy transit from the providers
  peer     members with different ASNs peer with each other
  ix       members peer through route servers, or directly without one

Addresses and ports follow the order of routers and links. New ones are added at the end, so existing ones keep theirs. Comments in topology.yml are lost when you save here, $EDITOR keeps them.`}
}

func (e *topoEditor) edit(a *app) tea.Cmd {
	if i, ok := e.router(); ok {
		return a.openForm(e.routerForm(i))
	}
	if i, ok := e.link(); ok {
		return a.openForm(e.linkForm(i))
	}
	return nil
}

func (e *topoEditor) save(a *app, force bool) tea.Cmd {
	if !e.changed {
		return a.toast(toastInfo, "No changes")
	}
	text, err := e.topo.Marshal()
	if err != nil {
		a.showError("Cannot save", err)
		return nil
	}
	if !force {
		if now, err := a.svc.TopologyText(e.lab); err == nil && !bytes.Equal(now, e.onDisk) {
			a.confirm("Overwrite topology.yml?", "Another program changed the file since you opened it. Saving replaces those changes.", "Overwrite", true,
				func() tea.Cmd { return e.save(a, true) })
			return nil
		}
	}
	e.saving = true
	return func() tea.Msg {
		kept, err := a.svc.UpdateTopology(e.lab, text)
		return workMsg(func() tea.Cmd {
			e.saving = false
			if err != nil {
				a.showError("Not saved", err)
				return nil
			}
			a.close(e)
			return a.topologySaved(e.lab, kept)
		})
	}
}

// remove also drops links that make no sense without the router.
func (e *topoEditor) remove(a *app) {
	shift := " Those after it move up and get other addresses."
	try := func(change func(*topology.Topology)) func() tea.Cmd {
		return func() tea.Cmd {
			if err := e.apply(change); err != nil {
				a.showError("Cannot remove it", err)
			}
			return nil
		}
	}
	if i, ok := e.link(); ok {
		name := e.topo.Links[i].Name
		a.confirm("Remove link "+name+"?", "Its BGP sessions disappear."+shift, "Remove", true,
			try(func(t *topology.Topology) { t.Links = slices.Delete(t.Links, i, i+1) }))
		return
	}
	i, ok := e.router()
	if !ok {
		return
	}
	name := e.topo.Routers[i].Name
	var broken []string
	change := func(t *topology.Topology) {
		broken = nil
		t.Routers = slices.Delete(t.Routers, i, i+1)
		is := func(s string) bool { return s == name }
		for j := range t.Links {
			l := &t.Links[j]
			l.Members, l.Providers, l.RouteServers = slices.DeleteFunc(l.Members, is), slices.DeleteFunc(l.Providers, is), slices.DeleteFunc(l.RouteServers, is)
		}
		t.Links = slices.DeleteFunc(t.Links, func(l topology.Link) bool {
			useless := len(l.Members) == 0 || len(l.Members)+len(l.Providers)+len(l.RouteServers) < 2 || l.Type == topology.LinkTransit && len(l.Providers) == 0
			if useless {
				broken = append(broken, l.Name)
			}
			return useless
		})
	}
	change(e.topo.Clone())
	body := "It is taken out of all links." + shift + " Its volume stays until you delete it."
	if len(broken) > 0 {
		body += "\n\nLinks without enough routers are removed as well: " + strings.Join(broken, ", ")
	}
	a.confirm("Remove router "+name+"?", body, "Remove", true, try(change))
}

func (e *topoEditor) form(title, button string, fields []*field, collect func() (func(*topology.Topology), error)) *form {
	d := &form{title: title, fields: fields, submitLabel: button}
	d.submit = func() (func() (after, error), error) {
		change, err := collect()
		if err == nil {
			err = e.apply(change)
		}
		return func() (after, error) { return nil, nil }, err
	}
	return d
}

func parseASN(s string) (uint32, error) {
	if s == "" {
		return 0, errors.New("enter an AS number")
	}
	n, err := strconv.ParseUint(strings.TrimPrefix(strings.ToUpper(s), "AS"), 10, 32)
	if err != nil {
		return 0, fmt.Errorf("%q is not an AS number", s)
	}
	return uint32(n), nil
}

func routeText(routes []topology.Route) string {
	var lines []string
	for _, r := range routes {
		line := r.Prefix
		for _, asn := range r.ASPath {
			line += " " + strconv.FormatUint(uint64(asn), 10)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func parseRoutes(lines []string) ([]topology.Route, error) {
	var out []topology.Route
	for _, line := range lines {
		words := strings.FieldsFunc(line, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' })
		if len(words) == 0 {
			continue
		}
		route := topology.Route{Prefix: words[0]}
		for _, w := range words[1:] {
			asn, err := parseASN(w)
			if err != nil {
				return nil, fmt.Errorf("route %s: %w", words[0], err)
			}
			route.ASPath = append(route.ASPath, asn)
		}
		out = append(out, route)
	}
	return out, nil
}

// routerForm edits router i, or adds one for -1.
func (e *topoEditor) routerForm(i int) *form {
	r, title, button := topology.Router{Name: e.freeName("r", func(n string) bool {
		return slices.ContainsFunc(e.topo.Routers, func(r topology.Router) bool { return r.Name == n })
	}), ROV: true}, "New router", "Add"
	asn := ""
	if i >= 0 {
		r = e.topo.Routers[i]
		title, button, asn = "Router "+r.Name, "Apply", strconv.FormatUint(uint64(r.ASN), 10)
	}
	name := textField("Name", r.Name, "Lowercase letters, digits and -.")
	as := textField("AS number", asn, "Private ranges: 64512 to 65534 and from 4200000000.")
	announce := areaField("Own prefixes", strings.Join(r.Announce, "\n"), "IPv4 and IPv6, one per line. The router announces them itself.", 3)
	routes := areaField("Routes behind", routeText(r.Routes), "Simulated networks behind the router: prefix, then the AS path. Example: 203.0.113.0/24 64508 64496", 3)
	rov := toggleField("Reject invalid", r.ROV, "RPKI route origin validation: drop invalid routes from eBGP neighbors.")
	keep := toggleField("Keep IPv4", r.KeepInvalidV4, "Only mark invalid IPv4 routes with a community instead of dropping them.").when(func() bool { return rov.on })
	pipes := toggleField("Pipes", r.Pipes, "Own tables for peers, transit and exchanges, connected with pipes.")
	replayed := ""
	if r.Feed != 0 {
		replayed = strconv.FormatUint(uint64(r.Feed), 10)
	}
	feed := textField("Real routes", replayed, "AS number of a real network. The router announces its routes from the RIPE RIS dump, often a full table. Empty for none.")
	writable := toggleField("Writable", r.Writable, "Birdy-ng may change the BIRD configuration of this router.")
	return e.form(title, button, []*field{name, as, announce, routes, feed, rov, keep, pipes, writable}, func() (func(*topology.Topology), error) {
		number, err := parseASN(as.value())
		if err != nil {
			return nil, fieldError{as, err.Error()}
		}
		var recorded uint32
		if feed.value() != "" {
			if recorded, err = parseASN(feed.value()); err != nil {
				return nil, fieldError{feed, err.Error()}
			}
		}
		behind, err := parseRoutes(routes.lines())
		if err != nil {
			return nil, fieldError{routes, err.Error()}
		}
		next := topology.Router{Name: name.value(), ASN: number, Announce: announce.words(), Routes: behind, ROV: rov.on, KeepInvalidV4: rov.on && keep.on, Pipes: pipes.on, Writable: writable.on, Feed: recorded}
		return func(t *topology.Topology) {
			if i < 0 {
				t.Routers = append(t.Routers, next)
				e.cursor = len(t.Routers) - 1
				return
			}
			old := t.Routers[i].Name
			t.Routers[i] = next
			for j := range t.Links {
				l := &t.Links[j]
				for _, names := range [][]string{l.Members, l.Providers, l.RouteServers} {
					for k := range names {
						if names[k] == old {
							names[k] = next.Name
						}
					}
				}
			}
		}, nil
	})
}

func (e *topoEditor) freeName(prefix string, taken func(string) bool) string {
	for n := 1; ; n++ {
		if name := prefix + itoa(n); !taken(name) {
			return name
		}
	}
}

func (e *topoEditor) linkForm(i int) *form {
	l, title, button := topology.Link{Type: topology.LinkTransit}, "New link", "Add"
	if i >= 0 {
		l = e.topo.Links[i]
		title, button = "Link "+l.Name, "Apply"
	} else {
		l.Name = e.freeName("link", func(n string) bool {
			return slices.ContainsFunc(e.topo.Links, func(l topology.Link) bool { return l.Name == n })
		})
	}
	var routers []option
	for _, r := range e.topo.Routers {
		routers = append(routers, option{r.Name, fmt.Sprintf("%s  AS%d", r.Name, r.ASN)})
	}
	name := textField("Name", l.Name, "Lowercase letters, digits and -.")
	kind := radioField("Type", l.Type, "", option{topology.LinkTransit, "transit"}, option{topology.LinkPeer, "peering"},
		option{topology.LinkIX, "exchange"}, option{topology.LinkIBGP, "iBGP"})
	providers := multiField("Providers", l.Providers, "They sell transit to the members. space selects.", routers...).
		when(func() bool { return kind.value() == topology.LinkTransit })
	servers := multiField("Route servers", l.RouteServers, "Optional. Without one, the members peer directly.", routers...).
		when(func() bool { return kind.value() == topology.LinkIX })
	members := multiField("Members", l.Members, "space selects.", routers...)
	multi := toggleField("One session", l.Multiprotocol, "Carry IPv4 and IPv6 in one BGP session (MP-BGP) instead of two.")
	return e.form(title, button, []*field{name, kind, providers, servers, members, multi}, func() (func(*topology.Topology), error) {
		if len(members.picked) == 0 {
			return nil, fieldError{members, "select the members with space"}
		}
		next := topology.Link{Name: name.value(), Type: kind.value(), Members: slices.Clone(members.picked), Multiprotocol: multi.on}
		if providers.shown() {
			next.Providers = slices.Clone(providers.picked)
		}
		if servers.shown() {
			next.RouteServers = slices.Clone(servers.picked)
		}
		return func(t *topology.Topology) {
			if i < 0 {
				t.Links = append(t.Links, next)
				e.cursor = len(t.Routers) + len(t.Links) - 1
				return
			}
			t.Links[i] = next
		}, nil
	})
}

func (e *topoEditor) networkForm() *form {
	v4 := textField("IPv4 network", e.topo.Subnet, "A /16. Each link gets a /24 from it.")
	v6 := textField("IPv6 network", e.topo.Subnet6, "A /48. Each link gets a /64 from it.")
	port := textField("First port", itoa(e.topo.UIPort), "The central UI uses it, the routers get the ports after it.")
	return e.form("Addresses and ports", "Apply", []*field{v4, v6, port}, func() (func(*topology.Topology), error) {
		n, err := strconv.Atoi(port.value())
		if err != nil {
			return nil, fieldError{port, fmt.Sprintf("%q is not a port", port.value())}
		}
		return func(t *topology.Topology) { t.Subnet, t.Subnet6, t.UIPort = v4.value(), v6.value(), n }, nil
	})
}

func (e *topoEditor) view(a *app, w, h int) (string, []zone) {
	state := a.th.faint.Render("saved ")
	if e.saving {
		state = a.th.accent.Render("saving… ")
	} else if e.changed {
		state = a.th.warn.Render("● unsaved changes ")
	}
	head := spread(a.th.badge.Render("Birdy Lab")+a.th.title.Render("  Topology of "+e.lab), state, w)

	var notes []string
	for _, warning := range e.warnings {
		notes = append(notes, a.paragraph(a.th.warn, "! "+warning, w-4)...)
	}
	if most := max((h-2)/4, 2); len(notes) > most {
		notes = append(notes[:most-1], a.th.warn.Render(itoa(len(notes)-most+1)+" more lines, see the Topology tab"))
	}
	notesH := 0
	if len(notes) > 0 {
		notesH = len(notes) + 2
	}
	bodyH := h - 2 - notesH
	left := min(max(w/3, 28), 44)
	list, zones := e.list(a, left, bodyH)
	facts := e.details(a, w-left-4)
	right := a.th.pane(e.detailTitle(), facts, w-left, bodyH, false)
	const minPlan = 13
	if planH := max(bodyH-len(facts)-2, bodyH*3/5); planH >= minPlan && w-left >= 50 {
		plan := a.th.pane("Map", strings.Split(a.plan(e.topo, e.routerName(), w-left-4, planH-2), "\n"), w-left, planH, false)
		right = plan + "\n" + a.th.pane(e.detailTitle(), facts, w-left, bodyH-planH, false)
	}
	parts := []string{head, lipgloss.JoinHorizontal(lipgloss.Top, list, right)}
	if notesH > 0 {
		parts = append(parts, a.th.pane("Worth a look", notes, w, notesH, false))
	}
	hints := []hint{{"enter", "edit"}, {"r", "new router"}, {"l", "new link"}, {"n", "network"}, {"delete", "remove"}, {"z", "undo"}, {"s", "save"}, {"?", "help"}, {"esc", "leave"}}
	return strings.Join(append(parts, a.hintLine(hints, w)), "\n"), zones
}

func (e *topoEditor) list(a *app, w, h int) (string, []zone) {
	type row struct {
		text string
		item int
	}
	rows := []row{{a.th.faint.Render("ROUTERS"), -1}}
	add := func(name, info string, item int) {
		if item != e.cursor {
			rows = append(rows, row{" " + spread(a.th.text.Render(name), a.th.muted.Render(info), w-5), item})
			return
		}
		rows = append(rows, row{a.th.accent.Render("▌") + a.th.selected.Render(spread(name, info, w-5)), item})
	}
	for i, r := range e.topo.Routers {
		add(r.Name, "AS"+strconv.FormatUint(uint64(r.ASN), 10), i)
	}
	rows = append(rows, row{"", -1}, row{a.th.faint.Render("LINKS"), -1})
	for i, l := range e.topo.Links {
		add(l.Name, l.Type, len(e.topo.Routers)+i)
	}
	if len(e.topo.Links) == 0 {
		rows = append(rows, row{a.th.muted.Render(" press l to add one"), -1})
	}
	visible := max(h-2, 1)
	at := slices.IndexFunc(rows, func(r row) bool { return r.item == e.cursor })
	e.offset = min(scrollTo(e.offset, at, visible), max(len(rows)-visible, 0))
	if at == 1 {
		e.offset = 0
	}
	var lines []string
	var zones []zone
	for _, r := range rows[e.offset:min(e.offset+visible, len(rows))] {
		lines = append(lines, r.text)
		if r.item >= 0 {
			zones = append(zones, zone{x: 1, y: 1 + len(lines), w: w - 2, h: 1, click: func() tea.Cmd {
				if e.cursor == r.item {
					return e.edit(a)
				}
				e.cursor = r.item
				return nil
			}})
		}
	}
	return a.th.pane("Routers and links", lines, w, h, true), zones
}

func (e *topoEditor) detailTitle() string {
	if i, ok := e.router(); ok {
		return e.topo.Routers[i].Name
	}
	if i, ok := e.link(); ok {
		return e.topo.Links[i].Name
	}
	return "Details"
}

var roleText = map[string]string{
	"ibgp": "iBGP", "provider": "transit from", "customer": "customer", "peer": "peer", "rs_server": "route server", "rs_client": "client",
}

func (e *topoEditor) routerName() string {
	if i, ok := e.router(); ok {
		return e.topo.Routers[i].Name
	}
	return ""
}

func (e *topoEditor) details(a *app, w int) []string {
	if i, ok := e.link(); ok {
		return append([]string{""}, a.diagram(e.topo, e.topo.Links[i], w)...)
	}
	if i, ok := e.router(); ok {
		return a.routerDetails(e.topo, e.topo.Routers[i])
	}
	return nil
}

func (a *app) routerDetails(topo *topology.Topology, r topology.Router) []string {
	yes := map[bool]string{true: "yes", false: "no"}
	fact := func(name, value string) string { return a.th.muted.Render(fit(name, 16)) + a.th.text.Render(value) }
	lines := []string{"",
		fact("AS number", strconv.FormatUint(uint64(r.ASN), 10)),
		fact("Port", itoa(topo.Port(r.Name))),
		fact("Reject invalid", map[bool]string{true: "IPv6, IPv4 marked", false: yes[r.ROV]}[r.KeepInvalidV4]),
		fact("Pipes", yes[r.Pipes]),
		fact("Writable", yes[r.Writable]),
	}
	if r.Feed != 0 {
		lines = append(lines, fact("Real routes", "of AS"+strconv.FormatUint(uint64(r.Feed), 10)))
	}
	live := a.live[a.selected]
	if u, ok := live.usage(r.Name); ok {
		lines = append(lines, fact("CPU, memory", cpuText(u.CPU)+", "+memoryText(u.Memory)))
	}
	lines = append(lines, "", a.th.faint.Render("SESSIONS"))
	neighbors := topo.Neighbors(r.Name)
	for _, n := range neighbors {
		mark, trouble := "", ""
		if live != nil {
			s := live.session(n.Link, r.Name, n.Router)
			mark, trouble = a.sessionMark(s)+" ", sessionTrouble(s)
		}
		lines = append(lines, mark+a.th.muted.Render(fit(roleText[n.Role], 13))+a.th.text.Render(n.Router)+a.th.faint.Render(fmt.Sprintf(" AS%d %s", n.ASN, n.Link)))
		if trouble != "" {
			lines = append(lines, "      "+a.th.bad.Render(trouble))
		}
	}
	if len(neighbors) == 0 {
		lines = append(lines, a.th.muted.Render("none"))
	}
	if len(r.Announce) > 0 {
		lines = append(lines, "", a.th.faint.Render("OWN PREFIXES"))
		for _, p := range r.Announce {
			lines = append(lines, a.th.text.Render(p))
		}
	}
	if r.Extra > 0 {
		lines = append(lines, "", a.th.faint.Render("CUSTOM.D"), a.th.text.Render(itoa(r.Extra)+" routes"))
	}
	if len(r.Routes) > 0 {
		lines = append(lines, "", a.th.faint.Render("ROUTES BEHIND"))
		for _, route := range r.Routes {
			path := ""
			for _, asn := range route.ASPath {
				path += " " + strconv.FormatUint(uint64(asn), 10)
			}
			lines = append(lines, a.th.text.Render(route.Prefix)+a.th.faint.Render(" path"+path))
		}
	}
	return lines
}
