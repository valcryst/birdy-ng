package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/core"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/engine"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/topology"
)

const (
	liveFocused = 10 * time.Second
	liveBlurred = time.Minute
	liveTimeout = 30 * time.Second
	// BGP needs a moment after the start of a lab.
	sessionGrace = 30 * time.Second
)

type labLive struct {
	core.Live
	err     error
	asked   time.Time
	running int // containers when it was asked
	busy    bool
	// down is since when sessions are missing.
	down time.Time
}

type liveMsg struct {
	id   string
	live core.Live
	err  error
}

// checkLive follows the status checks but at a slower pace: measuring takes
// seconds and starts a process in every router.
func (a *app) checkLive(id string, st engine.Status) tea.Cmd {
	l := a.live[id]
	if st.State == engine.StateUnknown {
		return nil
	}
	if st.Running == 0 {
		delete(a.live, id)
		return nil
	}
	every := liveFocused
	if a.blurred {
		every = liveBlurred
	}
	if l == nil {
		l = &labLive{}
		a.live[id] = l
	}
	if l.busy || l.running == st.Running && time.Since(l.asked) < every {
		return nil
	}
	l.busy, l.asked, l.running = true, time.Now(), st.Running
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(a.ctx, liveTimeout)
		defer cancel()
		live, err := a.svc.Live(ctx, id, st)
		return liveMsg{id, live, err}
	}
}

func (a *app) gotLive(msg liveMsg) {
	l := a.live[msg.id]
	// The lab may have stopped in the meantime.
	if l == nil {
		return
	}
	l.busy, l.Live, l.err = false, msg.live, msg.err
	switch {
	case l.downSessions() == 0:
		l.down = time.Time{}
	case l.down.IsZero():
		l.down = time.Now()
	}
}

func (l *labLive) downSessions() int {
	n := 0
	if l != nil {
		for _, s := range l.Sessions {
			if s.Down() {
				n++
			}
		}
	}
	return n
}

// lostSessions is how many sessions are down for longer than a start takes.
func (l *labLive) lostSessions() int {
	if l == nil || l.down.IsZero() || time.Since(l.down) < sessionGrace {
		return 0
	}
	return l.downSessions()
}

func (l *labLive) sessionsUp() bool {
	return l != nil && slices.ContainsFunc(l.Sessions, topology.Session.Up)
}

func (l *labLive) usage(service string) (engine.Usage, bool) {
	if l == nil {
		return engine.Usage{}, false
	}
	u, ok := l.Usage[service]
	return u, ok
}

func (l *labLive) total() (engine.Usage, bool) {
	var sum engine.Usage
	if l == nil {
		return sum, false
	}
	for _, u := range l.Usage {
		sum.CPU += u.CPU
		sum.Memory += u.Memory
	}
	return sum, len(l.Usage) > 0
}

func cpuText(cpu float64) string {
	if cpu < 9.95 {
		return fmt.Sprintf("%.1f%%", cpu)
	}
	return fmt.Sprintf("%.0f%%", cpu)
}

func memoryText(n uint64) string {
	const mib = 1 << 20
	switch {
	case n >= 1000*mib:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 10*mib:
		return fmt.Sprintf("%d MiB", n/mib)
	}
	return fmt.Sprintf("%.1f MiB", float64(n)/mib)
}

func (a *app) sessionMark(s topology.Session) string {
	mark := func(family, state string) string {
		switch state {
		case "":
			return a.th.faint.Render("?" + family)
		case topology.Established:
			return a.th.ok.Render("●" + family)
		}
		return a.th.bad.Render("✗" + family)
	}
	return mark("4", s.V4) + " " + mark("6", s.V6)
}

// sessionTrouble names the states of a session that is down.
func sessionTrouble(s topology.Session) string {
	var out []string
	for _, f := range []struct{ name, state string }{{"IPv4", s.V4}, {"IPv6", s.V6}} {
		if f.state != "" && f.state != topology.Established {
			out = append(out, f.name+" "+f.state)
		}
	}
	return strings.Join(out, ", ")
}

func (l *labLive) session(link, x, y string) topology.Session {
	if l != nil {
		for _, s := range l.Sessions {
			if s.Link == link && (s.A == x && s.B == y || s.A == y && s.B == x) {
				return s
			}
		}
	}
	return topology.Session{}
}
