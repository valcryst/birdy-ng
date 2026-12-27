// Package tui is the terminal frontend. It only presents what core offers.
package tui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/anim"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/browser"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/config"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/core"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/engine"
)

const (
	pollFocused   = 3 * time.Second
	pollBlurred   = 15 * time.Second
	statusTimeout = 10 * time.Second
	toastTime     = 5 * time.Second
	toastErrTime  = 12 * time.Second
	maxToasts     = 4
)

type tab int

const (
	tabContainers tab = iota
	tabTopology
	tabLogs
	tabOutput
)

var tabNames = map[tab]string{tabContainers: "Containers", tabTopology: "Topology", tabLogs: "Logs", tabOutput: "Output"}

type toastKind int

const (
	toastInfo toastKind = iota
	toastOK
	toastWarn
	toastBad
)

type toast struct {
	n    int
	id   bloom.ID
	kind toastKind
	text string
}

type labStatus struct {
	engine.Status
	seq int
}

// app is only touched by the UI goroutine. Everything else reports through
// messages.
type app struct {
	svc     *core.Service
	ctx     context.Context
	closing chan struct{}
	wg      sync.WaitGroup

	ui      *bloom.Root
	fx      effects
	th      *theme
	w, h    int
	blurred bool
	frame   int
	ticking bool

	labs      []config.Lab
	selected  string
	status    map[string]*labStatus
	live      map[string]*labLive
	polling   map[string]bool
	seq       int
	events    []event
	observed  map[string]engine.Status // as far as events know
	inDetail  bool
	tab       tab
	container int
	service   string // log filter, empty for all

	jobs    map[string]*job
	logs    logState
	filter  *textinput.Model
	topo    topoView
	dialogs []opened
	toasts  []toast
	toasted int
	open    func(url string) error
}

func newApp(ctx context.Context, svc *core.Service) *app {
	th := newTheme(true, nil)
	a := &app{
		svc: svc, ctx: ctx, closing: make(chan struct{}), th: th, fx: newEffects(), open: browser.Open,
		status: map[string]*labStatus{}, live: map[string]*labLive{}, polling: map[string]bool{}, jobs: map[string]*job{}, observed: map[string]engine.Status{},
		logs: logState{view: newLogView(th)},
		// A click on a log line does nothing, so there is nothing to wait for.
		ui: bloom.New(bloom.WithTooltips(th.tooltips()), bloom.WithClickDelay(false)),
	}
	a.reload()
	return a
}

// SetMotion chooses how much the screen moves: full, reduced or off.
func SetMotion(level string) error {
	levels := map[string]anim.MotionLevel{"full": anim.Full, "reduced": anim.Reduced, "off": anim.Off}
	l, ok := levels[level]
	if !ok {
		return fmt.Errorf("unknown motion %q: use full, reduced or off", level)
	}
	anim.SetMotion(l)
	return nil
}

// Run blocks until the user quits and all started commands have ended.
func Run(ctx context.Context, svc *core.Service) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	a := newApp(ctx, svc)
	_, err := tea.NewProgram(a, tea.WithContext(ctx)).Run()
	if a.anyRunning() {
		fmt.Fprintln(os.Stderr, "Stopping the running actions…")
	}
	cancel()
	close(a.closing)
	a.wg.Wait()
	if errors.Is(err, tea.ErrInterrupted) {
		return nil
	}
	return err
}

type (
	statusMsg struct {
		id   string
		seq  int
		st   engine.Status
		loop bool
	}
	pollMsg     string
	spinMsg     struct{}
	toastEndMsg int
)

func (a *app) Init() tea.Cmd { return tea.Batch(a.ui.Init(), a.fx.intro(), a.pollNew()) }

func (a *app) lab(id string) (config.Lab, bool) {
	i := slices.IndexFunc(a.labs, func(l config.Lab) bool { return l.ID == id })
	if i < 0 {
		return config.Lab{}, false
	}
	return a.labs[i], true
}

func (a *app) current() (config.Lab, bool) { return a.lab(a.selected) }

// reload takes over the labs after a change and keeps the selection.
func (a *app) reload() {
	at := slices.IndexFunc(a.labs, func(l config.Lab) bool { return l.ID == a.selected })
	a.labs = a.svc.Labs(false)
	a.topo = topoView{mapView: a.topo.renewed()}
	if _, ok := a.current(); ok {
		a.fixTab()
		return
	}
	id := ""
	if len(a.labs) > 0 {
		id = a.labs[min(max(at, 0), len(a.labs)-1)].ID
	}
	a.selectLab(id)
}

// changed is the usual follow-up of every edit.
func (a *app) changed(selected, text string) tea.Cmd {
	a.reload()
	if _, ok := a.lab(selected); ok {
		a.selectLab(selected)
	}
	cmds := []tea.Cmd{a.toast(toastOK, text), a.pollNew()}
	if a.selected != "" {
		cmds = append(cmds, a.checkStatus(a.selected, false))
	}
	return tea.Batch(cmds...)
}

func (a *app) selectLab(id string) {
	if id != a.selected {
		a.container, a.service, a.filter = 0, "", nil
	}
	a.selected = id
	a.fixTab()
}

func (a *app) tabs() []tab {
	if lab, ok := a.current(); ok && lab.Topology != "" {
		return []tab{tabContainers, tabTopology, tabLogs, tabOutput}
	}
	return []tab{tabContainers, tabLogs, tabOutput}
}

func (a *app) fixTab() {
	if !slices.Contains(a.tabs(), a.tab) {
		a.tab = tabContainers
	}
}

func (a *app) pollNew() tea.Cmd {
	var cmds []tea.Cmd
	for _, lab := range a.labs {
		if !a.polling[lab.ID] {
			a.polling[lab.ID] = true
			cmds = append(cmds, a.checkStatus(lab.ID, true))
		}
	}
	return tea.Batch(cmds...)
}

func (a *app) checkStatus(id string, loop bool) tea.Cmd {
	a.seq++
	seq := a.seq
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(a.ctx, statusTimeout)
		defer cancel()
		st, err := a.svc.Status(ctx, id)
		if err != nil {
			st = engine.Status{State: engine.StateUnknown, Error: err.Error()}
		}
		return statusMsg{id, seq, st, loop}
	}
}

func (a *app) checkAll() tea.Cmd {
	var cmds []tea.Cmd
	for _, lab := range a.labs {
		cmds = append(cmds, a.checkStatus(lab.ID, false))
	}
	return tea.Batch(cmds...)
}

func (a *app) gotStatus(msg statusMsg) tea.Cmd {
	if _, ok := a.lab(msg.id); !ok {
		delete(a.polling, msg.id)
		delete(a.status, msg.id)
		delete(a.observed, msg.id)
		delete(a.live, msg.id)
		return nil
	}
	var live tea.Cmd
	if old := a.status[msg.id]; old == nil || old.seq < msg.seq {
		a.status[msg.id] = &labStatus{msg.st, msg.seq}
		a.observe(msg.id, msg.st)
		live = a.checkLive(msg.id, msg.st)
		if msg.id == a.selected {
			a.container = min(a.container, max(len(msg.st.Containers)-1, 0))
		}
		if l := &a.logs; l.lab == msg.id && l.ended && msg.st.Running > 0 && msg.st.Running != l.containers {
			l.stale = true
		}
	}
	if !msg.loop {
		return live
	}
	every := pollFocused
	if a.blurred {
		every = pollBlurred
	}
	return tea.Batch(live, tea.Tick(every, func(time.Time) tea.Msg { return pollMsg(msg.id) }))
}

func (a *app) toast(kind toastKind, text string) tea.Cmd {
	a.toasted++
	n := a.toasted
	a.toasts = append(a.toasts, toast{n, bloom.NewID("toast"), kind, clean(text)})
	if len(a.toasts) > maxToasts {
		a.toasts = slices.Delete(a.toasts, 0, 1)
	}
	after := toastTime
	if kind == toastBad {
		after = toastErrTime
	}
	return tea.Tick(after, func(time.Time) tea.Msg { return toastEndMsg(n) })
}

func (a *app) dropToast(n int) {
	a.toasts = slices.DeleteFunc(a.toasts, func(t toast) bool { return t.n == n })
}

var spinFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func (a *app) spin() string { return spinFrames[a.frame%len(spinFrames)] }

func (a *app) busy() bool {
	if a.anyRunning() {
		return true
	}
	d, ok := a.top().(*form)
	return ok && d.busy
}

func (a *app) startSpinner() tea.Cmd {
	if a.ticking {
		return nil
	}
	a.ticking = true
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return spinMsg{} })
}

func (a *app) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmds := []tea.Cmd{a.handle(msg)}
	cmds = append(cmds, a.ui.Update(msg), a.syncLogs())
	if a.busy() {
		cmds = append(cmds, a.startSpinner())
	}
	cmds = append(cmds, a.fx.update(msg, a.endless()))
	return a, tea.Batch(cmds...)
}

func (a *app) handle(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.w, a.h = msg.Width, msg.Height
	case tea.BackgroundColorMsg:
		a.setTheme(newTheme(msg.IsDark(), msg.Color))
	case tea.FocusMsg:
		a.blurred = false
		return a.checkAll()
	case tea.BlurMsg:
		a.blurred = true
	case statusMsg:
		return a.gotStatus(msg)
	case liveMsg:
		a.gotLive(msg)
	case pollMsg:
		return a.checkStatus(string(msg), true)
	case spinMsg:
		a.frame++
		a.ticking = false
	case toastEndMsg:
		a.dropToast(int(msg))
	case bloom.CopyMsg:
		return a.toast(toastOK, "Copied "+itoa(len([]rune(msg.Text)))+" characters")
	case planMsg:
		return a.planned(msg)
	case streamMsg:
		return a.streamed(msg)
	case logStartMsg:
		return a.startLogs(int(msg))
	case formDone:
		return a.formDone(msg)
	case editedMsg:
		return a.edited(msg)
	case workMsg:
		return msg()
	case tea.MouseClickMsg:
		return a.skipSplash()
	case tea.MouseWheelMsg:
		// Panes have their own handlers, dialogs scroll wherever the pointer is.
		if d := a.top(); d != nil {
			return d.update(a, msg)
		}
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			if cmd := a.ui.CopySelection(); cmd != nil {
				return cmd
			}
			return a.quit()
		}
		if a.fx.splash.Shown() {
			return a.skipSplash()
		}
		if d := a.top(); d != nil {
			return d.update(a, msg)
		}
		if a.filter != nil {
			return a.filterKey(msg)
		}
		return a.key(msg.String())
	default:
		if d := a.top(); d != nil {
			return d.update(a, msg)
		}
		if a.filter != nil {
			in, cmd := a.filter.Update(msg)
			a.filter = &in
			a.applyFilter()
			return cmd
		}
	}
	return nil
}

func (a *app) quit() tea.Cmd {
	if !a.anyRunning() {
		return tea.Quit
	}
	if d, ok := a.top().(*message); ok && d.title == quitTitle {
		return tea.Quit
	}
	a.confirm(quitTitle, "An action is still running. It is stopped when you quit and the lab can be left half finished.",
		"Stop and quit", true, func() tea.Cmd { return tea.Quit })
	return nil
}

const quitTitle = "Quit Birdy Lab?"

func (a *app) setTheme(th *theme) {
	a.th = th
	a.ui.SetTooltips(th.tooltips())
	a.logs.view.setTheme(th)
	for _, j := range a.jobs {
		j.view.setTheme(th)
	}
}

func (a *app) moveLab(n int) {
	if len(a.labs) == 0 {
		return
	}
	labs := a.ordered()
	i := slices.IndexFunc(labs, func(l config.Lab) bool { return l.ID == a.selected })
	a.selectLab(labs[min(max(i+n, 0), len(labs)-1)].ID)
}

func (a *app) logView() *logView {
	switch a.tab {
	case tabLogs:
		return a.logs.view
	case tabOutput:
		if j := a.jobs[a.selected]; j != nil {
			return j.view
		}
	}
	return nil
}

func (a *app) scroll(n int) {
	if !a.inDetail {
		return
	}
	switch a.tab {
	case tabContainers:
		if st := a.status[a.selected]; st != nil && len(st.Containers) > 0 {
			a.container = min(max(a.container+n, 0), len(st.Containers)-1)
		}
	case tabTopology:
		if a.topo.list {
			a.topo.scroll = max(a.topo.scroll+n, 0)
		} else {
			a.topo.move(n)
		}
	default:
		if v := a.logView(); v != nil {
			v.scroll(a.ui.Frame(), n)
		}
	}
}

func (a *app) setTab(t tab) {
	if slices.Contains(a.tabs(), t) {
		a.tab, a.inDetail, a.filter = t, true, nil
	}
}

func (a *app) key(s string) tea.Cmd {
	if a.inDetail {
		if handled, cmd := a.detailKey(s); handled {
			return cmd
		}
	} else if handled, cmd := a.listKey(s); handled {
		return cmd
	}
	switch s {
	case "q":
		return a.quit()
	case "?", "f1":
		a.push(a.help())
		return nil
	case "tab", "shift+tab":
		a.inDetail = !a.inDetail
		return nil
	case "a":
		a.push(a.addMenu())
		return nil
	case "B":
		return a.openForm(a.birdyForm("", nil))
	case "C":
		return a.editConfig()
	case "ctrl+r":
		if err := a.svc.Reload(); err != nil {
			a.showError("The configuration is not valid", err)
			return nil
		}
		return tea.Batch(a.changed("", "Reloaded"), a.checkAll())
	case "pgup":
		a.scroll(-a.page())
		return nil
	case "pgdown":
		a.scroll(a.page())
		return nil
	}
	if n, err := strconv.Atoi(s); err == nil && n >= 1 && n <= len(a.tabs()) {
		a.setTab(a.tabs()[n-1])
		return nil
	}
	if lab, ok := a.current(); ok {
		for _, item := range a.labItems(lab) {
			if item.key == s {
				return item.run()
			}
		}
	}
	return nil
}

func (a *app) page() int { return max(a.h-12, 1) }

func (a *app) listKey(s string) (bool, tea.Cmd) {
	switch s {
	case "up", "k":
		a.moveLab(-1)
	case "down", "j":
		a.moveLab(1)
	case "home", "g":
		a.moveLab(-len(a.labs))
	case "end", "G":
		a.moveLab(len(a.labs))
	case "right", "l":
		a.inDetail = true
	case "enter", "space":
		if lab, ok := a.current(); ok {
			a.labMenu(lab, nil)
		} else {
			a.push(a.addMenu())
		}
	default:
		return false, nil
	}
	return true, nil
}

func (a *app) detailKey(s string) (bool, tea.Cmd) {
	tabs := a.tabs()
	at := slices.Index(tabs, a.tab)
	switch s {
	case "left", "h":
		if at == 0 {
			a.inDetail = false
		} else {
			a.setTab(tabs[at-1])
		}
		return true, nil
	case "right", "l":
		if at < len(tabs)-1 {
			a.setTab(tabs[at+1])
		}
		return true, nil
	case "up", "k":
		a.scroll(-1)
		return true, nil
	case "down", "j":
		a.scroll(1)
		return true, nil
	case "home", "g":
		a.scroll(-1 << 30)
		return true, nil
	case "end", "G":
		a.scroll(1 << 30)
		return true, nil
	}
	if a.tab == tabContainers && (s == "enter" || s == "space") {
		a.containerMenu(nil)
		return true, nil
	}
	if a.tab == tabTopology {
		switch s {
		case "v":
			a.topo.list = !a.topo.list
			return true, nil
		case "i":
			if !a.topo.list {
				return true, a.toggleRouterPanel()
			}
			return true, nil
		case "enter", "space":
			if !a.topo.list && a.topo.net != nil {
				a.routerMenu(image.Pt(-1, -1))
			}
			return true, nil
		}
	}
	if s == "w" && (a.tab == tabContainers || a.mapVisible()) {
		if c, ok := a.focusedContainer(); ok {
			return true, a.openWeb(c)
		}
		return true, a.toast(toastInfo, "This router has no container yet, start the lab first")
	}
	if v := a.logView(); v != nil {
		switch s {
		case "/":
			return true, a.openFilter(v)
		case "f":
			v.toggleFollow(a.ui.Frame())
			return true, nil
		case "y":
			if cmd := a.ui.CopySelection(); cmd != nil {
				return true, cmd
			}
			return true, tea.Batch(tea.SetClipboard(v.text()), a.toast(toastOK, "Copied "+itoa(len(v.shown))+" lines"))
		case "s":
			if a.tab == tabLogs {
				a.serviceMenu()
				return true, nil
			}
		case "esc":
			if v.filter != "" {
				v.setFilter("")
				return true, nil
			}
			if a.tab == tabLogs && a.service != "" {
				a.service = ""
				return true, nil
			}
		}
	}
	if s == "esc" {
		a.inDetail = false
		return true, nil
	}
	return false, nil
}

func (a *app) openFilter(v *logView) tea.Cmd {
	in := textinput.New()
	in.Prompt = ""
	in.SetValue(v.filter)
	a.filter = &in
	return a.filter.Focus()
}

func (a *app) filterKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		a.filter.SetValue("")
		a.applyFilter()
		a.filter = nil
		return nil
	case "enter":
		a.filter = nil
		return nil
	}
	in, cmd := a.filter.Update(msg)
	a.filter = &in
	a.applyFilter()
	return cmd
}

func (a *app) applyFilter() {
	if v := a.logView(); v != nil {
		v.setFilter(a.filter.Value())
	}
}

func (a *app) showLogs(service string) {
	a.service = service
	a.setTab(tabLogs)
}

func itoa(n int) string { return strconv.Itoa(n) }
