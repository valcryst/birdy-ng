package tui

import (
	"image"
	"slices"
	"strings"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/anim"
	"bloomfx.dev/bloom/fx"
	"bloomfx.dev/bloom/on"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// zone is a clickable area. Dialogs return them relative to their own origin.
type zone struct {
	x, y, w, h int
	click      func() tea.Cmd
	hover      func()
}

func (z zone) contains(x, y int) bool { return x >= z.x && x < z.x+z.w && y >= z.y && y < z.y+z.h }

type dialog interface {
	update(a *app, msg tea.Msg) tea.Cmd
	view(a *app, w, h int) (string, []zone)
	// full dialogs replace the main screen instead of floating above it.
	full() bool
}

// opened is a dialog on screen. Its ID lets bloom notice that it came or went.
type opened struct {
	dialog
	id bloom.ID
}

func (a *app) push(d dialog) { a.dialogs = append(a.dialogs, opened{d, bloom.NewID("dialog")}) }

func (a *app) close(d dialog) {
	a.dialogs = slices.DeleteFunc(a.dialogs, func(o opened) bool { return o.dialog == d })
}

func (a *app) top() dialog {
	if len(a.dialogs) == 0 {
		return nil
	}
	return a.dialogs[len(a.dialogs)-1].dialog
}

func (a *app) dialogLayer(d opened) bloom.LayerNode {
	content, zones := d.view(a, a.w, a.h)
	in := []anim.Option{anim.Duration(220 * time.Millisecond), anim.Ease(anim.OutCubic)}
	out := []anim.Option{anim.Duration(120 * time.Millisecond)}
	child := clickable(content, zones)
	if !d.full() {
		child = bloom.Box(lipgloss.NewStyle().Background(a.th.background), child)
	}
	layer := bloom.Layer(child).ID(d.id).Modal()
	if d.full() {
		return layer.Size(a.w, a.h).Enter(in, fx.Fade{}).Exit(out, fx.Fade{})
	}
	from := fx.Middle
	if m, ok := d.dialog.(*menu); ok {
		layer = layer.On(on.ClickOutside(func() tea.Cmd { a.close(m); return nil }))
		if m.at != nil {
			from = fx.At(*m.at)
			x := min(m.at.X+1, a.w-lipgloss.Width(content))
			y := min(m.at.Y+1, a.h-lipgloss.Height(content))
			layer = layer.Anchor(bloom.Start, bloom.Start).Offset(max(x, 0), max(y, 0))
		}
	}
	return layer.Shadow(2, 1, fx.Dim{Amount: 0.6}).
		Backdrop(fx.Desaturate{Amount: 0.7}, fx.Dim{Amount: 0.5}).
		Enter(in, fx.Iris{From: from}).Exit(out, fx.Fade{})
}

// clickable places text with zones into the layout.
func clickable(content string, zones []zone) bloom.Child {
	find := func(e on.Event) *zone {
		// Later zones lie on top of earlier ones.
		for i := len(zones) - 1; i >= 0; i-- {
			if zones[i].contains(e.X, e.Y) {
				return &zones[i]
			}
		}
		return nil
	}
	return bloom.Text(content).NoWrap().On(
		on.ClickAt(func(e on.Event) tea.Cmd {
			if z := find(e); z != nil {
				return z.click()
			}
			return nil
		}),
		on.Mouse(func(e on.Event) tea.Cmd {
			if _, moved := e.Msg.(tea.MouseMotionMsg); !moved {
				return nil
			}
			if z := find(e); z != nil && z.hover != nil {
				z.hover()
			}
			return nil
		}),
		// Terminals only report motion without a button if someone asks for it.
		on.Hover(func(bool) tea.Cmd { return nil }),
	)
}

type choice struct {
	label  string
	danger bool
	run    func() tea.Cmd
}

// message shows text with buttons underneath. Escape picks nothing.
type message struct {
	title   string
	body    string
	bad     bool
	choices []choice
	cursor  int
	offset  int
	overrun int
}

func (a *app) showError(title string, err error) {
	a.push(&message{title: title, body: err.Error(), bad: true, choices: []choice{{label: "Close"}}})
}

// confirm starts on Cancel if the action destroys something.
func (a *app) confirm(title, body, yes string, danger bool, run func() tea.Cmd) {
	d := &message{title: title, body: body, bad: danger, choices: []choice{{label: yes, danger: danger, run: run}, {label: "Cancel"}}}
	if danger {
		d.cursor = 1
	}
	a.push(d)
}

func (d *message) full() bool { return false }

func (d *message) pick(a *app, i int) tea.Cmd {
	a.close(d)
	if run := d.choices[i].run; run != nil {
		return run()
	}
	return nil
}

func (d *message) update(a *app, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.MouseWheelMsg:
		d.move(wheelDelta(msg))
	case tea.KeyPressMsg:
		switch msg.String() {
		case "esc", "q", "n":
			a.close(d)
		case "enter", "space":
			return d.pick(a, d.cursor)
		case "y":
			if len(d.choices) > 1 {
				return d.pick(a, 0)
			}
		case "left", "shift+tab", "h":
			d.cursor = (d.cursor + len(d.choices) - 1) % len(d.choices)
		case "right", "tab", "l":
			d.cursor = (d.cursor + 1) % len(d.choices)
		case "up", "k":
			d.move(-1)
		case "down", "j":
			d.move(1)
		case "pgup":
			d.move(-10)
		case "pgdown":
			d.move(10)
		}
	}
	return nil
}

func (d *message) move(n int) { d.offset = min(max(d.offset+n, 0), d.overrun) }

func (d *message) view(a *app, w, h int) (string, []zone) {
	w = min(w-4, 90)
	var body []string
	for _, line := range strings.Split(strings.TrimSpace(d.body), "\n") {
		body = append(body, wrap(strings.ReplaceAll(ansi.Strip(line), "\t", "    "), w-4)...)
	}
	visible := min(len(body), max(h-8, 1))
	d.overrun = len(body) - visible
	d.move(0)
	lines := []string{""}
	for _, l := range body[d.offset : d.offset+visible] {
		lines = append(lines, a.th.text.Render(l))
	}
	more := ""
	if d.overrun > 0 {
		more = a.th.faint.Render("↑↓ scroll, " + itoa(d.overrun-d.offset) + " more lines")
	}
	lines = append(lines, more)
	labels := make([]string, len(d.choices))
	for i, c := range d.choices {
		labels[i] = c.label
	}
	row, zones := a.buttons(labels, d.cursor, d.choices[d.cursor].danger, func(i int) tea.Cmd { return d.pick(a, i) })
	lines = append(lines, row)
	for i := range zones {
		zones[i].x += 2
		zones[i].y = len(lines)
	}
	title := d.title
	if d.bad {
		title = "▲ " + title
	}
	return a.th.pane(title, lines, w, len(lines)+2, true), zones
}

func (a *app) buttons(labels []string, active int, danger bool, click func(int) tea.Cmd) (string, []zone) {
	var parts []string
	var zones []zone
	x := 0
	for i, label := range labels {
		style := a.th.button
		if i == active {
			style = a.th.buttonOn
			if danger {
				style = a.th.buttonDanger
			}
			label = "› " + label
		}
		s := style.Render(label)
		sw := ansi.StringWidth(s)
		parts = append(parts, s)
		zones = append(zones, zone{x: x, w: sw, h: 1, click: func() tea.Cmd { return click(i) }})
		x += sw + 2
	}
	return strings.Join(parts, "  "), zones
}

type menuItem struct {
	key, label, desc string
	danger           bool
	run              func() tea.Cmd
}

// menu runs items by cursor or directly by their key.
type menu struct {
	title  string
	items  []menuItem
	cursor int
	offset int
	at     *image.Point // where it was opened with the mouse
}

func (d *menu) full() bool { return false }

func (d *menu) pick(a *app, i int) tea.Cmd {
	a.close(d)
	return d.items[i].run()
}

func (d *menu) update(a *app, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.MouseWheelMsg:
		d.move(wheelDelta(msg))
	case tea.KeyPressMsg:
		s := msg.String()
		for i, item := range d.items {
			if item.key != "" && item.key == s {
				return d.pick(a, i)
			}
		}
		switch s {
		case "esc", "q":
			a.close(d)
		case "enter", "space":
			return d.pick(a, d.cursor)
		case "up", "k", "shift+tab":
			d.move(-1)
		case "down", "j", "tab":
			d.move(1)
		case "home":
			d.cursor = 0
		case "end":
			d.cursor = len(d.items) - 1
		}
	}
	return nil
}

func (d *menu) move(n int) { d.cursor = min(max(d.cursor+n, 0), len(d.items)-1) }

func (d *menu) view(a *app, w, h int) (string, []zone) {
	keyW, labelW, descW := 0, 0, 0
	for _, item := range d.items {
		keyW, labelW, descW = max(keyW, len(item.key)), max(labelW, ansi.StringWidth(item.label)), max(descW, ansi.StringWidth(item.desc))
	}
	w = min(w-4, 78, max(keyW+labelW+descW+9, ansi.StringWidth(d.title)+8))
	labelW = min(labelW, w/2)
	visible := min(len(d.items), max(h-6, 1))
	d.offset = scrollTo(d.offset, d.cursor, visible)
	var lines []string
	var zones []zone
	for i := d.offset; i < d.offset+visible; i++ {
		item := d.items[i]
		text := fit(item.key, keyW) + "  " + fit(item.label, labelW) + "  " + item.desc
		switch {
		case i == d.cursor:
			text = a.th.accent.Render("▌") + a.th.selected.Render(fit(text, w-5))
		case item.danger:
			text = " " + a.th.faint.Render(fit(item.key, keyW)) + "  " + a.th.bad.Render(fit(item.label, labelW)) + "  " + a.th.muted.Render(item.desc)
		default:
			text = " " + a.th.accent.Render(fit(item.key, keyW)) + "  " + a.th.text.Render(fit(item.label, labelW)) + "  " + a.th.muted.Render(item.desc)
		}
		lines = append(lines, text)
		zones = append(zones, zone{x: 1, y: len(lines), w: w - 2, h: 1, click: func() tea.Cmd { return d.pick(a, i) }, hover: func() { d.cursor = i }})
	}
	return a.th.pane(d.title, lines, w, len(lines)+2, true), zones
}

// scrollTo returns the smallest change of offset that shows the cursor.
func scrollTo(offset, cursor, visible int) int {
	if cursor < offset {
		return cursor
	}
	return max(offset, cursor-visible+1)
}

func wheelDelta(msg tea.MouseWheelMsg) int {
	switch msg.Button {
	case tea.MouseWheelUp:
		return -3
	case tea.MouseWheelDown:
		return 3
	}
	return 0
}
