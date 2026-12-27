package tui

import (
	"context"
	"errors"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/anim"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/config"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/core"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/engine"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/topology"
)

// driver plays the role of the Bubble Tea event loop.
type driver struct {
	t    *testing.T
	a    *app
	msgs chan tea.Msg
}

func newDriver(t *testing.T, labs ...config.Lab) *driver {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts")
	}
	dir := t.TempDir()
	// Neither the tests' status checks nor mistakes may reach a real engine.
	fake := filepath.Join(dir, "docker")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "config.yml")
	if err := os.WriteFile(cfg, []byte("engines:\n  docker: "+fake+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	svc, err := core.New(cfg, filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.AddLabs(labs...); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	// Tests look at final states, not at frames of an animation.
	anim.SetMotion(anim.Off)
	d := &driver{t: t, a: newApp(ctx, svc), msgs: make(chan tea.Msg, 1000)}
	t.Cleanup(func() {
		cancel()
		close(d.a.closing)
		d.a.wg.Wait()
	})
	d.send(tea.WindowSizeMsg{Width: 120, Height: 32})
	return d
}

func (d *driver) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	go func() {
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, c := range batch {
				d.run(c)
			}
			return
		}
		if msg != nil {
			d.msgs <- msg
		}
	}()
}

func (d *driver) send(msg tea.Msg) {
	_, cmd := d.a.Update(msg)
	d.run(cmd)
	d.a.View()
}

func (d *driver) keys(keys ...string) {
	special := map[string]rune{"enter": tea.KeyEnter, "esc": tea.KeyEscape, "tab": tea.KeyTab, "up": tea.KeyUp, "down": tea.KeyDown,
		"left": tea.KeyLeft, "right": tea.KeyRight, "delete": tea.KeyDelete, "space": ' '}
	for _, k := range keys {
		switch {
		case k == "ctrl+s":
			d.send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		case k == "space":
			d.send(tea.KeyPressMsg{Code: ' ', Text: " "})
		case special[k] != 0:
			d.send(tea.KeyPressMsg{Code: special[k]})
		default:
			for _, r := range k {
				d.send(tea.KeyPressMsg{Code: r, Text: string(r)})
			}
		}
	}
}

func (d *driver) until(what string, done func() bool) {
	d.t.Helper()
	timeout := time.After(10 * time.Second)
	for !done() {
		select {
		case msg := <-d.msgs:
			d.send(msg)
		case <-timeout:
			d.t.Fatalf("timeout waiting for %s, screen:\n%s", what, d.screen())
		}
	}
}

func (d *driver) screen() string { return ansi.Strip(d.a.View().Content) }

func (d *driver) shows(text string) bool { return strings.Contains(d.screen(), text) }

func shellLab(t *testing.T, actions map[string]string) config.Lab {
	lab := config.Lab{ID: "a-lab", Root: t.TempDir(), Actions: map[string]config.Action{}}
	for name, script := range actions {
		lab.Actions[name] = config.Action{Kind: config.KindCommand, Command: []string{"sh", "-c", script}}
	}
	return lab
}

func TestActionStreamsOutput(t *testing.T) {
	d := newDriver(t, shellLab(t, map[string]string{"up": "echo hello from up", "build": "echo broken >&2; exit 3"}))
	d.keys("u")
	d.until("up", func() bool { return d.shows("up finished") })
	d.keys("tab")
	if !d.shows("hello from up") || !d.shows("✓ up") {
		t.Errorf("output is missing:\n%s", d.screen())
	}
	d.keys("b")
	d.until("build", func() bool { return d.shows("build failed after") })
	if !d.shows("broken") || !d.shows("exit status 3") {
		t.Errorf("error is missing:\n%s", d.screen())
	}
}

func TestCancelAndQuitAskWhileRunning(t *testing.T) {
	d := newDriver(t, shellLab(t, map[string]string{"up": "echo started; sleep 60"}))
	d.keys("u")
	d.until("start", func() bool { return d.shows("started") })
	d.keys("q")
	if !d.shows(quitTitle) {
		t.Fatalf("quit did not ask:\n%s", d.screen())
	}
	d.keys("esc", "x", "y")
	d.until("cancel", func() bool { return d.shows("up cancelled after") })
}

func TestDeletingDataNeedsConsent(t *testing.T) {
	lab := shellLab(t, nil)
	lab.Actions["wipe"] = config.Action{Kind: config.KindCommand, Command: []string{"echo", "down", "-v"}}
	d := newDriver(t, lab)
	d.run(d.a.start(core.Request{Lab: lab.ID, Action: "wipe"}))
	if !d.shows("Delete all data of a-lab?") {
		t.Fatalf("no question:\n%s", d.screen())
	}
	d.keys("enter")
	if d.a.top() != nil || len(d.a.jobs) != 0 {
		t.Error("enter on the default button must not delete anything")
	}
}

func TestBuildAsksForBirdyFirst(t *testing.T) {
	d := newDriver(t)
	d.keys("b")
	d.until("the Birdy form", func() bool { return d.shows("Where does Birdy-ng come from?") })
	if d.a.anyRunning() {
		t.Error("a job was started")
	}
}

func TestCreateLabAndEditTopology(t *testing.T) {
	d := newDriver(t)
	d.keys("a", "n", "Bad Name", "ctrl+s")
	if !d.shows("invalid lab id") {
		t.Fatalf("a bad id was accepted:\n%s", d.screen())
	}
	for range "Bad Name" {
		d.send(tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
	d.keys("demo", "ctrl+s")
	d.until("the editor", func() bool { return d.shows("Topology of demo") })

	d.keys("r", "ctrl+s")
	if !d.shows("enter an AS number") {
		t.Fatalf("a router without ASN was accepted:\n%s", d.screen())
	}
	// The error has moved the focus into the field.
	d.keys("64510", "ctrl+s")
	d.until("the router", func() bool { e, ok := d.a.top().(*topoEditor); return ok && len(e.topo.Routers) == 6 })

	// Removing transit1 also removes the link that needs it.
	d.keys("up", "up", "up", "delete")
	if !d.shows("Remove router transit1?") || !d.shows("removed as well: transit") {
		t.Fatalf("got:\n%s", d.screen())
	}
	d.keys("y", "z", "s")
	d.until("the save", func() bool { return d.shows("Rebuild demo now?") })
	topo, err := d.a.svc.Topology("demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(topo.Routers) != 6 || len(topo.Links) != 3 || topo.Routers[5].ASN != 64510 {
		t.Errorf("saved %+v", topo)
	}
}

func TestRenamedRouterStaysInLinks(t *testing.T) {
	d := newDriver(t)
	topo, err := d.a.svc.NewTopology()
	if err != nil {
		t.Fatal(err)
	}
	e := &topoEditor{topo: topo}
	f := e.routerForm(0)
	f.fields[0].input.SetValue("edge")
	if _, err := f.submit(); err != nil {
		t.Fatal(err)
	}
	if got := e.topo.Links[0].Members[0]; got != "edge" {
		t.Errorf("link still refers to %q", got)
	}
	if topo.Links[0].Members[0] != "r1" {
		t.Error("the change leaked into the undo history")
	}
}

func TestSettingsFormKeepsWhatItDoesNotShow(t *testing.T) {
	lab := shellLab(t, map[string]string{"check": "true"})
	lab.Birdy.Stage = "build/birdy"
	d := newDriver(t, lab)
	d.keys("e", " One", "ctrl+s")
	d.until("the save", func() bool { return d.shows("Saved a-lab") })
	got, err := d.a.svc.Lab("a-lab")
	if err != nil {
		t.Fatal(err)
	}
	if got.Label != "a-lab One" || got.Actions["check"].Kind != config.KindCommand || got.Birdy.Stage != "build/birdy" {
		t.Errorf("got %+v", got)
	}
}

// Broken frames show up as lines that are too long or too many.
func TestScreenFitsEverySize(t *testing.T) {
	d := newDriver(t, shellLab(t, map[string]string{"up": "true"}))
	if err := d.a.svc.CreateLab("topo", "", must(must(d.a.svc.NewTopology()).Marshal())); err != nil {
		t.Fatal(err)
	}
	d.a.changed("topo", "")
	containers := []engine.Container{{Service: "r1", Name: "x-r1-1", State: "running", Status: "Up 3 minutes (healthy)", Image: "localhost/x:dev", Ports: []string{"127.0.0.1:20001->8080/tcp"}}}
	for range 40 {
		containers = append(containers, engine.Container{Service: "a-service-with-a-very-long-name", State: "exited", Status: "Exited (1) 2 hours ago"})
	}
	d.a.status["topo"] = &labStatus{engine.Status{State: engine.StatePartial, Running: 1, Total: len(containers), Containers: containers}, 1 << 30}
	d.a.live["topo"] = &labLive{Live: core.Live{Usage: map[string]engine.Usage{"r1": {CPU: 1234, Memory: 999 << 20}, "a-service-with-a-very-long-name": {CPU: 100, Memory: 12 << 30}}}, err: errors.New("no\nstats")}
	lab, _ := d.a.lab("topo")
	screens := map[string]func(){
		"main":    func() {},
		"help":    func() { d.a.push(d.a.help()) },
		"menu":    func() { d.a.push(&menu{title: "x", items: d.a.labItems(lab)}) },
		"form":    func() { d.a.openForm(d.a.labForm(lab)) },
		"compose": func() { d.a.openForm(d.a.composeForm([]option{{"/x/compose.yml", strings.Repeat("long ", 40)}})) },
		"editor":  func() { d.a.openTopology("topo") },
		"router":  func() { d.a.openTopology("topo"); d.keys("enter") },
	}
	for name, open := range screens {
		for _, size := range [][2]int{{60, 16}, {80, 24}, {89, 20}, {90, 30}, {200, 60}} {
			for _, tab := range []tab{tabContainers, tabTopology, tabLogs, tabOutput} {
				for _, detail := range []bool{false, true} {
					d.a.dialogs, d.a.tab, d.a.inDetail = nil, tab, detail
					open()
					d.a.w, d.a.h = size[0], size[1]
					d.a.View()
					// The layout cuts off what is too large, so dialogs are checked
					// before it gets hold of them.
					if n := len(d.a.dialogs); n > 0 {
						content, zones := d.a.dialogs[n-1].view(d.a, size[0], size[1])
						w, h := lipgloss.Size(content)
						if w > size[0] || h > size[1] {
							t.Errorf("%s at %v is %dx%d", name, size, w, h)
						}
						for _, z := range zones {
							if z.x < 0 || z.y < 0 || z.x+z.w > w || z.y+z.h > h {
								t.Errorf("%s at %v: click area %+v is outside", name, size, z)
							}
						}
						continue
					}
					screen := d.screen()
					if !strings.Contains(screen, "quit") {
						t.Errorf("tab %d detail %v at %v lost its last line:\n%s", tab, detail, size, screen)
					}
					if (detail || size[0] >= wideWidth) && !strings.Contains(screen, tabNames[tab]) {
						t.Errorf("tab %d at %v is not visible:\n%s", tab, size, screen)
					}
				}
			}
		}
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// click presses and releases a button in the middle of the first text found.
func (d *driver) click(button tea.MouseButton, text string) {
	d.t.Helper()
	for y, line := range strings.Split(d.screen(), "\n") {
		if before, _, ok := strings.Cut(line, text); ok {
			m := tea.Mouse{X: ansi.StringWidth(before) + ansi.StringWidth(text)/2, Y: y, Button: button}
			d.send(tea.MouseClickMsg(m))
			d.send(tea.MouseReleaseMsg(m))
			return
		}
	}
	d.t.Fatalf("%q is not on screen:\n%s", text, d.screen())
}

func TestMouse(t *testing.T) {
	d := newDriver(t, shellLab(t, map[string]string{"up": "echo hello from up"}))
	d.click(tea.MouseLeft, "▶")
	d.until("up", func() bool { return d.shows("up finished") })
	d.click(tea.MouseLeft, "a-lab: up finished")
	if d.shows("up finished after") {
		t.Errorf("a click must dismiss the message:\n%s", d.screen())
	}
	d.click(tea.MouseLeft, "Containers")
	if d.a.tab != tabContainers {
		t.Error("the tab did not open")
	}
	d.click(tea.MouseRight, "━ a-lab")
	if _, ok := d.a.top().(*menu); !ok {
		t.Fatalf("no menu:\n%s", d.screen())
	}
	d.click(tea.MouseLeft, "Birdy Lab")
	if d.a.top() != nil {
		t.Error("a click outside must close the menu")
	}
}

func containerStatus(names ...string) *labStatus {
	st := engine.Status{State: engine.StateRunning, Running: len(names), Total: len(names)}
	for _, n := range names {
		st.Containers = append(st.Containers, engine.Container{Service: n, Name: "x-" + n, State: "running", Status: "Up", Ports: []string{"127.0.0.1:1->8080/tcp"}})
	}
	return &labStatus{st, 1 << 30}
}

func TestOverviewLeadsToProblems(t *testing.T) {
	d := newDriver(t, shellLab(t, nil))
	st := containerStatus("r1", "r2", "r3").Status
	d.a.gotStatus(statusMsg{id: "a-lab", seq: 1 << 30, st: st})
	if d.a.fx.splash.Shown() || !d.shows("all good") || !d.shows("a-lab running 3/3") {
		t.Fatalf("got:\n%s", d.screen())
	}
	st = containerStatus("r1", "r2", "r3").Status
	st.State, st.Running = engine.StatePartial, 2
	st.Containers[1].State, st.Containers[1].Status = "exited", "Exited (1) 2 seconds ago"
	d.a.gotStatus(statusMsg{id: "a-lab", seq: 1<<30 + 1, st: st})
	if !d.shows("a-lab r2 exited (1)") {
		t.Errorf("the activity misses the exit:\n%s", d.screen())
	}
	d.click(tea.MouseLeft, " Problems ")
	if c, _ := d.a.selectedContainer(); !d.a.inDetail || c.Service != "r2" {
		t.Errorf("not at the container:\n%s", d.screen())
	}
}

func TestOverviewShowsContainersAtEverySize(t *testing.T) {
	d := newDriver(t, shellLab(t, nil))
	var names []string
	for i := range 15 {
		names = append(names, "node"+itoa(10+i))
	}
	d.a.status["a-lab"] = containerStatus(names...)
	for _, size := range [][2]int{{90, 16}, {90, 24}, {120, 32}, {200, 60}} {
		d.send(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		if last := names[len(names)-1]; !d.shows(last) && !d.shows(" more") {
			t.Errorf("%v hides %s without a hint:\n%s", size, last, d.screen())
		}
	}
	d.click(tea.MouseLeft, "node12")
	if c, _ := d.a.selectedContainer(); !d.a.inDetail || c.Service != "node12" {
		t.Errorf("the click did not lead to the container:\n%s", d.screen())
	}
}

func TestStoppedLabIsNoProblem(t *testing.T) {
	d := newDriver(t, shellLab(t, nil))
	st := engine.Status{State: engine.StateStopped, Total: 1, Containers: []engine.Container{{Service: "r1", State: "exited", Status: "Exited (137) 1 hour ago"}}}
	d.a.gotStatus(statusMsg{id: "a-lab", seq: 1 << 30, st: st})
	if p := d.a.problems(); len(p) != 0 {
		t.Errorf("got %+v", p)
	}
}

// The keys have to follow the groups on screen, not the order in the file.
func TestListMovesThroughGroups(t *testing.T) {
	first, second := shellLab(t, nil), shellLab(t, nil)
	second.ID = "b-lab"
	d := newDriver(t, first, second)
	d.a.status["a-lab"] = &labStatus{engine.Status{State: engine.StateStopped}, 1 << 30}
	d.a.status["b-lab"] = containerStatus("r1")
	d.keys("g")
	if d.a.selected != "b-lab" {
		t.Errorf("first is %s", d.a.selected)
	}
	d.keys("down")
	if d.a.selected != "a-lab" {
		t.Errorf("then comes %s", d.a.selected)
	}
}

func TestUptime(t *testing.T) {
	for status, want := range map[string]string{
		"Up 12 minutes (healthy)": "12 min", "Up About an hour": "1 h", "Up About a minute (health: starting)": "1 min",
		"Up Less than a second": "1 s", "Up 3 hours ago": "3 h", "Up 2 weeks": "2 wk", "Exited (0) 2 hours ago": "", "Created": "",
	} {
		if got, _ := uptime(engine.Container{Status: status}); got != want {
			t.Errorf("%q: %q, want %q", status, got, want)
		}
	}
	st := engine.Status{Containers: []engine.Container{{Status: "Up 50 seconds"}, {Status: "Up 2 hours"}, {Status: "Up 40 minutes"}}}
	if got := labUptime(st); got != "2 h" {
		t.Errorf("lab uptime %q", got)
	}
}

func TestOpenWebInterface(t *testing.T) {
	web := httptest.NewTLSServer(http.NotFoundHandler())
	defer web.Close()
	d := newDriver(t, shellLab(t, nil))
	var opened string
	d.a.open = func(url string) error { opened = url; return nil }
	st := containerStatus("r1", centralUI)
	for i := range st.Containers {
		st.Containers[i].Ports = []string{"0.0.0.0:" + web.URL[strings.LastIndex(web.URL, ":")+1:] + "->8080/tcp"}
	}
	d.a.status["a-lab"] = st
	d.keys("w")
	if m, ok := d.a.top().(*menu); !ok || m.items[0].label != centralUI {
		t.Fatalf("the central UI must come first:\n%s", d.screen())
	}
	d.keys("enter")
	d.until("the browser", func() bool { return opened != "" })
	if opened != web.URL+"/" {
		t.Errorf("opened %q, want %q", opened, web.URL)
	}
}

func TestMapShowsEveryRouterOnce(t *testing.T) {
	mesh := &topology.Topology{}
	for i := range 9 {
		mesh.Routers = append(mesh.Routers, topology.Router{Name: "n" + itoa(i), ASN: uint32(64500 + i/3)})
	}
	mesh.Links = []topology.Link{
		{Name: "a", Type: topology.LinkIBGP, Members: []string{"n0", "n1", "n2"}},
		// Two networks that sell transit to each other must not loop forever.
		{Name: "b", Type: topology.LinkTransit, Members: []string{"n0"}, Providers: []string{"n3"}},
		{Name: "c", Type: topology.LinkTransit, Members: []string{"n3"}, Providers: []string{"n0"}},
		{Name: "d", Type: topology.LinkIX, Members: []string{"n4", "n7", "n8"}},
	}
	for name, topo := range map[string]*topology.Topology{"starter": topology.Starter(0), "mesh": mesh} {
		for _, room := range []image.Point{{20, 6}, {80, 24}, {200, 60}} {
			m := newNetMap(topo, room)
			placed := 0
			for _, row := range m.rows {
				placed += len(row)
			}
			if placed != len(topo.Routers) {
				t.Errorf("%s: %d of %d routers placed", name, placed, len(topo.Routers))
			}
			for i, n := range m.nodes {
				if !n.rect.In(image.Rectangle{Max: m.size}) {
					t.Errorf("%s at %v: %s lies outside: %v of %v", name, room, n.router.Name, n.rect, m.size)
				}
				for _, o := range m.nodes[i+1:] {
					if n.rect.Overlaps(o.rect) {
						t.Errorf("%s at %v: %s covers %s", name, room, n.router.Name, o.router.Name)
					}
				}
			}
		}
	}
	m := newNetMap(topology.Starter(0), image.Pt(80, 24))
	rank := map[string]int{}
	for _, n := range m.nodes {
		rank[n.router.Name] = n.rank
	}
	if rank["transit1"] >= rank["r1"] || rank["rs1"] >= rank["peer1"] || rank["r1"] != rank["r2"] {
		t.Errorf("ranks %v", rank)
	}
}

func TestMapSelectsRouterByMouseAndKey(t *testing.T) {
	d := newDriver(t)
	if err := d.a.svc.CreateLab("topo", "", must(must(d.a.svc.NewTopology()).Marshal())); err != nil {
		t.Fatal(err)
	}
	d.a.changed("topo", "")
	d.a.status["topo"] = containerStatus("r1", "r2", "peer1")
	d.a.setTab(tabTopology)
	d.a.View()
	d.click(tea.MouseRight, "peer1")
	if m, ok := d.a.top().(*menu); !ok || m.title != "peer1" || !d.shows("open in browser") {
		t.Fatalf("no menu for peer1:\n%s", d.screen())
	}
	d.keys("esc", "g", "enter")
	if m, ok := d.a.top().(*menu); !ok || m.title == "peer1" {
		t.Errorf("the keyboard did not move the selection:\n%s", d.screen())
	}
}

func TestLogView(t *testing.T) {
	v := newLogView(newTheme(true, nil))
	ui := bloom.New()
	draw := func() string { return ansi.Strip(ui.Render(10, 3, v.node())) }
	for range 5 {
		v.add(lineOutput, "r1  | a\tb\x1b[31mred\x1b[0m\x07 end")
	}
	if strings.ContainsAny(v.lines[0].text, "\t\x1b\x07") || v.lines[0].prefix != 6 {
		t.Errorf("got %+v", v.lines[0])
	}
	draw()
	v.scroll(ui.Frame(), -2)
	if v.following() {
		t.Error("still follows after scrolling up")
	}
	before := draw()
	v.add(lineOutput, "needle İ")
	if draw() != before {
		t.Error("new lines moved the view while reading")
	}
	v.setFilter("NEEDLE")
	if len(v.shown) != 1 || !strings.Contains(draw(), "needle") {
		t.Errorf("filter shows %d lines: %q", len(v.shown), draw())
	}
	v.setFilter("")
	v.pos = bloom.ViewportEnd
	for range maxLogLines {
		v.add(lineOutput, "x")
	}
	v.add(lineOutput, "last")
	if len(v.lines) > maxLogLines || len(v.shown) != v.buf.Len() || !strings.Contains(draw(), "last") {
		t.Errorf("%d lines, %d shown, %d in the buffer", len(v.lines), len(v.shown), v.buf.Len())
	}
	draw()
	v.scroll(ui.Frame(), -5)
	draw()
	v.scroll(ui.Frame(), 5)
	if !v.following() {
		t.Error("does not follow again at the end")
	}
}

func TestLostSessionsAreAProblem(t *testing.T) {
	d := newDriver(t)
	if err := d.a.svc.CreateLab("topo", "", must(must(d.a.svc.NewTopology()).Marshal())); err != nil {
		t.Fatal(err)
	}
	d.a.changed("topo", "")
	d.send(tea.WindowSizeMsg{Width: 170, Height: 45})
	d.a.status["topo"] = containerStatus("r1", "r2", "transit1", "peer1", "rs1")
	up := topology.Established
	sessions := []topology.Session{{Link: "core", A: "r1", B: "r2", V4: up, V6: up}, {Link: "transit", A: "r1", B: "transit1", V4: "Active", V6: up}}
	d.a.live["topo"] = &labLive{}
	d.send(liveMsg{id: "topo", live: core.Live{Sessions: sessions, Usage: map[string]engine.Usage{"transit1": {CPU: 12.4, Memory: 300 << 20}}}})
	if !d.shows("all good") {
		t.Errorf("sessions need time after the start:\n%s", d.screen())
	}
	d.a.live["topo"].down = time.Now().Add(-time.Minute)
	if !d.shows("1 BGP session down") || !d.shows("300 MiB") {
		t.Errorf("got:\n%s", d.screen())
	}
	d.click(tea.MouseLeft, " Problems ")
	if !d.shows("IPv4 Active") || !d.shows("12%, 300 MiB") {
		t.Errorf("the router does not show its session:\n%s", d.screen())
	}
	states := d.a.topo.net.linkStates(sessions)
	for i, e := range d.a.topo.net.edges {
		want := map[string]linkState{topology.LinkIBGP: linkUp, topology.LinkTransit: linkPartial}[e.kind]
		if states[i] != want {
			t.Errorf("%s link: got %v, want %v", e.kind, states[i], want)
		}
	}
}

func TestRouterDetailsCanBeHidden(t *testing.T) {
	d := newDriver(t)
	if err := d.a.svc.CreateLab("topo", "", must(must(d.a.svc.NewTopology()).Marshal())); err != nil {
		t.Fatal(err)
	}
	d.a.changed("topo", "")
	d.send(tea.WindowSizeMsg{Width: 170, Height: 45})
	d.a.toasts = nil // covers the button
	d.a.setTab(tabTopology)
	d.a.View()
	narrow := d.a.topo.room.X
	d.click(tea.MouseLeft, "hide details")
	if d.shows("SESSIONS") || d.a.topo.room.X <= narrow {
		t.Errorf("the details still take room:\n%s", d.screen())
	}
	d.a.reload()
	if d.shows("SESSIONS") {
		t.Error("the choice is lost after a reload")
	}
	d.keys("i")
	if !d.shows("SESSIONS") || d.a.topo.room.X != narrow {
		t.Errorf("the details did not come back:\n%s", d.screen())
	}
}

func TestOverviewMapStandsStill(t *testing.T) {
	d := newDriver(t)
	if err := d.a.svc.CreateLab("topo", "", must(must(d.a.svc.NewTopology()).Marshal())); err != nil {
		t.Fatal(err)
	}
	d.a.changed("topo", "")
	d.send(tea.WindowSizeMsg{Width: 170, Height: 45})
	d.a.status["topo"] = containerStatus("r1", "r2")
	d.a.live["topo"] = &labLive{Live: core.Live{Sessions: []topology.Session{{Link: "core", A: "r1", B: "r2", V4: topology.Established}}}}
	d.a.fx.splash.Hide()
	d.a.View()
	if !d.a.mapVisible() || d.a.endless() {
		t.Error("the overview must show the map without animating it")
	}
	d.a.setTab(tabTopology)
	d.a.View()
	if !d.a.endless() {
		t.Error("the tab shows established sessions as motion")
	}
}

func TestStoppedOverviewUsesWords(t *testing.T) {
	d := newDriver(t, shellLab(t, nil))
	d.send(tea.WindowSizeMsg{Width: 170, Height: 45})
	d.a.gotStatus(statusMsg{id: "a-lab", seq: 1 << 30, st: engine.Status{State: engine.StateStopped}})
	for _, want := range []string{"none running", "no containers", "no load", "all good"} {
		if !d.shows(want) {
			t.Errorf("%q is missing:\n%s", want, d.screen())
		}
	}
}
