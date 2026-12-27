package tui

import (
	"regexp"
	"strings"
	"unicode"

	"bloomfx.dev/bloom"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	maxLogLines = 10000
	// Dropping old lines rebuilds the buffer, so it happens in larger portions.
	logTrim = 2000
)

type lineKind int

const (
	lineOutput lineKind = iota
	lineStep
	lineCommand
	lineNote
	lineError
)

type logLine struct {
	kind   lineKind
	text   string
	prefix int // bytes of a leading "service | "
}

type logView struct {
	id     bloom.ID
	th     *theme
	lines  []logLine
	shown  []int // lines that pass the filter, in the order of buf
	buf    *bloom.Buffer
	pos    bloom.ViewportPos
	filter string
	match  *regexp.Regexp
}

func newLogView(th *theme) *logView {
	return &logView{id: bloom.NewID("log"), th: th, buf: bloom.NewBuffer(""), pos: bloom.ViewportEnd}
}

func clean(s string) string {
	s = ansi.Strip(strings.ToValidUTF8(s, "?"))
	s = strings.ReplaceAll(s, "\t", "    ")
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

func (v *logView) add(kind lineKind, text string) {
	var fresh []string
	for part := range strings.SplitSeq(strings.TrimRight(text, "\n"), "\n") {
		l := logLine{kind: kind, text: clean(part)}
		if kind == lineOutput {
			if i := strings.Index(l.text, " | "); i > 0 && i < 48 && !strings.Contains(strings.TrimRight(l.text[:i], " "), " ") {
				l.prefix = i + 3
			}
		}
		v.lines = append(v.lines, l)
		if v.passes(l) {
			v.shown = append(v.shown, len(v.lines)-1)
			fresh = append(fresh, v.th.logLine(l))
		}
	}
	if len(v.lines) > maxLogLines {
		v.lines = append([]logLine(nil), v.lines[logTrim:]...)
		v.rebuild(logTrim)
		return
	}
	v.buf.Append(fresh...)
}

func (v *logView) passes(l logLine) bool { return v.match == nil || v.match.MatchString(l.text) }

// rebuild fills the buffer again and keeps the line at the top in place.
// dropped is how many lines were removed at the front since.
func (v *logView) rebuild(dropped int) {
	top := -1
	if !v.pos.AtEnd() && v.pos.Line < len(v.shown) {
		top = v.shown[v.pos.Line] - dropped
	}
	v.shown = v.shown[:0]
	var lines []string
	at := 0
	for i, l := range v.lines {
		if v.passes(l) {
			if i < top {
				at++
			}
			v.shown = append(v.shown, i)
			lines = append(lines, v.th.logLine(l))
		}
	}
	v.buf.SetLines(lines...)
	if !v.pos.AtEnd() {
		v.pos = bloom.ViewportPos{Line: at}
	}
}

func (v *logView) setFilter(s string) {
	if s == v.filter {
		return
	}
	v.filter, v.match = s, nil
	if s != "" {
		v.match = regexp.MustCompile("(?i)" + regexp.QuoteMeta(s))
	}
	v.rebuild(0)
}

func (v *logView) setTheme(th *theme) {
	v.th = th
	v.rebuild(0)
}

func (v *logView) following() bool { return v.pos.AtEnd() }

// scroll needs the last frame: only that knows how the lines were wrapped.
func (v *logView) scroll(frame *bloom.Frame, rows int) {
	if view, ok := frame.Viewport(v.id); ok {
		v.pos = view.Down(rows)
		if view.TotalRows-view.Rows <= view.Row+rows {
			v.pos = bloom.ViewportEnd
		}
	}
}

func (v *logView) toggleFollow(frame *bloom.Frame) {
	view, ok := frame.Viewport(v.id)
	switch {
	case !v.following():
		v.pos = bloom.ViewportEnd
	case ok:
		v.pos = view.AtRow(view.Row)
	}
}

func (v *logView) text() string {
	var b strings.Builder
	for _, i := range v.shown {
		b.WriteString(v.lines[i].text + "\n")
	}
	return b.String()
}

func (v *logView) position(frame *bloom.Frame) string {
	if v.following() {
		return "following"
	}
	view, ok := frame.Viewport(v.id)
	if !ok {
		return ""
	}
	return itoa(int(view.Percent()*100)) + "%"
}

func (v *logView) node() bloom.Child {
	return bloom.Viewport(v.buf).ID(v.id).At(v.pos).Follow().Wrap(bloom.WrapWords).Selectable().
		Marks(bloom.MarkMatches(v.match, v.th.match)).
		OnScroll(func(pos bloom.ViewportPos) tea.Cmd { v.pos = pos; return nil })
}

var (
	timePattern  = regexp.MustCompile(`^\s*(?:\d{4}[-/]\d\d[-/]\d\d[T ])?\d\d:\d\d:\d\d(?:[.,]\d+)?(?:Z|[+-]\d\d:?\d\d)?`)
	levelPattern = regexp.MustCompile(`(?i)\b(?:(fatal|panic|error|err|failed|bug)|(warning|warn)|(info|notice)|(debug|trace))\b`)
)

// logLine is styled once when it arrives, not for every frame.
func (t *theme) logLine(l logLine) string {
	switch l.kind {
	case lineStep:
		return t.accent.Bold(true).Render(l.text)
	case lineCommand, lineNote:
		return t.faint.Render(l.text)
	case lineError:
		return t.bad.Render(l.text)
	}
	out, rest := "", l.text
	if l.prefix > 0 {
		out = t.service(strings.TrimSpace(rest[:l.prefix-3])).Render(rest[:l.prefix])
		rest = rest[l.prefix:]
	}
	if n := len(timePattern.FindString(rest)); n > 0 {
		out += t.faint.Render(rest[:n])
		rest = rest[n:]
	}
	m := levelPattern.FindStringSubmatchIndex(rest)
	if m == nil {
		return out + t.text.Render(rest)
	}
	style := t.faint
	for i, s := range []lipgloss.Style{t.bad.Bold(true), t.warn.Bold(true), t.accent} {
		if m[2*(i+1)] >= 0 {
			style = s
		}
	}
	return out + t.text.Render(rest[:m[0]]) + style.Render(rest[m[0]:m[1]]) + t.text.Render(rest[m[1]:])
}
