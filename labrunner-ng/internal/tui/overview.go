package tui

import (
	"fmt"
	"slices"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/fig"
	"bloomfx.dev/bloom/fig/fonts"
	"bloomfx.dev/bloom/on"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/config"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/engine"
)

const (
	tileHeight = 5
	// The panes around the lab give way first when the window is low.
	tilesFrom   = 26
	actionsFrom = 20
	maxActions  = 6
	// Four tiles need this much width.
	loadFrom = 92

	minMapW, minMapH = 50, 11
)

// overview is the right side while the lab list has the focus.
func (a *app) overview(lab config.Lab, st *labStatus, w, h int) bloom.Child {
	var rows []bloom.Child
	if h >= tilesFrom {
		rows = append(rows, bloom.Fixed(tileHeight, a.tiles(w)))
		h -= tileHeight
	}
	lower, lowerH := bloom.Child(nil), 0
	if j := a.jobs[lab.ID]; h >= actionsFrom-tileHeight && j != nil && j.running {
		lowerH = min(max(h/3, 6), 16)
		lower = a.panel("Output of "+j.req.Action, j.view.node()).Edge(bloom.Right, bloom.Stretch, a.scrollbar(j.view.id))
	} else if actions := a.newest(maxActions, func(e event) bool { return e.action }); h >= actionsFrom-tileHeight && len(actions) > 0 {
		lowerH = min(len(actions), h/6) + 2
		lower = a.lastActions(actions[:lowerH-2])
	}
	body := a.labPreview(lab, st, w-4, h-lowerH-5)
	rows = append(rows, bloom.Fill(a.labBox(lab, st, w-4, body, nil, "")))
	if lower != nil {
		rows = append(rows, bloom.Fixed(lowerH, lower))
	}
	return bloom.Column(rows...)
}

func (a *app) tiles(w int) bloom.Child {
	labs, healthy, total := 0, 0, 0
	for _, lab := range a.labs {
		st := a.status[lab.ID]
		if st == nil || st.Running == 0 {
			continue
		}
		labs++
		for _, c := range st.Containers {
			switch {
			case c.State == "running" && (c.Health == "" || c.Health == "healthy"):
				healthy++
				total++
			// Finished init containers have done their part.
			case a.th.container(c) != a.th.faint.Render("○"):
				total++
			}
		}
	}
	problems := a.problems()
	share := func(n, of int) lipgloss.Style {
		if n < of {
			return a.th.warn
		}
		return a.th.ok
	}
	tile := func(title, number string, style lipgloss.Style, first, second string) bloom.BoxNode {
		digits := fig.Text(number).Font(fonts.Future()).Paint(fig.Gradient(style.GetForeground(), style.GetForeground()))
		return a.panel(title, bloom.Row(bloom.Auto(digits), bloom.Fill(bloom.Column(
			bloom.Text(first).Style(a.th.text).Truncate(),
			bloom.Text(second).Style(a.th.muted).Truncate(),
		))).Gap(2))
	}

	// A large zero reads like a box, words say what it means.
	none := func(title, mark, first, second string) bloom.BoxNode {
		return a.panel(title, bloom.Column(bloom.Text(mark+" "+a.th.text.Render(first)).Truncate(), bloom.Text("  "+second).Style(a.th.muted).Truncate()))
	}
	off := a.th.faint.Render("○")

	trouble := none("Problems", a.th.ok.Render("✓"), "all good", "")
	if n := len(problems); n > 0 {
		second := problems[0].lab
		if n > 1 {
			second += ", " + itoa(n-1) + " more"
		}
		trouble = tile("Problems", itoa(n), a.th.bad, problems[0].text, second).
			HoverStyle(a.border(false).BorderForeground(a.th.badColor)).On(on.Click(a.showProblems))
	}
	idle := "all running"
	if n := len(a.labs) - labs; n > 0 {
		idle = itoa(n) + " not running"
	}
	up := none("Labs up", off, "none running", "of "+itoa(len(a.labs)))
	if labs > 0 {
		up = tile("Labs up", itoa(labs), a.th.ok, "of "+itoa(len(a.labs)), idle)
	}
	health := none("Healthy", off, "no containers", "")
	switch {
	case healthy > 0:
		health = tile("Healthy", itoa(healthy), share(healthy, total), "of "+itoa(total), "containers")
	case total > 0:
		health = none("Healthy", a.th.warn.Render("◐"), "none yet", "of "+itoa(total)+" containers")
	}
	tiles := []bloom.Child{bloom.Fill(up), bloom.Fill(health)}
	if w >= loadFrom {
		var load engine.Usage
		for _, lab := range a.labs {
			u, _ := a.live[lab.ID].total()
			load.CPU += u.CPU
			load.Memory += u.Memory
		}
		used := none("Load", off, "no load", "")
		switch {
		case load.CPU >= 0.5:
			used = tile("Load", fmt.Sprintf("%.0f", load.CPU), a.th.ok, "% of a core", memoryText(load.Memory))
		case load.Memory > 0:
			used = none("Load", a.th.ok.Render("●"), "idle", memoryText(load.Memory))
		case labs > 0:
			used = none("Load", off, "measuring…", "")
		}
		tiles = append(tiles, bloom.Fill(used))
	}
	return bloom.Row(append(tiles, bloom.Fill(trouble))...)
}

func (a *app) lastActions(events []event) bloom.Child {
	labW, textW := 0, 0
	for _, e := range events {
		labW, textW = max(labW, len(e.lab)), max(textW, len(e.text))
	}
	var lines []bloom.Child
	for _, e := range events {
		line := a.th.faint.Render(e.at.Format("15:04")) + " " + a.icon(e.kind) + " " + a.th.text.Render(fit(e.lab, labW)) + "  " +
			a.th.muted.Render(fit(e.text, textW)) + "  " + a.th.faint.Render(duration(e.took))
		lines = append(lines, bloom.Fixed(1, bloom.Text(line).Truncate().HoverStyle(a.th.hover).On(on.Click(func() tea.Cmd {
			if _, ok := a.lab(e.lab); ok {
				a.selectLab(e.lab)
				a.setTab(tabOutput)
			}
			return nil
		}))))
	}
	return a.panel("Last actions", bloom.Column(lines...))
}

// labPreview shows the map of a lab, or its containers if it has none.
func (a *app) labPreview(lab config.Lab, st *labStatus, w, h int) bloom.Child {
	if lab.Topology != "" && w >= minMapW && h >= minMapH {
		a.loadTopology(lab)
		if a.topo.err == nil {
			a.topo.preview = true
			return a.mapNode(st, w, h)
		}
	}
	a.topo.preview = false
	if st == nil || len(st.Containers) == 0 {
		body, _, _ := a.containersBody(lab, st, w)
		return body
	}
	return a.containerGrid(st.Containers, w, h)
}

// containerGrid shows containers as cards, or in fewer lines if they would not
// all fit.
func (a *app) containerGrid(containers []engine.Container, w, h int) bloom.Child {
	const gap = 2
	nameW := 0
	for _, c := range containers {
		nameW = max(nameW, min(len(c.Service), 28))
	}
	grid := func(cellW int) (cols, rows int) {
		cols = max((w+gap)/(cellW+gap), 1)
		return cols, (len(containers) + cols - 1) / cols
	}
	cols, rows := grid(max(nameW+8, 26))
	lines := cardHeight
	if rows*lines > h {
		cols, rows = grid(max(nameW+2, 16))
		lines = 2
	}
	if rows*lines > h {
		lines = 1
	}
	hidden := 0
	if room := max(h, 1) * cols; lines == 1 && len(containers) > room {
		hidden = len(containers) - room + 1
	}
	var cells []bloom.Child
	for i, c := range containers[:len(containers)-hidden] {
		cells = append(cells, bloom.Fill(a.containerCell(c, lines)).On(
			on.Click(func() tea.Cmd {
				a.setTab(tabContainers)
				a.container = i
				return nil
			}),
			on.RightClickAt(func(e on.Event) tea.Cmd {
				a.setTab(tabContainers)
				a.container = i
				a.containerMenu(&e.Screen)
				return nil
			}),
		))
	}
	if hidden > 0 {
		cells = append(cells, bloom.Text("  "+itoa(hidden)+" more").Style(a.th.faint).
			On(on.Click(func() tea.Cmd { a.setTab(tabContainers); return nil })))
	}
	return bloom.Column(bloom.Auto(bloom.Grid(cols, cells...).Gap(gap, 0)))
}

func (a *app) containerCell(c engine.Container, lines int) bloom.Child {
	title := a.th.container(c) + " " + a.th.text.Render(c.Service)
	name := bloom.Text(title).Truncate()
	status, bad := a.th.muted.Render(c.Status), trouble(c)
	if bad != "" {
		status = a.th.bad.Render(bad)
	} else if up, _ := uptime(c); up != "" {
		status = a.th.muted.Render("up " + up)
	}
	switch lines {
	case 1:
		return name.HoverStyle(a.th.hover)
	case 2:
		return bloom.Column(bloom.Fixed(1, name.HoverStyle(a.th.hover)), bloom.Fixed(1, bloom.Text("  "+status).Truncate()))
	}
	frame := a.border(false)
	if bad != "" {
		frame = frame.BorderForeground(a.th.badColor)
	}
	usage := ""
	if u, ok := a.live[a.selected].usage(c.Service); ok {
		usage = a.th.muted.Render(cpuText(u.CPU) + " " + memoryText(u.Memory))
	}
	port := ""
	if c.State == "running" && c.Published() {
		port = a.th.accent.Render("↗ ") + a.th.muted.Render(ports(c))
	}
	return bloom.Box(frame, bloom.Column(
		bloom.Fixed(1, bloom.Row(bloom.Fill(bloom.Text(status).Truncate()), bloom.Auto(bloom.Text(usage)).Collapsible(1)).Gap(1)),
		bloom.Fixed(1, bloom.Text(port).Truncate()),
	)).Edge(bloom.Top, bloom.Start, bloom.Text(" "+title+" ").Truncate()).
		HoverStyle(frame.BorderForeground(a.th.lineFocus))
}

func (a *app) overviewShown() bool {
	return !a.inDetail && a.w >= wideWidth && slices.ContainsFunc(a.labs, func(l config.Lab) bool { return l.ID == a.selected })
}
