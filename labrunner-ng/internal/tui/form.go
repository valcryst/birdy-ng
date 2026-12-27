package tui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type fieldKind int

const (
	fieldText fieldKind = iota
	fieldArea
	fieldRadio
	fieldToggle
	fieldMulti
)

type option struct{ value, label string }

type field struct {
	kind        fieldKind
	label, help string
	visible     func() bool
	// path completes file names, dirs only folders.
	path, dirs bool

	input   textinput.Model
	area    textarea.Model
	options []option
	cursor  int
	on      bool
	// picked keeps the order of selection: Compose files are stacked in it.
	picked  []string
	ordered bool
}

func textField(label, value, help string) *field {
	f := &field{kind: fieldText, label: label, help: help, input: textinput.New()}
	f.input.Prompt = ""
	f.input.KeyMap.NextSuggestion.SetKeys("ctrl+n")
	f.input.KeyMap.PrevSuggestion.SetKeys("ctrl+p")
	f.input.KeyMap.AcceptSuggestion.SetKeys("right")
	f.input.SetValue(value)
	return f
}

func pathField(label, value, help string, dirs bool) *field {
	f := textField(label, value, help)
	f.path, f.dirs, f.input.ShowSuggestions = true, dirs, true
	f.suggest()
	return f
}

func areaField(label, value, help string, height int) *field {
	f := &field{kind: fieldArea, label: label, help: help, area: textarea.New()}
	f.area.Prompt, f.area.ShowLineNumbers = " ", false
	f.area.SetHeight(height)
	f.area.SetValue(value)
	return f
}

func radioField(label, value, help string, options ...option) *field {
	f := &field{kind: fieldRadio, label: label, help: help, options: options}
	f.cursor = max(slices.IndexFunc(options, func(o option) bool { return o.value == value }), 0)
	return f
}

func toggleField(label string, on bool, help string) *field {
	return &field{kind: fieldToggle, label: label, on: on, help: help}
}

func multiField(label string, picked []string, help string, options ...option) *field {
	return &field{kind: fieldMulti, label: label, picked: slices.Clone(picked), help: help, options: options}
}

func (f *field) when(visible func() bool) *field { f.visible = visible; return f }

func (f *field) shown() bool { return f.visible == nil || f.visible() }

func (f *field) value() string {
	switch f.kind {
	case fieldText:
		return strings.TrimSpace(f.input.Value())
	case fieldArea:
		return f.area.Value()
	case fieldRadio:
		return f.options[f.cursor].value
	case fieldToggle:
		if f.on {
			return "true"
		}
		return ""
	}
	return strings.Join(f.picked, "\n")
}

// words splits a list at spaces, commas and line breaks.
func (f *field) words() []string {
	return strings.FieldsFunc(f.value(), func(r rune) bool { return strings.ContainsRune(" ,;\t\r\n", r) })
}

func (f *field) lines() []string {
	var out []string
	for line := range strings.Lines(f.value()) {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

func (f *field) pick(value string) {
	if i := slices.Index(f.picked, value); i >= 0 {
		f.picked = slices.Delete(f.picked, i, i+1)
		return
	}
	f.picked = append(f.picked, value)
	if !f.ordered {
		position := func(v string) int {
			return slices.IndexFunc(f.options, func(o option) bool { return o.value == v })
		}
		slices.SortFunc(f.picked, func(a, b string) int { return position(a) - position(b) })
	}
}

func (f *field) suggest() {
	dir, base := filepath.Split(f.input.Value())
	real := dir
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(dir, "~/") {
		real = filepath.Join(home, dir[1:])
	}
	if real == "" {
		real = "."
	}
	var found []string
	if entries, err := os.ReadDir(real); err == nil && f.input.Value() != "" {
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, ".") && !strings.HasPrefix(base, ".") {
				continue
			}
			isDir := e.IsDir()
			if e.Type()&os.ModeSymlink != 0 {
				if info, err := os.Stat(filepath.Join(real, name)); err == nil {
					isDir = info.IsDir()
				}
			}
			if isDir {
				found = append(found, dir+name+"/")
			} else if !f.dirs {
				found = append(found, dir+name)
			}
		}
	}
	f.input.SetSuggestions(found)
}

func (f *field) focus() tea.Cmd {
	switch f.kind {
	case fieldText:
		return f.input.Focus()
	case fieldArea:
		return f.area.Focus()
	}
	return nil
}

func (f *field) blur() {
	f.input.Blur()
	f.area.Blur()
}

// after runs on the UI thread once a form has done its work.
type after func() tea.Cmd

// form edits values. submit collects them on the UI thread, the work it
// returns runs in the background so that slow disks do not freeze the screen.
type form struct {
	title, intro string
	fields       []*field
	submitLabel  string
	submit       func() (work func() (after, error), err error)

	first    int // field that gets the focus when the form opens
	focus    int // index into fields, len(fields) is the submit button
	started  bool
	original string
	discard  bool
	busy     bool
	err      string
	offset   int
}

// fieldError moves the focus to the field that has to be corrected.
type fieldError struct {
	field *field
	text  string
}

func (e fieldError) Error() string { return e.text }

type formDone struct {
	form  *form
	after after
	err   error
}

func (d *form) full() bool { return false }

func (d *form) state() string {
	var b strings.Builder
	for _, f := range d.fields {
		b.WriteString(f.value() + "\x00")
	}
	return b.String()
}

func (a *app) openForm(d *form) tea.Cmd {
	for _, f := range d.fields {
		a.styleField(f)
	}
	d.original, d.started = d.state(), true
	a.push(d)
	return d.setFocus(d.next(d.first-1, 1))
}

func (a *app) styleField(f *field) {
	switch f.kind {
	case fieldText:
		s := f.input.Styles()
		s.Focused = textinput.StyleState{Text: a.th.input, Placeholder: a.th.placeholder, Suggestion: a.th.placeholder, Prompt: a.th.input}
		s.Blurred = s.Focused
		f.input.SetStyles(s)
	case fieldArea:
		s := f.area.Styles()
		in := a.th.input
		s.Focused = textarea.StyleState{Base: in, Text: in, LineNumber: in, CursorLineNumber: in, CursorLine: in,
			EndOfBuffer: in, Placeholder: a.th.placeholder, Prompt: in, Selection: a.th.match}
		s.Blurred = s.Focused
		f.area.SetStyles(s)
	}
}

func (d *form) next(from, step int) int {
	for i := from + step; i >= 0 && i < len(d.fields); i += step {
		if d.fields[i].shown() {
			return i
		}
	}
	if step > 0 {
		return len(d.fields)
	}
	return from
}

func (d *form) setFocus(i int) tea.Cmd {
	for _, f := range d.fields {
		f.blur()
	}
	d.focus = i
	if i < len(d.fields) {
		return d.fields[i].focus()
	}
	return nil
}

func (d *form) send() tea.Cmd {
	if d.busy {
		return nil
	}
	d.err = ""
	work, err := d.submit()
	if err != nil {
		d.err = err.Error()
		var wrong fieldError
		if errors.As(err, &wrong) {
			return d.setFocus(slices.Index(d.fields, wrong.field))
		}
		return nil
	}
	d.busy = true
	return func() tea.Msg {
		then, err := work()
		return formDone{d, then, err}
	}
}

func (a *app) formDone(msg formDone) tea.Cmd {
	msg.form.busy = false
	if msg.err != nil {
		msg.form.err = msg.err.Error()
		return nil
	}
	a.close(msg.form)
	if msg.after != nil {
		return msg.after()
	}
	return nil
}

func (d *form) cancel(a *app) {
	if d.state() == d.original || d.discard {
		a.close(d)
		return
	}
	d.discard = true
}

func (d *form) update(a *app, msg tea.Msg) tea.Cmd {
	if d.busy {
		return nil
	}
	var f *field
	if d.focus < len(d.fields) {
		f = d.fields[d.focus]
	}
	key, isKey := msg.(tea.KeyPressMsg)
	if wheel, ok := msg.(tea.MouseWheelMsg); ok {
		step := 1
		if wheelDelta(wheel) < 0 {
			step = -1
		}
		return d.setFocus(d.next(d.focus, step))
	}
	if isKey {
		s := key.String()
		if s != "esc" {
			d.discard = false
		}
		switch s {
		case "esc":
			d.cancel(a)
			return nil
		case "ctrl+s":
			return d.send()
		case "tab":
			if f == nil {
				return d.setFocus(d.next(-1, 1))
			}
			return d.setFocus(d.next(d.focus, 1))
		case "shift+tab":
			if prev := d.next(d.focus, -1); prev != d.focus {
				return d.setFocus(prev)
			}
			return d.setFocus(len(d.fields))
		}
		if f == nil {
			switch s {
			case "enter", "space":
				return d.send()
			case "up":
				return d.setFocus(d.next(d.focus, -1))
			}
			return nil
		}
		if handled, cmd := d.key(f, s); handled {
			return cmd
		}
	}
	if f == nil {
		return nil
	}
	var cmd tea.Cmd
	switch f.kind {
	case fieldText:
		// Accepting in the middle of the text would append to its end.
		f.input.KeyMap.AcceptSuggestion.SetEnabled(f.input.Position() == len([]rune(f.input.Value())))
		before := f.input.Value()
		f.input, cmd = f.input.Update(msg)
		if f.path && f.input.Value() != before {
			f.suggest()
		}
	case fieldArea:
		f.area, cmd = f.area.Update(msg)
	}
	return cmd
}

func (d *form) key(f *field, s string) (bool, tea.Cmd) {
	next := func() (bool, tea.Cmd) { return true, d.setFocus(d.next(d.focus, 1)) }
	prev := func() (bool, tea.Cmd) { return true, d.setFocus(d.next(d.focus, -1)) }
	switch f.kind {
	case fieldArea:
		switch {
		case s == "up" && f.area.Line() == 0:
			return prev()
		case s == "down" && f.area.Line() == f.area.LineCount()-1:
			return next()
		}
		return false, nil
	case fieldMulti:
		switch s {
		case "up":
			if f.cursor > 0 {
				f.cursor--
				return true, nil
			}
		case "down":
			if f.cursor < len(f.options)-1 {
				f.cursor++
				return true, nil
			}
		case "space":
			if len(f.options) > 0 {
				f.pick(f.options[f.cursor].value)
			}
			return true, nil
		}
	case fieldRadio:
		switch s {
		case "left":
			f.cursor = (f.cursor + len(f.options) - 1) % len(f.options)
			return true, nil
		case "right", "space":
			f.cursor = (f.cursor + 1) % len(f.options)
			return true, nil
		}
	case fieldToggle:
		switch s {
		case "space", "left", "right":
			f.on = !f.on
			return true, nil
		}
	}
	switch s {
	case "up":
		return prev()
	case "down", "enter":
		return next()
	}
	return false, nil
}

const formLabelWidth = 16

func (d *form) view(a *app, w, h int) (string, []zone) {
	w = min(w-4, 92)
	inner := w - 4
	control := inner - formLabelWidth - 2
	var lines []string
	var zones []zone
	focusFrom, focusTo := 0, 0
	if d.intro != "" {
		for _, l := range wrap(d.intro, inner) {
			lines = append(lines, a.th.muted.Render(l))
		}
		lines = append(lines, "")
	}
	for i, f := range d.fields {
		if !f.shown() {
			continue
		}
		focused := i == d.focus
		label := "  " + a.th.muted.Render(f.label)
		if focused {
			label = a.th.accent.Bold(true).Render("› " + f.label)
			focusFrom = len(lines)
		}
		rows, clicks := d.control(a, f, control, focused)
		top := len(lines)
		for n, row := range rows {
			if n > 0 {
				label = ""
			}
			lines = append(lines, fit(label, formLabelWidth+2)+row)
		}
		zones = append(zones, zone{y: top, w: inner, h: len(rows), click: func() tea.Cmd { return d.setFocus(i) }})
		for _, z := range clicks {
			z.x, z.y = z.x+formLabelWidth+2, z.y+top
			click := z.click
			z.click = func() tea.Cmd { cmd := d.setFocus(i); click(); return cmd }
			zones = append(zones, z)
		}
		if focused {
			if f.help != "" {
				for _, l := range wrap(f.help, control) {
					lines = append(lines, strings.Repeat(" ", formLabelWidth+2)+a.th.faint.Render(l))
				}
			}
			focusTo = len(lines)
		}
		lines = append(lines, "")
	}
	if d.focus == len(d.fields) {
		focusFrom, focusTo = len(lines)-1, len(lines)
	}

	var foot []string
	switch {
	case d.busy:
		foot = append(foot, a.th.accent.Render(a.spin()+" Working…"))
	case d.discard:
		foot = append(foot, a.th.warn.Render("Unsaved changes. Press esc again to discard them."))
	case d.err != "":
		for _, line := range strings.Split(d.err, "\n") {
			for _, l := range wrap(line, inner) {
				foot = append(foot, a.th.bad.Render(l))
			}
		}
		foot = foot[:min(len(foot), max(h/3, 1))]
	}
	active := -1
	if d.focus == len(d.fields) {
		active = 0
	}
	label := d.submitLabel
	if label == "" {
		label = "Save"
	}
	row, buttons := a.buttons([]string{label, "Cancel"}, active, false, func(i int) tea.Cmd {
		if i == 0 {
			return d.send()
		}
		d.cancel(a)
		return nil
	})
	foot = append(foot, spread(row, a.th.faint.Render("ctrl+s save · esc cancel"), inner))

	visible := min(len(lines), max(h-4-len(foot), 1))
	if focusTo-d.offset > visible {
		d.offset = focusTo - visible
	}
	d.offset = min(d.offset, focusFrom, len(lines)-visible)
	d.offset = max(d.offset, 0)

	var out []zone
	for _, z := range zones {
		z.y -= d.offset
		if z.y >= 0 && z.y < visible {
			z.x, z.y = z.x+2, z.y+1
			out = append(out, z)
		}
	}
	for _, z := range buttons {
		z.x, z.y = z.x+2, visible+len(foot)
		out = append(out, z)
	}
	shown := append(slices.Clone(lines[d.offset:d.offset+visible]), foot...)
	return a.th.pane(d.title, shown, w, len(shown)+2, true), out
}

func (d *form) control(a *app, f *field, w int, focused bool) ([]string, []zone) {
	mark := func(on bool, yes, no string) string {
		if on {
			return a.th.accent.Render(yes)
		}
		return a.th.faint.Render(no)
	}
	switch f.kind {
	case fieldText:
		f.input.SetWidth(w - 2)
		return []string{fit(a.th.input.Render(" ")+f.input.View(), w)}, nil
	case fieldArea:
		f.area.SetWidth(w)
		return strings.Split(f.area.View(), "\n"), nil
	case fieldToggle:
		text := "no"
		if f.on {
			text = "yes"
		}
		return []string{mark(f.on, "[x] ", "[ ] ") + a.th.text.Render(text)},
			[]zone{{w: 8, h: 1, click: func() tea.Cmd { f.on = !f.on; return nil }}}
	case fieldRadio:
		rows, zones, x := []string{""}, []zone(nil), 0
		for i, o := range f.options {
			ow := ansi.StringWidth(o.label) + 2
			if x > 0 && x+ow > w {
				rows, x = append(rows, ""), 0
			}
			style := a.th.muted
			if i == f.cursor {
				style = a.th.text
				if focused {
					style = a.th.selected
				}
			}
			rows[len(rows)-1] += mark(i == f.cursor, "● ", "○ ") + style.Render(o.label) + "   "
			zones = append(zones, zone{x: x, y: len(rows) - 1, w: ow, h: 1, click: func() tea.Cmd { f.cursor = i; return nil }})
			x += ow + 3
		}
		return rows, zones
	}
	if len(f.options) == 0 {
		return []string{a.th.faint.Render("nothing to choose from")}, nil
	}
	const most = 8
	first := 0
	if len(f.options) > most {
		first = min(max(f.cursor-most/2, 0), len(f.options)-most)
	}
	var rows []string
	var zones []zone
	for i := first; i < min(first+most, len(f.options)); i++ {
		o := f.options[i]
		n := slices.Index(f.picked, o.value)
		box := "[x] "
		if f.ordered && n >= 0 {
			box = "[" + itoa(n+1) + "] "
		}
		style := a.th.text
		if focused && i == f.cursor {
			style = a.th.selected
		}
		zones = append(zones, zone{y: len(rows), w: w, h: 1, click: func() tea.Cmd { f.cursor = i; f.pick(o.value); return nil }})
		rows = append(rows, mark(n >= 0, box, "[ ] ")+style.Render(o.label))
	}
	if hidden := len(f.options) - len(rows); hidden > 0 {
		rows = append(rows, a.th.faint.Render(itoa(hidden)+" more, scroll with ↑↓"))
	}
	return rows, zones
}
