package tui

import (
	"slices"
	"strings"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/on"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/config"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/engine"
)

const (
	cardHeight = 4
	// Below this height the cards need all the room.
	roomyHeight = 18
	minFeed     = 3
)

var labGroups = []string{"Running", "Stopped", "Unknown"}

func (a *app) labGroup(lab config.Lab) int {
	switch st := a.status[lab.ID]; {
	case st == nil || st.State == engine.StateUnknown:
		return 2
	case st.Running > 0:
		return 0
	}
	return 1
}

func (a *app) ordered() []config.Lab {
	labs := slices.Clone(a.labs)
	slices.SortStableFunc(labs, func(x, y config.Lab) int { return a.labGroup(x) - a.labGroup(y) })
	return labs
}

func (a *app) labColumn(w, h int) bloom.Child {
	labs := a.ordered()
	roomy := h >= roomyHeight
	at := slices.IndexFunc(labs, func(l config.Lab) bool { return l.ID == a.selected })

	var items []func(w int) bloom.Child
	keep, group, need := 0, -1, 0
	for i, lab := range labs {
		if g := a.labGroup(lab); g != group && roomy {
			group = g
			n := 0
			for _, l := range labs {
				if a.labGroup(l) == g {
					n++
				}
			}
			text := " " + a.th.muted.Render(labGroups[g]) + " " + a.th.faint.Render(itoa(n))
			items = append(items, func(int) bloom.Child { return bloom.Text(text) })
			need++
		}
		if i == at {
			keep = len(items)
		}
		items = append(items, func(w int) bloom.Child { return a.labCard(lab, w) })
		need += cardHeight
	}

	title := a.th.muted
	if !a.inDetail {
		title = a.th.accent.Bold(true)
	}
	count := ""
	if len(labs) > 0 {
		count = itoa(at+1) + " of " + itoa(len(labs))
	}
	add := func() tea.Cmd { a.push(a.addMenu()); return nil }
	head := []bloom.Child{bloom.Text(" Labs").Style(title), bloom.Space(), bloom.Text(count).Style(a.th.faint)}
	if !roomy {
		head = append(head, bloom.Text(" + ").Style(a.th.tool).HoverStyle(a.th.toolHover).Tooltip("Add a lab  a").On(on.Click(add)))
	}
	rows := []bloom.Child{bloom.Fixed(1, bloom.Row(head...).Gap(1))}

	room := h - 1
	if roomy {
		room--
	}
	switch {
	case len(labs) == 0:
		need = 3
		rows = append(rows, bloom.Fixed(need, bloom.Text("\n "+a.th.text.Render("No labs yet, press a to add one"))))
	default:
		cardW := w
		scrolls := need > room
		if scrolls {
			cardW--
		}
		var list bloom.Child = bloom.List(len(items), func(i int) bloom.Child { return items[i](cardW) }).ID(labListID).Keep(keep).
			On(on.Scroll(func(_, dy int) tea.Cmd { a.moveLab(dy); return nil }))
		if scrolls {
			list = bloom.Row(bloom.Fill(list), bloom.Fixed(1, a.scrollbar(labListID)))
		}
		rows = append(rows, bloom.Fixed(min(need, room), list))
	}
	if rest := room - need; roomy && rest >= minFeed+2 {
		rows = append(rows, bloom.Fill(a.feed(w, rest-2)))
	} else {
		rows = append(rows, bloom.Space())
	}
	if roomy {
		quick := func(text, tip string, run func() tea.Cmd) bloom.Child {
			return bloom.Text(" " + text + " ").NoWrap().Style(a.th.tool).HoverStyle(a.th.toolHover).Tooltip(tip).On(on.Click(run))
		}
		rows = append(rows, bloom.Fixed(1, bloom.Row(
			quick("+ Add", "Add a lab  a", add),
			quick("↧ Import", "Take over labs from an old labrunner.yml", func() tea.Cmd { return a.openForm(a.importForm()) }),
			quick("◆ Birdy-ng", "Choose where Birdy-ng comes from  B", func() tea.Cmd { return a.openForm(a.birdyForm("", nil)) }),
		).Gap(1)))
	}
	return bloom.Column(rows...)
}

func (a *app) labCard(lab config.Lab, w int) bloom.Child {
	inner := w - 4
	st, j := a.status[lab.ID], a.jobs[lab.ID]
	state, side, count := a.th.muted.Render("checking…"), "", ""
	below := a.th.faint.Render(lab.ID + " · " + engineText(lab))
	if st != nil {
		state = a.th.state(st.State) + " " + a.th.text.Render(string(st.State))
		if up := labUptime(st.Status); up != "" {
			side = a.th.muted.Render("up " + up)
			if u, ok := a.live[lab.ID].total(); ok {
				usage := cpuText(u.CPU) + " · " + memoryText(u.Memory) + " · "
				if ansi.StringWidth(state)+ansi.StringWidth(usage+"up "+up) < inner {
					side = a.th.muted.Render(usage + "up " + up)
				}
			}
		}
		if st.Total > 0 {
			count = itoa(st.Running) + "/" + itoa(st.Total)
			below = spread(a.dots(st.Containers, inner-10), a.th.meter(st.Status, 8), inner)
		}
	}
	switch {
	case j == nil:
	case j.running:
		state = a.th.accent.Render(a.spin() + " " + j.summary())
		side = a.th.muted.Render(duration(time.Since(j.started)))
		below = a.th.progress(j.progress(), inner)
		if j.progress() == 0 {
			below = a.th.scan(a.fx.phase(1200*time.Millisecond), inner)
		}
	case j.err != nil && !j.cancelled:
		side = a.th.bad.Render("✗ " + j.summary())
	}

	name, frame := a.th.text, a.border(false)
	if lab.ID == a.selected {
		// The same mark as for the selected router on the map.
		name, frame = a.th.title, frame.Border(lipgloss.ThickBorder()).BorderForeground(a.th.muted.GetForeground())
		if !a.inDetail {
			frame = frame.BorderForeground(a.th.lineFocus)
		}
	}
	pick := func() { a.inDetail = false; a.selectLab(lab.ID) }
	box := bloom.Box(frame, bloom.Text(spread(state, side, inner)+"\n"+fit(below, inner)).NoWrap()).
		Edge(bloom.Top, bloom.Start, bloom.Text(" "+lab.Label+" ").Style(name).Truncate()).
		HoverStyle(frame.Background(a.th.hover.GetBackground()).BorderBackground(a.th.hover.GetBackground()))
	if count != "" {
		box = box.Edge(bloom.Top, bloom.End, bloom.Text(" "+count+" ").Style(a.th.muted))
	}
	return box.On(
		on.Click(func() tea.Cmd { pick(); return nil }),
		on.DoubleClick(func() tea.Cmd { a.inDetail = true; return nil }),
		on.RightClickAt(func(e on.Event) tea.Cmd { pick(); a.labMenu(lab, &e.Screen); return nil }),
	)
}

// dots shows every container by its state, in at most w cells.
func (a *app) dots(containers []engine.Container, w int) string {
	more := ""
	if n := len(containers); n > w {
		shown := max(w-len(itoa(n))-1, 0)
		more = a.th.faint.Render("+" + itoa(n-shown))
		containers = containers[:shown]
	}
	var b strings.Builder
	for _, c := range containers {
		b.WriteString(a.th.container(c))
	}
	return b.String() + more
}
