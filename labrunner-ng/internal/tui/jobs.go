package tui

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/config"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/core"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/runner"
)

// stream carries the events of one running request into the UI.
type stream struct {
	events chan runner.Event
	cancel context.CancelFunc
	err    error // valid once events is closed
}

type streamMsg struct {
	stream *stream
	events []runner.Event
	done   bool
}

func (a *app) stream(req core.Request) *stream {
	ctx, cancel := context.WithCancel(a.ctx)
	s := &stream{events: make(chan runner.Event, 256), cancel: cancel}
	a.wg.Go(func() {
		defer cancel()
		s.err = a.svc.Run(ctx, req, func(ev runner.Event) {
			select {
			case s.events <- ev:
			case <-a.closing:
			}
		})
		close(s.events)
	})
	return s
}

// Chatty commands would otherwise redraw the screen for every single line.
const batchWindow = 30 * time.Millisecond

func (s *stream) next() tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-s.events
		if !ok {
			return streamMsg{stream: s, done: true}
		}
		batch := []runner.Event{ev}
		time.Sleep(batchWindow)
		for len(batch) < 1000 {
			select {
			case ev, ok := <-s.events:
				if !ok {
					return streamMsg{stream: s, events: batch, done: true}
				}
				batch = append(batch, ev)
				continue
			default:
			}
			break
		}
		return streamMsg{stream: s, events: batch}
	}
}

type step struct {
	name    string
	done    bool
	err     error
	elapsed time.Duration
}

// job is the running or last action of a lab.
type job struct {
	req       core.Request
	stream    *stream
	view      *logView
	steps     []step
	total     int
	started   time.Time
	elapsed   time.Duration
	running   bool
	cancelled bool
	err       error
}

func (j *job) summary() string {
	switch {
	case j.running && j.cancelled:
		return "stopping " + j.req.Action
	case j.running:
		return j.req.Action
	case j.cancelled:
		return j.req.Action + " cancelled"
	case j.err != nil:
		return j.req.Action + " failed"
	}
	return j.req.Action + " finished"
}

func (a *app) running(id string) bool { j := a.jobs[id]; return j != nil && j.running }

func (a *app) anyRunning() bool {
	for _, j := range a.jobs {
		if j.running {
			return true
		}
	}
	return false
}

type planMsg struct {
	req      core.Request
	err      error
	password bool
}

// start checks a request completely before anything runs. A rebuild must not
// stop the lab first and only then find out that it cannot build.
func (a *app) start(req core.Request) tea.Cmd {
	if a.running(req.Lab) {
		return a.toast(toastWarn, fmt.Sprintf("%s is still busy: %s", req.Lab, a.jobs[req.Lab].req.Action))
	}
	plan := func() tea.Cmd {
		lab, err := a.svc.Lab(req.Lab)
		if err != nil {
			return a.toast(toastBad, err.Error())
		}
		return func() tea.Msg {
			_, err := a.svc.Plan(req)
			return planMsg{req: req, err: err, password: err == nil && needsPassword(a.ctx, lab)}
		}
	}
	if a.svc.RemovesVolumes(req) {
		a.confirm("Delete all data of "+req.Lab+"?",
			"This stops the lab and deletes its volumes with everything stored in them. It cannot be undone.",
			"Delete data", true, plan)
		return nil
	}
	return plan()
}

func needsPassword(ctx context.Context, lab config.Lab) bool {
	return lab.Sudo && exec.CommandContext(ctx, "sudo", "-n", "-v").Run() != nil
}

func (a *app) planned(msg planMsg) tea.Cmd {
	switch {
	case errors.Is(msg.err, core.ErrNoBirdy):
		return a.openForm(a.birdyForm("", func() tea.Cmd { return a.start(msg.req) }))
	case msg.err != nil:
		a.showError(msg.req.Action+" cannot start", msg.err)
		return nil
	case msg.password:
		// Commands of a job have no terminal, so sudo has to ask beforehand.
		return tea.ExecProcess(exec.Command("sudo", "-v"), func(err error) tea.Msg {
			if err != nil {
				return planMsg{req: msg.req, err: fmt.Errorf("sudo: %w", err)}
			}
			return planMsg{req: msg.req}
		})
	case a.running(msg.req.Lab):
		return nil
	}
	j := &job{req: msg.req, view: newLogView(a.th), started: time.Now(), running: true}
	j.stream = a.stream(msg.req)
	a.jobs[msg.req.Lab] = j
	if a.selected == msg.req.Lab {
		a.tab = tabOutput
	}
	return tea.Batch(j.stream.next(), a.startSpinner())
}

func (a *app) cancelJob(id string) tea.Cmd {
	j := a.jobs[id]
	if j == nil || !j.running || j.cancelled {
		return a.toast(toastInfo, "Nothing is running for "+id)
	}
	a.confirm("Stop "+j.req.Action+"?", "The running command is asked to stop. The lab can be left half finished.", "Stop it", true, func() tea.Cmd {
		if j.running {
			j.cancelled = true
			j.stream.cancel()
		}
		return nil
	})
	return nil
}

func (a *app) streamed(msg streamMsg) tea.Cmd {
	var next tea.Cmd
	if !msg.done {
		next = msg.stream.next()
	}
	if msg.stream == a.logs.stream {
		for _, ev := range msg.events {
			if ev.Kind == runner.StepOutput {
				a.logs.view.add(lineOutput, ev.Text)
			}
		}
		if msg.done {
			a.logs.ended, a.logs.stream = true, nil
			if msg.stream.err != nil {
				a.logs.view.add(lineError, msg.stream.err.Error())
			}
		}
		return next
	}
	for id, j := range a.jobs {
		if j.stream != msg.stream {
			continue
		}
		for _, ev := range msg.events {
			j.event(ev)
		}
		if msg.done {
			return a.finish(id, j)
		}
	}
	return next
}

func (j *job) progress() float64 {
	done := 0
	for _, s := range j.steps {
		if s.done {
			done++
		}
	}
	return float64(done) / float64(max(j.total, 1))
}

func (j *job) event(ev runner.Event) {
	j.total = ev.Total
	switch ev.Kind {
	case runner.StepStarted:
		if len(j.steps) > 0 {
			j.view.add(lineNote, " ")
		}
		j.steps = append(j.steps, step{name: ev.Name})
		j.view.add(lineStep, fmt.Sprintf("[%d/%d] %s", ev.Index, ev.Total, ev.Name))
		if ev.Text != "" {
			j.view.add(lineCommand, "$ "+ev.Text)
		}
	case runner.StepOutput:
		j.view.add(lineOutput, ev.Text)
	case runner.StepFinished:
		if i := slices.IndexFunc(j.steps, func(s step) bool { return !s.done }); i >= 0 {
			s := &j.steps[i]
			s.done, s.err, s.elapsed = true, ev.Err, ev.Elapsed
		}
	}
}

func (a *app) finish(id string, j *job) tea.Cmd {
	j.running, j.err, j.elapsed = false, j.stream.err, time.Since(j.started)
	if j.err == nil {
		j.cancelled = false
	}
	kind, text := toastOK, fmt.Sprintf("%s: %s after %s", id, j.summary(), duration(j.elapsed))
	switch {
	case j.cancelled:
		kind = toastWarn
		j.view.add(lineError, "Cancelled")
	case j.err != nil:
		kind = toastBad
		j.view.add(lineError, j.err.Error())
	}
	a.record(event{lab: id, kind: kind, text: j.summary(), action: true, took: j.elapsed})
	if a.logs.lab == id {
		a.logs.stale = true
	}
	var effect tea.Cmd
	switch {
	case kind == toastBad && id == a.selected:
		effect = a.fx.fail()
	case kind == toastOK && (j.req.Action == "up" || j.req.Action == "rebuild"):
		effect = a.fx.celebrate()
	}
	return tea.Batch(a.toast(kind, text), effect, a.checkStatus(id, false))
}

type logState struct {
	lab, service string
	view         *logView
	stream       *stream
	ended        bool
	stale        bool
	containers   int // running when the stream started
	token        int
}

type logStartMsg int

// Walking through the list must not start one process per lab passed.
const logDelay = 200 * time.Millisecond

// syncLogs keeps the stream in line with what is on screen.
func (a *app) syncLogs() tea.Cmd {
	l := &a.logs
	changed := l.lab != a.selected || l.service != a.service
	if !changed && !l.stale {
		return nil
	}
	if a.tab != tabLogs || !a.inDetail {
		if changed && l.stream != nil {
			l.stream.cancel()
			l.stream = nil
			l.lab = ""
		}
		return nil
	}
	if l.stream != nil {
		l.stream.cancel()
	}
	filter := l.view.filter
	if changed {
		filter = ""
	}
	a.logs = logState{lab: a.selected, service: a.service, view: newLogView(a.th), token: l.token + 1}
	a.logs.view.setFilter(filter)
	token := a.logs.token
	return tea.Tick(logDelay, func(time.Time) tea.Msg { return logStartMsg(token) })
}

func (a *app) startLogs(token int) tea.Cmd {
	l := &a.logs
	lab, ok := a.lab(l.lab)
	if token != l.token || !ok {
		return nil
	}
	st := a.status[l.lab]
	if st == nil || st.Total == 0 {
		l.ended = true
		return nil
	}
	req := core.Request{Lab: l.lab, Action: "logs"}
	// A replaced logs action may be any program and not know these arguments.
	if lab.Actions["logs"].Kind == config.KindCompose {
		req.Args = []string{"--follow"}
		if l.service != "" {
			req.Args = append(req.Args, l.service)
		}
	}
	l.containers = st.Running
	l.stream = a.stream(req)
	return l.stream.next()
}

func duration(d time.Duration) string {
	if d < 10*time.Second {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return d.Round(time.Second).String()
}
