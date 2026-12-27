package tui

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/on"
	tea "charm.land/bubbletea/v2"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/engine"
)

const maxEvents = 100

// event is something that happened to a lab while the program was open.
type event struct {
	at   time.Time
	lab  string
	kind toastKind
	text string
	// action marks what the user started, took is only set for those.
	action bool
	took   time.Duration
}

func (a *app) record(e event) {
	e.at = time.Now()
	a.events = append(a.events, e)
	if len(a.events) > maxEvents {
		a.events = slices.Delete(a.events, 0, len(a.events)-maxEvents)
	}
}

// newest returns up to n events that pass, the latest first.
func (a *app) newest(n int, pass func(event) bool) []event {
	var out []event
	for _, e := range slices.Backward(a.events) {
		if len(out) >= n {
			break
		}
		if pass(e) {
			out = append(out, e)
		}
	}
	return out
}

func (a *app) icon(k toastKind) string {
	switch k {
	case toastOK:
		return a.th.ok.Render("✓")
	case toastWarn:
		return a.th.warn.Render("!")
	case toastBad:
		return a.th.bad.Render("✗")
	}
	return a.th.faint.Render("·")
}

// trouble says what is wrong with a container, empty if nothing is.
func trouble(c engine.Container) string {
	switch {
	case c.Health == "unhealthy":
		return "unhealthy"
	case c.State == "restarting", c.State == "dead":
		return c.State
	case c.State == "exited" && !strings.HasPrefix(c.Status, "Exited (0)"):
		if code, _, ok := strings.Cut(c.Status, ")"); ok {
			return strings.ToLower(code) + ")"
		}
		return "exited"
	}
	return ""
}

// troubles lists the containers with problems. In a stopped lab an exit code
// only tells how the container took the stop signal.
func troubles(st engine.Status) map[string]string {
	out := map[string]string{}
	if st.Running == 0 {
		return out
	}
	for _, c := range st.Containers {
		if t := trouble(c); t != "" {
			out[c.Service] = t
		}
	}
	return out
}

const maxTroubles = 3

// observe records what changed since the last status. While an action runs the
// changes are its doing, only the outcome counts.
func (a *app) observe(id string, st engine.Status) {
	if a.running(id) {
		return
	}
	old, known := a.observed[id]
	a.observed[id] = st
	if st.State != old.State && (known || st.State != engine.StateStopped) {
		e := event{lab: id, text: string(st.State)}
		switch st.State {
		case engine.StateRunning:
			e.kind = toastOK
		case engine.StatePartial:
			e.kind = toastWarn
		case engine.StateUnhealthy:
			e.kind = toastBad
		case engine.StateUnknown:
			e.kind, e.text = toastBad, "status unknown"
		}
		if st.Total > 0 {
			e.text += " " + itoa(st.Running) + "/" + itoa(st.Total)
		}
		a.record(e)
	}
	if st.State == engine.StateUnknown {
		return
	}
	before, now := troubles(old), troubles(st)
	var fresh []event
	for _, c := range st.Containers {
		switch was, is := before[c.Service], now[c.Service]; {
		case is != "" && is != was:
			fresh = append(fresh, event{lab: id, kind: toastBad, text: c.Service + " " + is})
		case is == "" && was != "" && c.State == "running":
			fresh = append(fresh, event{lab: id, kind: toastOK, text: c.Service + " recovered"})
		}
	}
	if len(fresh) > maxTroubles {
		fresh = []event{{lab: id, kind: toastWarn, text: itoa(len(fresh)) + " containers changed"}}
	}
	for _, e := range fresh {
		a.record(e)
	}
}

// problem is something the user should look at, show leads there.
type problem struct {
	lab, text string
	show      func()
}

func (a *app) problems() []problem {
	var out []problem
	for _, lab := range a.labs {
		st := a.status[lab.ID]
		if st != nil && st.State == engine.StateUnknown {
			out = append(out, problem{lab.ID, "status unknown", func() { a.selectLab(lab.ID); a.setTab(tabContainers) }})
		}
		if st != nil && !a.running(lab.ID) {
			bad := troubles(st.Status)
			for i, c := range st.Containers {
				if t := bad[c.Service]; t != "" {
					out = append(out, problem{lab.ID, c.Service + " " + t, func() {
						a.selectLab(lab.ID)
						a.setTab(tabContainers)
						a.container = i
					}})
				}
			}
		}
		if n := a.live[lab.ID].lostSessions(); n > 0 && !a.running(lab.ID) {
			text := itoa(n) + " BGP sessions down"
			if n == 1 {
				text = "1 BGP session down"
			}
			out = append(out, problem{lab.ID, text, func() { a.selectLab(lab.ID); a.setTab(tabTopology) }})
		}
		if j := a.jobs[lab.ID]; j != nil && !j.running && j.err != nil && !j.cancelled {
			out = append(out, problem{lab.ID, j.summary(), func() { a.selectLab(lab.ID); a.setTab(tabOutput) }})
		}
	}
	return out
}

func (a *app) showProblems() tea.Cmd {
	list := a.problems()
	switch len(list) {
	case 0:
		return nil
	case 1:
		list[0].show()
		return nil
	}
	d := &menu{title: "Problems"}
	for _, p := range list {
		d.items = append(d.items, menuItem{label: p.lab, desc: p.text, run: func() tea.Cmd { p.show(); return nil }})
	}
	a.push(d)
	return nil
}

// Both engines only print the uptime as text.
var upPattern = regexp.MustCompile(`^Up (?:(\d+)|About an?|Less than an?) (second|minute|hour|day|week|month|year)`)

var upUnits = map[string]struct {
	short string
	size  time.Duration
}{
	"second": {"s", time.Second}, "minute": {"min", time.Minute}, "hour": {"h", time.Hour}, "day": {"d", 24 * time.Hour},
	"week": {"wk", 7 * 24 * time.Hour}, "month": {"mo", 30 * 24 * time.Hour}, "year": {"y", 365 * 24 * time.Hour},
}

func uptime(c engine.Container) (string, time.Duration) {
	m := upPattern.FindStringSubmatch(c.Status)
	if m == nil {
		return "", 0
	}
	n := 1
	if m[1] != "" {
		n, _ = strconv.Atoi(m[1])
	}
	unit := upUnits[m[2]]
	return itoa(n) + " " + unit.short, time.Duration(n) * unit.size
}

// labUptime is that of the oldest container: restarting a single one does not
// restart the lab.
func labUptime(st engine.Status) string {
	text, longest := "", time.Duration(-1)
	for _, c := range st.Containers {
		if s, d := uptime(c); s != "" && d > longest {
			text, longest = s, d
		}
	}
	return text
}

func (a *app) panel(title string, child bloom.Child) bloom.BoxNode {
	return bloom.Box(a.border(false), child).Edge(bloom.Top, bloom.Start, bloom.Text(" "+title+" ").Style(a.th.muted))
}

func (a *app) feed(w, rows int) bloom.Child {
	wide := a.w >= wideWidth
	// The overview lists actions in more detail, below that width it is missing.
	events := a.newest(rows, func(e event) bool { return !e.action || !wide })
	var lines []bloom.Child
	for _, e := range events {
		text := e.text
		if e.action {
			text += " after " + duration(e.took)
		}
		line := a.th.faint.Render(e.at.Format("15:04")) + " " + a.icon(e.kind) + " " + a.th.muted.Render(e.lab) + " " + a.th.text.Render(text)
		lines = append(lines, bloom.Fixed(1, bloom.Text(line).Truncate().HoverStyle(a.th.hover).On(on.Click(func() tea.Cmd {
			if _, ok := a.lab(e.lab); ok {
				a.selectLab(e.lab)
			}
			return nil
		}))))
	}
	if len(lines) == 0 {
		lines = append(lines, bloom.Text("Nothing has changed yet.").Style(a.th.faint))
	}
	return a.panel("Activity", bloom.Column(lines...))
}
