package tui

import (
	"fmt"
	"image"
	"os"
	"strings"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/anim"
	"bloomfx.dev/bloom/fx"
	"bloomfx.dev/bloom/on"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/config"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/engine"
)

const (
	minWidth, minHeight = 60, 16
	// Below this width only the focused pane is shown.
	wideWidth = 90
)

var (
	labListID       = bloom.NewID("labs")
	containerListID = bloom.NewID("containers")
)

func (a *app) View() tea.View {
	v := a.ui.View(a.w, a.h, bloom.MinSize(minWidth, minHeight, bloom.LayoutFunc(func(bloom.Context) bloom.Child { return a.layout() })))
	v.AltScreen, v.ReportFocus = true, true
	v.WindowTitle = "Birdy Lab"
	for _, lab := range a.labs {
		if j := a.jobs[lab.ID]; j != nil && j.running {
			v.WindowTitle = "Birdy Lab: " + lab.ID + " " + j.summary()
			// The first step has no measurable progress yet.
			v.ProgressBar = tea.NewProgressBar(tea.ProgressBarIndeterminate, 0)
			if p := j.progress(); p > 0 {
				v.ProgressBar = tea.NewProgressBar(tea.ProgressBarDefault, int(p*100))
			}
		}
	}
	return v
}

func (a *app) layout() bloom.Child {
	first := 0
	for i, d := range a.dialogs {
		if d.full() {
			first = i
		}
	}
	// Layers let the backgrounds beneath them shine through, so nothing is drawn
	// below one that covers the whole screen.
	var base bloom.Child
	if !a.fx.splash.Shown() && (len(a.dialogs) == 0 || !a.dialogs[first].full()) {
		base = a.mainView()
	}
	var layers []bloom.LayerNode
	if a.fx.burst.Animating() {
		// A layer of its own: wrapping the base would make bloom see all of it as
		// new and close tooltips.
		layers = append(layers, bloom.Layer(bloom.Text(" ")).Transparent().Transition(a.fx.burst.Float()).
			Backdrop(fx.Burst{At: image.Pt((a.listWidth()+a.w)/2, a.h/2), Count: 90, Seed: a.fx.seed}))
	}
	for _, d := range a.dialogs[first:] {
		layers = append(layers, a.dialogLayer(d))
	}
	layers = append(layers, a.toastLayers()...)
	return bloom.Overlay(base, append(layers, a.splashLayer())...)
}

func (a *app) listWidth() int {
	switch {
	case a.w >= wideWidth:
		return min(max(a.w/4, 32), 44)
	case a.inDetail:
		return 0
	}
	return a.w
}

func (a *app) mainView() bloom.Child {
	left := a.listWidth()
	var panes []bloom.Child
	if left > 0 {
		panes = append(panes, bloom.Fixed(left, a.labColumn(left, a.h-2)))
	}
	if right := a.w - left; right > 0 {
		panes = append(panes, bloom.Fixed(right, a.detailView(right, a.h-2)))
	}
	return bloom.Column(
		bloom.Fixed(1, a.header()),
		bloom.Fill(bloom.Row(panes...)),
		bloom.Fixed(1, bloom.Text(a.hints()).NoWrap()),
	)
}

func (a *app) header() bloom.Child {
	logo := bloom.Text(" ◆ " + a.th.gradient("Birdy Lab"))
	var brand bloom.Child = logo.Style(a.th.accent)
	if a.anyRunning() {
		brand = bloom.Transition(a.fx.phase(1800*time.Millisecond), brand, fx.Shimmer{Color: a.th.text.GetForeground(), Width: 4})
	}
	running, containers := 0, 0
	for _, lab := range a.labs {
		if st := a.status[lab.ID]; st != nil && st.Running > 0 {
			running++
			containers += st.Running
		}
	}
	stats := ""
	// The tiles of the overview say the same.
	if running > 0 && !(a.overviewShown() && a.h-2 >= tilesFrom) {
		stats = "● " + itoa(running) + " of " + itoa(len(a.labs)) + " labs up, " + itoa(containers) + " containers"
	}
	setup := func() tea.Cmd { return a.openForm(a.birdyForm("", nil)) }
	birdy := bloom.Text(" Birdy-ng: " + birdyText(a.svc.Birdy(nil)) + " ").Style(a.th.tool)
	if a.svc.Birdy(nil).Mode == "" {
		birdy = bloom.Text(" Birdy-ng is not set up ").Style(a.th.tool.Inherit(a.th.warn).Foreground(a.th.warn.GetForeground()))
	}
	return bloom.Row(
		bloom.Fixed(12, brand),
		bloom.Auto(bloom.Text(stats).Style(a.th.ok).Truncate()).Collapsible(1),
		bloom.Space(),
		bloom.Auto(birdy.Truncate().HoverStyle(a.th.toolHover).Tooltip("Choose where Birdy-ng comes from  B").On(on.Click(setup))),
		bloom.Text(" ? ").Style(a.th.tool).HoverStyle(a.th.toolHover).Tooltip("Show all keys").
			On(on.Click(func() tea.Cmd { a.push(a.help()); return nil })),
	).Gap(2)
}

func birdyText(b config.Birdy) string {
	switch b.Mode {
	case config.BirdySource:
		return "source " + home(b.Source)
	case config.BirdyBinary:
		return "binary " + home(b.Binary)
	case config.BirdyImage:
		return "image " + b.Image
	}
	return "not set"
}

// home shortens paths for display.
func home(p string) string {
	if dir, err := os.UserHomeDir(); err == nil && (p == dir || strings.HasPrefix(p, dir+"/")) {
		return "~" + p[len(dir):]
	}
	return p
}

func engineText(lab config.Lab) string {
	s := lab.Engine
	if lab.Context != "" {
		s += ":" + lab.Context
	}
	if lab.Sudo {
		s = "sudo " + s
	}
	return s
}

func (a *app) paragraph(style lipgloss.Style, text string, w int) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		for _, part := range wrap(clean(l), w) {
			out = append(out, style.Render(part))
		}
	}
	return out
}

func ports(c engine.Container) string {
	var out []string
	for _, p := range c.Ports {
		p = strings.TrimSuffix(strings.Replace(p, "->", "→", 1), "/tcp")
		// Docker lists IPv4 and IPv6 wildcards separately.
		if !strings.HasPrefix(p, "[::]") && !strings.HasPrefix(p, ":::") || len(c.Ports) == 1 {
			out = append(out, p)
		}
	}
	return strings.Join(out, ", ")
}

func (a *app) border(focused bool) lipgloss.Style {
	line := a.th.line
	if focused {
		line = a.th.lineFocus
	}
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(line).Padding(0, 1)
}

func (a *app) scrollbar(id bloom.ID) bloom.Child {
	return bloom.ScrollbarOf(id).Style(bloom.ScrollbarStyle{ThumbStyle: a.th.accent}).
		HoverStyle(bloom.ScrollbarStyle{Thumb: "█", ThumbStyle: a.th.accent})
}

func (a *app) detailView(w, h int) bloom.Child {
	lab, ok := a.current()
	if !ok {
		return a.welcome()
	}
	st := a.status[lab.ID]
	if a.overviewShown() {
		return a.overview(lab, st, w, h)
	}
	body, bar, note := a.tabBody(lab, st, w-4, h-5)
	return a.labBox(lab, st, w-4, body, bar, note)
}

// labBox frames what is shown of a lab with its tabs, facts and tools.
func (a *app) labBox(lab config.Lab, st *labStatus, inner int, body, bar bloom.Child, note string) bloom.Child {
	box := bloom.Box(a.border(a.inDetail), bloom.Column(
		bloom.Fixed(1, bloom.Row(bloom.Fill(bloom.Text(lab.Label).Style(a.th.title).Truncate()), bloom.Auto(a.toolbar(lab, inner))).Gap(1)),
		bloom.Fixed(1, bloom.Text(a.facts(lab)).Style(a.th.muted).Truncate()),
		bloom.Fixed(1, nil),
		bloom.Fill(body),
	))
	if a.w >= wideWidth {
		box = box.Edge(bloom.Top, bloom.Start, a.overviewLabel())
	}
	for _, t := range a.tabs() {
		box = box.Edge(bloom.Top, bloom.Start, a.tabLabel(t))
	}
	state := a.th.muted.Render(" checking… ")
	if st != nil {
		text := string(st.State)
		if st.Total > 0 {
			text += " " + itoa(st.Running) + "/" + itoa(st.Total)
		}
		state = " " + a.th.state(st.State) + " " + a.th.text.Render(text) + " "
	}
	box = box.Edge(bloom.Top, bloom.End, bloom.Text(state))
	if note != "" {
		box = box.Edge(bloom.Bottom, bloom.End, bloom.Text(" "+note+" ").Style(a.th.faint))
	}
	if bar != nil {
		box = box.Edge(bloom.Right, bloom.Stretch, bar)
	}
	switch {
	case a.running(lab.ID):
		j := a.jobs[lab.ID]
		text := " " + a.spin() + " " + j.summary() + " " + duration(time.Since(j.started)) + " "
		box = box.Edge(bloom.Bottom, bloom.Start, bloom.Text(text).Style(a.th.accent)).
			BorderFx(a.fx.phase(2200*time.Millisecond), fx.Comet{Color: a.th.brand[2], Length: 22})
	case st != nil && st.State == engine.StateUnhealthy:
		box = box.BorderFx(a.fx.phase(2400*time.Millisecond), fx.Pulse{Color: a.th.badColor})
	}
	if a.fx.shake.Animating() {
		return bloom.Transition(a.fx.shake.Float(), box, fx.Shake{Amount: 2})
	}
	return box
}

func (a *app) welcome() bloom.Child {
	line := func(key, text string, run func() tea.Cmd) bloom.Child {
		return bloom.Text(a.th.accent.Render(" "+key+" ") + a.th.text.Render(" "+text+" ")).HoverStyle(a.th.hover).On(on.Click(run))
	}
	return bloom.Box(a.border(a.inDetail), bloom.Centered(bloom.Column(
		a.logo(),
		bloom.Fixed(1, nil),
		line("a", "add a lab from a BGP topology or your Compose files", func() tea.Cmd { a.push(a.addMenu()); return nil }),
		line("B", "choose where Birdy-ng comes from", func() tea.Cmd { return a.openForm(a.birdyForm("", nil)) }),
		line("?", "show all keys", func() tea.Cmd { a.push(a.help()); return nil }),
	)))
}

func (a *app) facts(lab config.Lab) string {
	parts := []string{engineText(lab)}
	if lab.Birdy.Mode != "" {
		parts = append(parts, "Birdy-ng: "+birdyText(a.svc.Birdy(&lab)))
	}
	parts = append(parts, home(a.svc.Root(lab)))
	if lab.Description != "" {
		parts = append([]string{lab.Description}, parts...)
	}
	return strings.Join(parts, " · ")
}

func (a *app) tabLabel(t tab) bloom.Child {
	label := " " + tabNames[t] + " "
	if j := a.jobs[a.selected]; t == tabOutput && j != nil {
		switch {
		case j.running:
			label = " " + a.spin() + label
		case j.err != nil:
			label = " ✗" + label
		}
	}
	return a.tabText(label, a.inDetail && t == a.tab, func() { a.setTab(t) })
}

func (a *app) overviewLabel() bloom.Child {
	return a.tabText(" Overview ", !a.inDetail, func() { a.inDetail, a.filter = false, nil })
}

func (a *app) tabText(label string, open bool, show func()) bloom.Child {
	style, hover := a.th.muted, a.th.input
	if open {
		style = a.th.badge.Padding(0)
		hover = style
	}
	return bloom.Text(label).Style(style).HoverStyle(hover).On(on.Click(func() tea.Cmd { show(); return nil }))
}

var toolIcons = map[string]string{"up": "▶", "down": "■", "restart": "↻", "build": "◆", "rebuild": "⟳", "stop action": "✕", "open in browser": "↗"}

func (a *app) toolbar(lab config.Lab, room int) bloom.Child {
	var items []menuItem
	busy := a.running(lab.ID)
	for _, item := range a.labItems(lab) {
		if toolIcons[item.label] != "" && (!busy || item.label == "stop action" || item.label == "open in browser") {
			items = append(items, item)
		}
	}
	width := 3
	for _, item := range items {
		width += len(item.label) + 5
	}
	var tools []bloom.Child
	for _, item := range items {
		text := " " + toolIcons[item.label] + " "
		if width < room-ansi.StringWidth(lab.Label)-2 {
			text += item.label + " "
		}
		hover := a.th.toolHover
		if item.danger {
			hover = a.th.toolDanger
		}
		tools = append(tools, bloom.Text(text).NoWrap().Style(a.th.tool).HoverStyle(hover).Tooltip(item.desc+"  "+item.key).On(on.Click(item.run)))
	}
	more := bloom.Text(" ⋯ ").Style(a.th.tool).HoverStyle(a.th.toolHover).Tooltip("Everything this lab can do  enter").
		On(on.ClickAt(func(e on.Event) tea.Cmd { a.labMenu(lab, &e.Screen); return nil }))
	return bloom.Row(append(tools, more)...).Gap(1)
}

// tabBody returns the content of the open tab with its scrollbar and a note
// for the border.
func (a *app) tabBody(lab config.Lab, st *labStatus, w, h int) (body, bar bloom.Child, note string) {
	switch a.tab {
	case tabTopology:
		return a.topologyBody(lab, st, w, h)
	case tabLogs:
		return a.logsBody(st, w)
	case tabOutput:
		return a.outputBody(lab, w)
	}
	return a.containersBody(lab, st, w)
}

func (a *app) lines(lines ...string) bloom.Child {
	return bloom.Text(strings.Join(lines, "\n")).NoWrap()
}

func (a *app) containersBody(lab config.Lab, st *labStatus, w int) (body, bar bloom.Child, note string) {
	switch {
	case st == nil:
		return bloom.Skeleton(w/2, 0, w*3/4, w*2/3, w*4/5).Shimmer(a.fx.phase(1400 * time.Millisecond)), nil, ""
	case st.Error != "":
		return a.lines(append(a.paragraph(a.th.bad, st.Error, w), "", a.th.muted.Render("Checked again every few seconds."))...), nil, ""
	case len(st.Containers) == 0:
		return a.lines(a.th.text.Render("This lab has no containers."), "",
			a.th.accent.Render("u")+a.th.muted.Render("  start it"),
			a.th.accent.Render("b")+a.th.muted.Render("  build the images first, needed once and after changes"),
			a.th.accent.Render("R")+a.th.muted.Render("  build and start")), nil, ""
	}
	nameW, statusW, portW := len("SERVICE"), len("STATUS"), len("PORTS")
	for _, c := range st.Containers {
		nameW, statusW = max(nameW, ansi.StringWidth(c.Service)), max(statusW, ansi.StringWidth(c.Status))
		portW = max(portW, ansi.StringWidth(ports(c))+2)
	}
	nameW, statusW = min(nameW, w/3), min(statusW, w/3)
	live := a.live[lab.ID]
	// Leaves room for the ports, they lead to the web interface.
	useW := 0
	if w-nameW-statusW-9-usageWidth >= min(portW, 16) {
		useW = usageWidth
	}
	portW = min(portW, max(w-nameW-statusW-useW-8, 0))
	columns := func(mark, icon, name, status, use, port, image bloom.Child) bloom.Child {
		cells := []bloom.Child{
			bloom.Row(bloom.Fixed(1, mark), bloom.Fixed(2, icon), bloom.Fixed(nameW, name)),
			bloom.Fixed(statusW, status),
		}
		if useW > 0 {
			cells = append(cells, bloom.Fixed(useW-2, use))
		}
		cells = append(cells, bloom.Fixed(portW, port))
		if w-nameW-statusW-useW-portW-9 >= 12 {
			cells = append(cells, bloom.Fill(image))
		}
		return bloom.Row(cells...).Gap(2)
	}
	head := func(s string) bloom.Child { return bloom.Text(s).Style(a.th.faint) }
	row := func(i int) bloom.Child {
		c := st.Containers[i]
		image, _, _ := strings.Cut(c.Image, "@")
		style, status, mark := a.th.text, a.th.muted, ""
		switch {
		case c.State != "running":
			style = a.th.muted
		case c.Health == "healthy":
			status = a.th.ok
		case c.Health == "unhealthy":
			status = a.th.bad
		}
		box, hover := lipgloss.NewStyle(), a.th.hover
		if i == a.container && a.inDetail {
			mark, style = "▌", style.Bold(true)
			box = box.Background(a.th.selected.GetBackground())
			hover = box
		}
		use := ""
		if u, ok := live.usage(c.Service); ok {
			use = usageLine(cpuText(u.CPU), memoryText(u.Memory))
		}
		var port bloom.Child = bloom.Text(ports(c)).Style(a.th.muted).Truncate()
		if c.State == "running" && c.Published() {
			// Hugs its text, the empty rest of the column belongs to the row.
			port = bloom.Row(bloom.Text("↗ " + ports(c)).Style(a.th.accent).Truncate().HoverStyle(a.th.toolHover).
				On(on.Click(func() tea.Cmd { return a.openWeb(c) })))
		}
		return bloom.Box(box, columns(bloom.Text(mark).Style(a.th.accent), bloom.Text(a.th.container(c)),
			bloom.Text(c.Service).Style(style).Truncate(), bloom.Text(c.Status).Style(status).Truncate(),
			bloom.Text(use).Style(a.th.muted), port, bloom.Text(image).Style(a.th.muted).Truncate())).HoverStyle(hover).On(
			on.Click(func() tea.Cmd {
				again := a.inDetail && a.container == i
				a.inDetail, a.container = true, i
				if again {
					a.containerMenu(nil)
				}
				return nil
			}),
			on.RightClickAt(func(e on.Event) tea.Cmd {
				a.inDetail, a.container = true, i
				a.containerMenu(&e.Screen)
				return nil
			}),
		)
	}
	list := bloom.List(len(st.Containers), row).ID(containerListID).Keep(a.container).
		On(on.Scroll(func(_, dy int) tea.Cmd { a.scroll(dy); return nil }))
	note = itoa(min(a.container, len(st.Containers)-1)+1) + " of " + itoa(len(st.Containers))
	if live != nil && live.err != nil {
		reason, _, _ := strings.Cut(live.err.Error(), "\n")
		note = ansi.Truncate(clean("no live data: "+reason), max(w/2, 20), "…") + " · " + note
	}
	return bloom.Column(bloom.Fixed(1, columns(nil, nil, head("SERVICE"), head("STATUS"), head(usageLine("CPU", "MEMORY")), head("PORTS"), head("IMAGE"))), bloom.Fill(list)),
		a.scrollbar(containerListID), note
}

// usageWidth includes the gap to the next column.
const usageWidth = 18

func usageLine(cpu, memory string) string { return fmt.Sprintf("%5s %10s", cpu, memory) }

const (
	routerPanel = 44
	// Below this width of the tab the map needs all of it.
	routerPanelFrom = 104
)

func (a *app) toggleRouterPanel() tea.Cmd {
	if a.w-a.listWidth()-4 < routerPanelFrom {
		return a.toast(toastInfo, "The window is too narrow for the router details, v lists them")
	}
	a.topo.wide = !a.topo.wide
	return nil
}

func (a *app) topologyBody(lab config.Lab, st *labStatus, w, h int) (body, bar bloom.Child, note string) {
	a.loadTopology(lab)
	if a.topo.err != nil {
		return a.lines(append(a.paragraph(a.th.bad, a.topo.err.Error(), w), "", a.th.muted.Render("Press t to repair it."))...), nil, ""
	}
	if a.topo.list {
		lines := a.topologyList(w, h)
		top := a.topo.scroll
		return bloom.Auto(a.lines(lines[top:]...)).On(on.Scroll(func(_, dy int) tea.Cmd { a.scroll(3 * dy); return nil })),
			bloom.Scrollbar(len(lines), h, top).Style(bloom.ScrollbarStyle{ThumbStyle: a.th.accent}).
				OnScroll(func(at int) tea.Cmd { a.topo.scroll = at; return nil }), ""
	}
	mapW, panel := w, w >= routerPanelFrom && !a.topo.wide
	if panel {
		mapW = w - routerPanel - 2
	}
	picture := a.mapNode(st, mapW, max(h-1, 1))
	legend := ""
	for _, kind := range []string{"transit", "peer", "ix", "ibgp"} {
		legend += lipgloss.NewStyle().Foreground(a.th.links[kind]).Render("━━ ") + a.th.muted.Render(linkText[kind]) + "   "
	}
	legend += a.th.bad.Render("╍╍ ") + a.th.muted.Render("BGP down")
	cells := []bloom.Child{bloom.Fixed(mapW, picture)}
	topo := a.topo.topo
	if panel {
		r := topo.Routers[a.topo.focusedRouter()]
		title := lipgloss.NewStyle().Foreground(a.th.service(asText(r.ASN)).GetForeground()).Bold(true).Render(r.Name)
		cells = append(cells, bloom.Fixed(routerPanel, bloom.Text(title+"\n"+strings.Join(a.routerDetails(topo, r), "\n")).NoWrap()))
	}
	switch n := len(topo.Warnings()); n {
	case 0:
	case 1:
		note = "1 warning, v shows it"
	default:
		note = itoa(n) + " warnings, v shows them"
	}
	foot := []bloom.Child{bloom.Fill(bloom.Text(legend).Truncate().NoTooltip())}
	if w >= routerPanelFrom {
		text := " hide details » "
		if a.topo.wide {
			text = " « show details "
		}
		foot = append(foot, bloom.Auto(bloom.Text(text).NoWrap().Style(a.th.tool).HoverStyle(a.th.toolHover).
			Tooltip("Facts and sessions of the router beside the map  i").On(on.Click(a.toggleRouterPanel))))
	}
	return bloom.Column(bloom.Fill(bloom.Row(cells...).Gap(2)), bloom.Fixed(1, bloom.Row(foot...).Gap(1))), nil, note
}

func (a *app) logBody(v *logView, info string, w int) (body, bar bloom.Child, note string) {
	note = v.position(a.ui.Frame())
	if a.filter != nil {
		a.filter.SetWidth(max(w/2, 10))
		info = a.th.accent.Render("/") + a.filter.View()
		note = itoa(len(v.shown)) + " lines"
	} else if v.filter != "" {
		info += a.th.muted.Render("  filter ") + a.th.match.Render(v.filter) + a.th.faint.Render(" esc clears")
	}
	return bloom.Column(bloom.Fixed(1, bloom.Text(info).NoWrap()), bloom.Fixed(1, nil), bloom.Fill(v.node())), a.scrollbar(v.id), note
}

func (a *app) logsBody(st *labStatus, w int) (body, bar bloom.Child, note string) {
	info := a.th.muted.Render("all services")
	if a.service != "" {
		info = a.th.service(a.service).Render(a.service)
	}
	info += a.th.faint.Render("  s choose service")
	v := a.logs.view
	if len(v.lines) == 0 {
		text := "Waiting for output…"
		if st == nil || st.Total == 0 {
			text = "No containers, no logs. Press u to start the lab."
		} else if a.logs.ended {
			text = "The logs are empty."
		}
		return a.lines(info, "", a.th.muted.Render(text)), nil, ""
	}
	return a.logBody(v, info, w)
}

func (a *app) outputBody(lab config.Lab, w int) (body, bar bloom.Child, note string) {
	j := a.jobs[lab.ID]
	if j == nil {
		return a.lines(a.th.muted.Render("The output of actions like start or build appears here.")), nil, ""
	}
	var parts []string
	for _, s := range j.steps {
		switch {
		case !s.done:
			parts = append(parts, a.th.accent.Render(a.spin()+" "+s.name))
		case s.err != nil:
			parts = append(parts, a.th.bad.Render("✗ "+s.name))
		default:
			parts = append(parts, a.th.ok.Render("✓ ")+a.th.text.Render(s.name)+a.th.faint.Render(" "+duration(s.elapsed)))
		}
	}
	if more := j.total - len(j.steps); more > 0 && j.running {
		parts = append(parts, a.th.faint.Render(itoa(more)+" more"))
	}
	info := strings.Join(parts, "  ")
	if j.running && j.total > 1 {
		info = a.th.progress(j.progress(), 16) + "  " + info
	}
	return a.logBody(j.view, info, w)
}

func (a *app) toastLayers() []bloom.LayerNode {
	styles := map[toastKind]lipgloss.Style{toastInfo: a.th.muted, toastOK: a.th.ok, toastWarn: a.th.warn, toastBad: a.th.bad}
	icons := map[toastKind]string{toastInfo: "·", toastOK: "✓", toastWarn: "!", toastBad: "✗"}
	var layers []bloom.LayerNode
	bottom := 1
	for i := len(a.toasts) - 1; i >= 0; i-- {
		t := a.toasts[i]
		text := wrap(t.text, min(a.w-10, 56))
		if len(text) > 4 {
			text = append(text[:3], "…")
		}
		style := styles[t.kind]
		card := bloom.Box(lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(style.GetForeground()).
			BorderBackground(a.th.background).Background(a.th.background).Padding(0, 1),
			bloom.Text(style.Bold(true).Render(icons[t.kind])+" "+a.th.text.Render(strings.Join(text, "\n  "))).NoWrap())
		layers = append(layers, bloom.Layer(card).ID(t.id).Anchor(bloom.End, bloom.End).Offset(-1, -bottom).Animate().
			Enter(nil, fx.Slide{From: bloom.Right}).Exit([]anim.Option{anim.Duration(180 * time.Millisecond)}, fx.Fade{}).
			On(on.Click(func() tea.Cmd { a.dropToast(t.n); return nil })))
		bottom += len(text) + 2
	}
	return layers
}

type hint struct{ key, text string }

func (a *app) hints() string {
	var hints []hint
	switch {
	case a.filter != nil:
		return a.hintLine([]hint{{"enter", "keep filter"}, {"esc", "clear"}}, a.w)
	case a.inDetail && a.logView() != nil:
		hints = []hint{{"/", "filter"}, {"f", "follow"}, {"y", "copy"}}
		if a.tab == tabLogs {
			hints = append(hints, hint{"s", "service"})
		}
		if a.running(a.selected) {
			hints = append(hints, hint{"x", "stop action"})
		}
		hints = append(hints, hint{"←→", "tabs"}, hint{"esc", "back"})
	case a.inDetail && a.tab == tabTopology:
		hints = []hint{{"↑↓", "router"}, {"enter", "menu"}, {"w", "web"}, {"i", "details"}, {"v", "list"}, {"t", "edit"}, {"R", "rebuild"}, {"←→", "tabs"}, {"esc", "back"}}
		if a.topo.list {
			hints = []hint{{"v", "map"}, {"t", "edit"}, {"R", "rebuild"}, {"←→", "tabs"}, {"esc", "back"}}
		}
	case a.inDetail:
		hints = []hint{{"enter", "container"}, {"w", "web"}, {"u", "up"}, {"d", "down"}, {"r", "restart"}, {"←→", "tabs"}, {"esc", "back"}}
	default:
		hints = []hint{{"enter", "all actions"}, {"tab", "details"}, {"u", "up"}, {"d", "down"}, {"r", "restart"}, {"b", "build"}, {"R", "rebuild"}, {"a", "add"}, {"e", "edit"}}
	}
	return a.hintLine(append(hints, hint{"?", "help"}, hint{"q", "quit"}), a.w)
}

// hintLine leaves out what does not fit, the last two always stay.
func (a *app) hintLine(hints []hint, w int) string {
	render := func(h hint) string { return a.th.accent.Render(h.key) + " " + a.th.muted.Render(h.text) }
	tail := ""
	for _, h := range hints[max(len(hints)-2, 0):] {
		tail += "   " + render(h)
	}
	line := ""
	for _, h := range hints[:max(len(hints)-2, 0)] {
		s := "   " + render(h)
		if ansi.StringWidth(line+s+tail) > w {
			break
		}
		line += s
	}
	return fit(strings.TrimPrefix(line+tail, "  "), w)
}
