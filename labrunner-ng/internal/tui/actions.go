package tui

import (
	"cmp"
	"errors"
	"image"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/browser"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/config"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/core"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/editor"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/engine"
)

// workMsg hands the result of background work back to the UI goroutine.
type workMsg func() tea.Cmd

var standardItems = []menuItem{
	{key: "u", label: "up", desc: "Start the lab"},
	{key: "d", label: "down", desc: "Stop it and remove its containers"},
	{key: "r", label: "restart", desc: "Restart the containers"},
	{key: "b", label: "build", desc: "Build the images"},
	{key: "R", label: "rebuild", desc: "Stop, build and start"},
}

// labItems is everything that can be done with a lab. The same list serves the
// menu and the direct keys.
func (a *app) labItems(lab config.Lab) []menuItem {
	var items []menuItem
	run := func(action string, args ...string) func() tea.Cmd {
		return func() tea.Cmd { return a.start(core.Request{Lab: lab.ID, Action: action, Args: args}) }
	}
	if a.running(lab.ID) {
		items = append(items, menuItem{key: "x", label: "stop action", desc: "Stop " + a.jobs[lab.ID].req.Action, danger: true, run: func() tea.Cmd { return a.cancelJob(lab.ID) }})
	}
	for _, item := range standardItems {
		if lab.Actions[item.label].Kind != config.KindNone {
			item.run = run(item.label)
			items = append(items, item)
		}
	}
	if lab.Actions["down"].Kind == config.KindCompose {
		items = append(items, menuItem{key: "D", label: "down and delete data", desc: "Also delete all volumes", danger: true, run: run("down", "--volumes")})
	}
	for _, name := range slices.Sorted(maps.Keys(lab.Actions)) {
		if !slices.Contains(config.StandardActions, name) && lab.Actions[name].Kind != config.KindNone {
			items = append(items, menuItem{label: name, desc: "Own action", run: run(name)})
		}
	}
	if len(a.webContainers(lab.ID)) > 0 {
		items = append(items, menuItem{key: "w", label: "open in browser", desc: "Web interfaces of the lab", run: func() tea.Cmd { return a.chooseWeb(lab) }})
	}
	items = append(items, menuItem{key: "o", label: "run with options", desc: "Extra arguments and variables", run: func() tea.Cmd { return a.openForm(a.runForm(lab)) }})
	if lab.Topology != "" {
		items = append(items, menuItem{key: "t", label: "edit topology", desc: "Routers, links and routes", run: func() tea.Cmd { return a.openTopology(lab.ID) }})
	}
	items = append(items,
		menuItem{key: "e", label: "edit settings", desc: "Name, engine, files, variables, Birdy-ng", run: func() tea.Cmd { return a.openForm(a.labForm(lab)) }},
		menuItem{key: "E", label: "edit definition", desc: "Everything including actions, in $EDITOR", run: func() tea.Cmd { return a.editLab(lab) }},
	)
	if lab.Builtin {
		items = append(items, menuItem{label: "reset", desc: "Back to the shipped settings and files", danger: true, run: func() tea.Cmd {
			a.confirm("Reset "+lab.ID+"?", "Settings and files return to their shipped state. Changed files are kept as .bak.", "Reset", true, func() tea.Cmd {
				return a.background(func() (after, error) {
					err := a.svc.RestoreLab(lab.ID)
					return func() tea.Cmd { return a.changed(lab.ID, lab.ID+" was reset") }, err
				})
			})
			return nil
		}})
	}
	return append(items, menuItem{key: "delete", label: "remove from list", desc: "Files, containers and volumes stay", danger: true, run: func() tea.Cmd { return a.removeLab(lab) }})
}

func (a *app) removeLab(lab config.Lab) tea.Cmd {
	if a.running(lab.ID) {
		return a.toast(toastWarn, lab.ID+" is still busy")
	}
	body := "Only the entry disappears. Files, containers and volumes stay as they are."
	if lab.Builtin {
		body += " A built-in lab comes back through a, then \"Restore a built-in lab\"."
	}
	if st := a.status[lab.ID]; st != nil && st.Running > 0 {
		body += "\n\nThe lab is still running. Stop it first unless you want to manage its containers yourself."
	}
	a.confirm("Remove "+lab.ID+"?", body, "Remove", true, func() tea.Cmd {
		return a.background(func() (after, error) {
			err := a.svc.RemoveLab(lab.ID)
			return func() tea.Cmd { delete(a.jobs, lab.ID); return a.changed("", lab.ID+" was removed") }, err
		})
	})
	return nil
}

func (a *app) background(work func() (after, error)) tea.Cmd {
	return func() tea.Msg {
		then, err := work()
		return workMsg(func() tea.Cmd {
			if err != nil {
				a.showError("That did not work", err)
				return nil
			}
			return then()
		})
	}
}

func (a *app) addMenu() *menu {
	d := &menu{title: "Add a lab", items: []menuItem{
		{key: "n", label: "New BGP lab", desc: "Create routers and links yourself", run: func() tea.Cmd { return a.openForm(a.newLabForm()) }},
		{key: "c", label: "Existing Compose files", desc: "Manage a stack you already have", run: func() tea.Cmd { return a.openForm(a.findForm()) }},
		{key: "i", label: "Import from labrunner", desc: "Take over labs from an old labrunner.yml", run: func() tea.Cmd { return a.openForm(a.importForm()) }},
	}}
	for _, lab := range a.svc.Labs(true) {
		if lab.Hidden {
			d.items = append(d.items, menuItem{label: "Restore a built-in lab", desc: lab.Label, run: func() tea.Cmd {
				return a.background(func() (after, error) {
					err := a.svc.RestoreLab(lab.ID)
					return func() tea.Cmd { return a.changed(lab.ID, lab.ID+" is back") }, err
				})
			}})
		}
	}
	return d
}

func (a *app) selectedContainer() (engine.Container, bool) {
	st := a.status[a.selected]
	if st == nil || a.container >= len(st.Containers) {
		return engine.Container{}, false
	}
	return st.Containers[a.container], true
}

// focusedContainer is the one that belongs to the selection on the current tab.
func (a *app) focusedContainer() (engine.Container, bool) {
	if a.tab != tabTopology {
		return a.selectedContainer()
	}
	st := a.status[a.selected]
	if st == nil || a.topo.net == nil {
		return engine.Container{}, false
	}
	name := a.topo.net.nodes[a.topo.router()].router.Name
	i := slices.IndexFunc(st.Containers, func(c engine.Container) bool { return c.Service == name })
	if i < 0 {
		return engine.Container{}, false
	}
	return st.Containers[i], true
}

func (a *app) labMenu(lab config.Lab, at *image.Point) {
	a.push(&menu{title: lab.Label, items: a.labItems(lab), at: at})
}

func (a *app) containerMenu(at *image.Point) {
	if c, ok := a.selectedContainer(); ok {
		a.push(&menu{title: c.Service, items: a.containerItems(c), at: at})
	}
}

// routerMenu opens at the pointer, or in the middle for a point off screen.
func (a *app) routerMenu(p image.Point) {
	lab, ok := a.current()
	if !ok || a.topo.net == nil {
		return
	}
	d := &menu{title: a.topo.net.nodes[a.topo.router()].router.Name}
	if p.X >= 0 {
		d.at = &p
	}
	if c, ok := a.focusedContainer(); ok {
		d.items = a.containerItems(c)
	} else {
		d.items = append(d.items, menuItem{key: "u", label: "up", desc: "Start the lab", run: func() tea.Cmd {
			return a.start(core.Request{Lab: lab.ID, Action: "up"})
		}})
	}
	d.items = append(d.items, menuItem{key: "t", label: "edit topology", desc: "Routers, links and routes", run: func() tea.Cmd { return a.openTopology(lab.ID) }})
	a.push(d)
}

func (a *app) containerItems(c engine.Container) []menuItem {
	lab, _ := a.current()
	var items []menuItem
	if c.State == "running" && c.Published() {
		items = append(items, menuItem{key: "w", label: "open in browser", desc: ports(c), run: func() tea.Cmd { return a.openWeb(c) }})
	}
	items = append(items, menuItem{key: "l", label: "logs", desc: "Show only this container", run: func() tea.Cmd { a.showLogs(c.Service); return nil }})
	if lab.Actions["restart"].Kind == config.KindCompose {
		items = append(items, menuItem{key: "r", label: "restart", desc: "Restart only this container", run: func() tea.Cmd {
			return a.start(core.Request{Lab: lab.ID, Action: "restart", Args: []string{c.Service}})
		}})
	}
	return append(items, menuItem{key: "y", label: "copy name", desc: c.Name, run: func() tea.Cmd {
		return tea.Batch(tea.SetClipboard(c.Name), a.toast(toastOK, "Copied "+c.Name))
	}})
}

const centralUI = "birdy-ui"

// webContainers lists what may have a web interface, the central one first.
func (a *app) webContainers(id string) []engine.Container {
	st := a.status[id]
	if st == nil {
		return nil
	}
	var out []engine.Container
	for _, c := range st.Containers {
		if c.State == "running" && c.Published() {
			out = append(out, c)
		}
	}
	slices.SortStableFunc(out, func(x, y engine.Container) int {
		rank := map[bool]int{true: 0, false: 1}
		return cmp.Compare(rank[x.Service == centralUI], rank[y.Service == centralUI])
	})
	return out
}

func (a *app) chooseWeb(lab config.Lab) tea.Cmd {
	found := a.webContainers(lab.ID)
	if len(found) == 1 {
		return a.openWeb(found[0])
	}
	d := &menu{title: "Open in browser"}
	for _, c := range found {
		d.items = append(d.items, menuItem{label: c.Service, desc: ports(c), run: func() tea.Cmd { return a.openWeb(c) }})
	}
	a.push(d)
	return nil
}

func (a *app) openWeb(c engine.Container) tea.Cmd {
	lab := a.selected
	return a.background(func() (after, error) {
		urls, err := a.svc.WebURLs(a.ctx, lab, c)
		return func() tea.Cmd {
			if len(urls) == 1 {
				return a.openURL(urls[0])
			}
			d := &menu{title: "Open in browser"}
			for _, u := range urls {
				d.items = append(d.items, menuItem{label: u, run: func() tea.Cmd { return a.openURL(u) }})
			}
			a.push(d)
			return nil
		}, err
	})
}

func (a *app) openURL(url string) tea.Cmd {
	switch err := a.open(url); {
	case errors.Is(err, browser.ErrNone):
		return tea.Batch(tea.SetClipboard(url), a.toast(toastInfo, "No browser here, copied "+url))
	case err != nil:
		return a.toast(toastBad, err.Error())
	}
	return a.toast(toastOK, "Opened "+url)
}

func (a *app) serviceMenu() {
	st := a.status[a.selected]
	if st == nil || len(st.Containers) == 0 {
		return
	}
	d := &menu{title: "Show logs of", items: []menuItem{{label: "all services", run: func() tea.Cmd { a.showLogs(""); return nil }}}}
	for _, c := range st.Containers {
		if c.Service == a.service {
			d.cursor = len(d.items)
		}
		d.items = append(d.items, menuItem{label: c.Service, desc: c.Status, run: func() tea.Cmd { a.showLogs(c.Service); return nil }})
	}
	a.push(d)
}

func (a *app) help() *message {
	return &message{title: "Keys", choices: []choice{{label: "Close"}}, body: `Moving around
  ↑ ↓        move, scroll
  tab        switch between the lab list with its overview and the details
  ← →        previous or next tab
  1 2 3 4    open a tab directly
  pgup pgdn  scroll the details
  mouse      click, scroll, right click for a menu

Labs
  enter      menu with everything a lab can do
  u d r      up, down, restart
  b R        build, rebuild
  D          down and delete all volumes
  o          run an action with extra arguments or variables
  w          open a web interface in the browser
  x          stop the running action
  e          edit the settings
  t          edit the topology
  E          edit the whole definition in $EDITOR
  delete     remove the lab from the list

Topology
  ↑ ↓        choose a router
  enter      menu of the router
  w          open its web interface
  v          switch between map and list
  i          hide or show the router details
  mouse      drag moves the map

Logs and output
  /          show only lines with a text
  f          follow new lines
  s          choose a service
  y          copy the selection, or all shown lines
  mouse      drag selects text, ctrl+c copies it
  g G        first or last line

General
  a          add a lab
  B          choose where Birdy-ng comes from
  C          edit the configuration file in $EDITOR
  ctrl+r     read the configuration again
  q          quit

Status
  ● running   ◐ partly running or starting   ▲ unhealthy   ○ stopped   ? unknown`}
}

// externalEdit is one round trip through the user's editor.
type externalEdit struct {
	path     string
	original string
	save     func([]byte) (after, error)
}

type editedMsg struct {
	edit *externalEdit
	err  error
}

func (a *app) edit(data []byte, save func([]byte) (after, error)) tea.Cmd {
	dir, err := os.MkdirTemp("", "labrunner-ng-")
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, "edit.yml"), data, 0o600)
	}
	if err != nil {
		a.showError("Cannot open the editor", err)
		return nil
	}
	return a.runEditor(&externalEdit{path: filepath.Join(dir, "edit.yml"), original: string(data), save: save})
}

func (e *externalEdit) discard() { _ = os.RemoveAll(filepath.Dir(e.path)) }

func (a *app) runEditor(e *externalEdit) tea.Cmd {
	argv := editor.Command()
	if argv == nil {
		e.discard()
		a.showError("Cannot open the editor", errors.New("no editor found, set $EDITOR"))
		return nil
	}
	return tea.ExecProcess(exec.Command(argv[0], append(argv[1:], e.path)...), func(err error) tea.Msg { return editedMsg{e, err} })
}

func (a *app) edited(msg editedMsg) tea.Cmd {
	e := msg.edit
	data, err := os.ReadFile(e.path)
	if err = errors.Join(msg.err, err); err != nil {
		e.discard()
		a.showError("The editor failed", err)
		return nil
	}
	if string(data) == e.original {
		e.discard()
		return a.toast(toastInfo, "No changes")
	}
	then, err := e.save(data)
	if err != nil {
		a.push(&message{title: "Not saved", body: err.Error(), bad: true, choices: []choice{
			{label: "Edit again", run: func() tea.Cmd { return a.runEditor(e) }},
			{label: "Discard changes", danger: true, run: func() tea.Cmd { e.discard(); return nil }},
		}})
		return nil
	}
	e.discard()
	return then()
}

func (a *app) editLab(lab config.Lab) tea.Cmd {
	data, err := config.MarshalLab(lab)
	if err != nil {
		a.showError("Cannot edit "+lab.ID, err)
		return nil
	}
	return a.edit(data, func(edited []byte) (after, error) {
		changed, err := config.UnmarshalLab(edited, lab.ID, lab.Builtin)
		if err != nil {
			return nil, err
		}
		return func() tea.Cmd { return a.changed(lab.ID, "Saved "+lab.ID) }, a.svc.UpdateLab(changed)
	})
}

func (a *app) editConfig() tea.Cmd {
	data, err := os.ReadFile(a.svc.ConfigPath())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		a.showError("Cannot read the configuration", err)
		return nil
	}
	return a.edit(data, func(edited []byte) (after, error) {
		if err := core.ReplaceConfig(a.svc.ConfigPath(), edited); err != nil {
			return nil, err
		}
		return func() tea.Cmd { return a.changed("", "Saved the configuration") }, a.svc.Reload()
	})
}
