package tui

import (
	"hash/fnv"
	"image/color"
	"strings"
	"time"

	"bloomfx.dev/bloom"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/engine"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/topology"
)

type theme struct {
	text, muted, faint, accent, ok, warn, bad lipgloss.Style

	title, badge       lipgloss.Style
	selected, inactive lipgloss.Style
	input, placeholder lipgloss.Style
	button, buttonOn   lipgloss.Style
	buttonDanger       lipgloss.Style
	match              lipgloss.Style

	hover, tool, toolHover lipgloss.Style
	toolDanger             lipgloss.Style

	line, lineFocus color.Color
	accentColor     color.Color
	badColor        color.Color
	background      color.Color
	brand           []color.Color
	links           map[string]color.Color
	services        []lipgloss.Style
}

// newTheme suits the given terminal background, nil if it is unknown.
func newTheme(dark bool, background color.Color) *theme {
	pick := lipgloss.LightDark(dark)
	c := func(light, dark string) color.Color { return pick(lipgloss.Color(light), lipgloss.Color(dark)) }
	fg := func(light, dark string) lipgloss.Style { return lipgloss.NewStyle().Foreground(c(light, dark)) }

	accent, bad := c("#0F766E", "#2DD4BF"), c("#B91C1C", "#F87171")
	onAccent, surface := c("#FFFFFF", "#042F2E"), c("#E4E9EE", "#263140")
	text := c("#1B2430", "#DCE3EA")
	t := &theme{
		text:   lipgloss.NewStyle().Foreground(text),
		muted:  fg("#566270", "#93A1B0"),
		faint:  fg("#8793A0", "#66758A"),
		accent: lipgloss.NewStyle().Foreground(accent),
		ok:     fg("#15803D", "#4ADE80"),
		warn:   fg("#A15C07", "#FBBF24"),
		bad:    lipgloss.NewStyle().Foreground(bad),

		line:      c("#B8C2CC", "#3B4859"),
		lineFocus: accent,

		accentColor: accent,
		badColor:    bad,
		background:  c("#FFFFFF", "#0B1017"),
		brand:       []color.Color{accent, c("#4F46E5", "#818CF8"), c("#BE185D", "#F472B6")},
		links: map[string]color.Color{
			topology.LinkTransit: accent,
			topology.LinkPeer:    c("#BE185D", "#F472B6"),
			topology.LinkIX:      c("#4F46E5", "#818CF8"),
			topology.LinkIBGP:    c("#A15C07", "#FBBF24"),
		},
	}
	if background != nil {
		t.background = background
	}
	hover := c("#EEF2F5", "#1A222D")
	t.hover = lipgloss.NewStyle().Background(hover)
	t.tool = lipgloss.NewStyle().Foreground(text).Background(surface)
	t.toolHover = lipgloss.NewStyle().Foreground(onAccent).Background(accent).Bold(true)
	t.title = t.text.Bold(true)
	t.badge = lipgloss.NewStyle().Foreground(onAccent).Background(accent).Bold(true).Padding(0, 1)
	t.selected = lipgloss.NewStyle().Foreground(text).Background(surface).Bold(true)
	t.inactive = t.text.Bold(true)
	t.input = lipgloss.NewStyle().Foreground(text).Background(surface)
	t.placeholder = t.faint.Background(surface)
	t.button = lipgloss.NewStyle().Foreground(text).Background(surface).Padding(0, 2)
	t.buttonOn = t.badge.Padding(0, 2)
	t.buttonDanger = t.buttonOn.Background(bad).Foreground(c("#FFFFFF", "#2A0A0A"))
	t.toolDanger = t.toolHover.Background(bad).Foreground(c("#FFFFFF", "#2A0A0A"))
	t.match = lipgloss.NewStyle().Foreground(c("#1B2430", "#1B2430")).Background(c("#FDE68A", "#FBBF24"))
	for _, p := range [][2]string{
		{"#0369A1", "#38BDF8"}, {"#7E22CE", "#C084FC"}, {"#15803D", "#86EFAC"}, {"#B45309", "#FCD34D"},
		{"#BE185D", "#F9A8D4"}, {"#0F766E", "#5EEAD4"}, {"#C2410C", "#FDBA74"}, {"#4338CA", "#A5B4FC"},
	} {
		t.services = append(t.services, fg(p[0], p[1]))
	}
	return t
}

func (t *theme) tooltips() bloom.Tooltips {
	return bloom.Tooltips{Style: t.input.Padding(0, 1), Delay: 400 * time.Millisecond}
}

func (t *theme) service(name string) lipgloss.Style {
	h := fnv.New32a()
	h.Write([]byte(name))
	return t.services[h.Sum32()%uint32(len(t.services))]
}

// Every state has its own shape, so it stays readable without colors.
func (t *theme) state(s engine.State) string {
	switch s {
	case engine.StateRunning:
		return t.ok.Render("●")
	case engine.StatePartial:
		return t.warn.Render("◐")
	case engine.StateUnhealthy:
		return t.bad.Render("▲")
	case engine.StateStopped:
		return t.faint.Render("○")
	}
	return t.warn.Render("?")
}

func (t *theme) container(c engine.Container) string {
	switch {
	case c.Health == "unhealthy":
		return t.bad.Render("▲")
	case c.Health == "starting" || c.State == "restarting" || c.State == "paused":
		return t.warn.Render("◐")
	case c.State == "running":
		return t.ok.Render("●")
	case strings.HasPrefix(c.Status, "Exited (0)"), c.State == "created":
		return t.faint.Render("○")
	}
	return t.bad.Render("✗")
}

func (t *theme) gradient(s string) string {
	runes := []rune(s)
	var b strings.Builder
	for i, c := range lipgloss.Blend1D(len(runes), t.brand...) {
		b.WriteString(lipgloss.NewStyle().Foreground(c).Bold(true).Render(string(runes[i])))
	}
	return b.String()
}

// fit makes s exactly w cells wide.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(s, w, "…")
	if pad := w - ansi.StringWidth(s); pad > 0 {
		s += strings.Repeat(" ", pad)
	}
	return s
}

// spread puts left and right at the ends of a line and shortens left first.
func spread(left, right string, w int) string {
	rw := ansi.StringWidth(right)
	if rw == 0 || rw+1 >= w {
		return fit(left, w)
	}
	return fit(left, w-rw-1) + " " + right
}

func wrap(s string, w int) []string {
	return strings.Split(ansi.Wrap(s, max(w, 1), ""), "\n")
}

// pane draws a titled frame of exactly w by h cells.
func (t *theme) pane(title string, lines []string, w, h int, focused bool) string {
	line, name := t.line, t.muted
	if focused {
		line, name = t.lineFocus, t.accent.Bold(true)
	}
	edge := lipgloss.NewStyle().Foreground(line)
	title = ansi.Truncate(title, max(w-6, 0), "…")
	var b strings.Builder
	b.WriteString(edge.Render("╭─ ") + name.Render(title) + edge.Render(" "+strings.Repeat("─", max(w-5-ansi.StringWidth(title), 0))+"╮"))
	for i := range h - 2 {
		content := ""
		if i < len(lines) {
			content = lines[i]
		}
		b.WriteString("\n" + edge.Render("│") + " " + fit(content, w-4) + " " + edge.Render("│"))
	}
	b.WriteString("\n" + edge.Render("╰"+strings.Repeat("─", max(w-2, 0))+"╯"))
	return b.String()
}

func (t *theme) meter(st engine.Status, w int) string {
	if st.Total == 0 {
		return ""
	}
	style := map[engine.State]lipgloss.Style{engine.StateRunning: t.ok, engine.StatePartial: t.warn, engine.StateUnhealthy: t.bad}[st.State]
	n := st.Running * w / st.Total
	if st.Running > 0 {
		n = max(n, 1)
	}
	return style.Render(strings.Repeat("▰", n)) + t.faint.Render(strings.Repeat("▱", w-n))
}

func (t *theme) progress(share float64, w int) string {
	n := int(share * float64(w))
	var b strings.Builder
	for i, c := range lipgloss.Blend1D(w, t.brand...) {
		if i >= n {
			b.WriteString(t.faint.Render(strings.Repeat("─", w-n)))
			break
		}
		b.WriteString(lipgloss.NewStyle().Foreground(c).Render("━"))
	}
	return b.String()
}

// scan moves a short light back and forth while the progress is unknown.
func (t *theme) scan(phase float64, w int) string {
	at := int(phase * float64(2*w))
	if at >= w {
		at = 2*w - 1 - at
	}
	return t.faint.Render(strings.Repeat("─", at)) + t.accent.Render("━") + t.faint.Render(strings.Repeat("─", max(w-at-1, 0)))
}
