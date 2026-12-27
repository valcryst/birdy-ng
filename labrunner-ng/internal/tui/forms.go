package tui

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/config"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/core"
)

var engineOptions = []option{{config.EngineDocker, "Docker"}, {config.EnginePodman, "Podman"}}

// birdyFields are shared by the global setting and the lab settings.
type birdyFields struct{ mode, source, binary, image *field }

const birdyInherit = "inherit"

func newBirdyFields(b config.Birdy, inherit bool) birdyFields {
	options := []option{{config.BirdySource, "source folder"}, {config.BirdyBinary, "binary"}, {config.BirdyImage, "container image"}}
	if inherit {
		options = append([]option{{birdyInherit, "global setting"}}, options...)
	}
	f := birdyFields{mode: radioField("Birdy-ng from", b.Mode, "", options...)}
	is := func(mode string) func() bool { return func() bool { return f.mode.value() == mode } }
	f.source = pathField("Source folder", b.Source, "Checkout of birdy-ng. It is built with Go on this machine. → completes.", true).when(is(config.BirdySource))
	f.binary = pathField("Binary", b.Binary, "Linux binary for the architecture of the engine. → completes.", false).when(is(config.BirdyBinary))
	f.image = textField("Image", b.Image, "Image that contains /usr/local/bin/birdy.").when(is(config.BirdyImage))
	return f
}

func (f birdyFields) all() []*field { return []*field{f.mode, f.source, f.binary, f.image} }

func (f birdyFields) value() config.Birdy {
	b := config.Birdy{Mode: f.mode.value()}
	switch b.Mode {
	case config.BirdySource:
		b.Source = f.source.value()
	case config.BirdyBinary:
		b.Binary = f.binary.value()
	case config.BirdyImage:
		b.Image = f.image.value()
	default:
		b.Mode = ""
	}
	return b
}

func (a *app) birdyForm(labID string, then func() tea.Cmd) *form {
	f := newBirdyFields(a.svc.Birdy(nil), false)
	d := &form{title: "Where does Birdy-ng come from?", intro: "Used for every lab that has no setting of its own.", fields: f.all(), first: 1}
	d.submit = func() (func() (after, error), error) {
		b := f.value()
		return func() (after, error) {
			return func() tea.Cmd {
				cmd := a.changed(labID, "Saved")
				if then != nil {
					cmd = tea.Batch(cmd, then())
				}
				return cmd
			}, a.svc.SetBirdy(labID, b)
		}, nil
	}
	return d
}

func envText(env map[string]string) string {
	var lines []string
	for _, k := range slices.Sorted(maps.Keys(env)) {
		lines = append(lines, k+"="+env[k])
	}
	return strings.Join(lines, "\n")
}

func parseEnv(lines []string) (map[string]string, error) {
	env := map[string]string{}
	for _, l := range lines {
		k, v, ok := strings.Cut(l, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, fmt.Errorf("variables: %q is not NAME=VALUE", l)
		}
		env[strings.TrimSpace(k)] = v
	}
	return env, nil
}

func (a *app) runForm(lab config.Lab) *form {
	var options []option
	for _, name := range slices.Sorted(maps.Keys(lab.Actions)) {
		if name != "logs" && lab.Actions[name].Kind != config.KindNone {
			options = append(options, option{name, name})
		}
	}
	action := radioField("Action", "up", "", options...)
	args := areaField("Arguments", "", "One per line, added to the end of the command.", 3).
		when(func() bool { return lab.Actions[action.value()].Kind != config.KindSequence })
	env := areaField("Variables", "", "NAME=VALUE, one per line, only for this run.", 3)
	d := &form{title: "Run with options: " + lab.ID, fields: []*field{action, args, env}, submitLabel: "Run"}
	d.submit = func() (func() (after, error), error) {
		vars, err := parseEnv(env.lines())
		if err != nil {
			return nil, fieldError{env, err.Error()}
		}
		req := core.Request{Lab: lab.ID, Action: action.value(), Env: vars}
		if args.shown() {
			req.Args = args.lines()
		}
		return func() (after, error) { return func() tea.Cmd { return a.start(req) }, nil }, nil
	}
	return d
}

func (a *app) labForm(lab config.Lab) *form {
	label := textField("Name", lab.Label, "")
	desc := textField("Description", lab.Description, "")
	engine := radioField("Engine", lab.Engine, "", engineOptions...)
	context := textField("Context", lab.Context, "Docker context or Podman connection. Empty means this machine.")
	sudo := toggleField("Use sudo", lab.Sudo, "For Podman with root rights.").when(func() bool { return engine.value() == config.EnginePodman })
	project := textField("Project", lab.Project, "Compose project name. After a change, existing containers no longer belong to the lab.")
	root := pathField("Folder", lab.Root, "Relative paths of the lab refer to it. → completes.", true).when(func() bool { return !lab.Builtin && lab.Topology == "" })
	files := areaField("Compose files", strings.Join(lab.ComposeFiles, "\n"), "One per line. Later files override earlier ones.", max(len(lab.ComposeFiles), 2)).when(func() bool { return lab.Topology == "" })
	env := areaField("Variables", envText(lab.Env), "NAME=VALUE, one per line.", min(max(len(lab.Env), 3), 8))
	own := lab.Birdy
	if own.Mode == "" {
		own.Mode = birdyInherit
	}
	birdy := newBirdyFields(own, true)
	d := &form{title: "Settings: " + lab.ID, fields: append([]*field{label, desc, engine, context, sudo, project, root, files, env}, birdy.all()...)}
	d.submit = func() (func() (after, error), error) {
		vars, err := parseEnv(env.lines())
		if err != nil {
			return nil, fieldError{env, err.Error()}
		}
		// Actions may have changed in the meantime, only the shown fields count.
		current, err := a.svc.Lab(lab.ID)
		if err != nil {
			return nil, err
		}
		current.Label, current.Description = label.value(), desc.value()
		current.Engine, current.Context, current.Sudo = engine.value(), context.value(), sudo.shown() && sudo.on
		current.Project, current.Env = project.value(), vars
		if root.shown() {
			current.Root = root.value()
		}
		if files.shown() {
			current.ComposeFiles = files.lines()
		}
		origin := birdy.value()
		current.Birdy = config.Birdy{Stage: current.Birdy.Stage}
		return func() (after, error) {
			err := a.svc.UpdateLab(current)
			if err == nil && origin.Mode != "" {
				err = a.svc.SetBirdy(lab.ID, origin)
			}
			return func() tea.Cmd { return a.changed(lab.ID, "Saved "+lab.ID) }, err
		}, nil
	}
	return d
}

func (a *app) newLabForm() *form {
	id := textField("ID", "", "Short name for files and containers: lowercase letters, digits, - and _.")
	label := textField("Name", "", "Shown in the list. Optional.")
	from := radioField("Start with", "starter", "", option{"starter", "small example network"}, option{"file", "topology file"})
	file := pathField("File", "", "Topology in YAML. → completes.", false).when(func() bool { return from.value() == "file" })
	d := &form{title: "New BGP lab", intro: "The example has two own routers, a transit provider and an exchange. You adapt it in the next step.",
		fields: []*field{id, label, from, file}, submitLabel: "Create"}
	d.submit = func() (func() (after, error), error) {
		name, title, path := id.value(), label.value(), ""
		if err := config.ValidID(name); err != nil {
			return nil, fieldError{id, err.Error()}
		}
		if file.shown() {
			if path = expandHome(file.value()); path == "" {
				return nil, fieldError{file, "choose a topology file"}
			}
		}
		return func() (after, error) {
			var text []byte
			var err error
			if path != "" {
				text, err = os.ReadFile(path)
			} else {
				topo, draftErr := a.svc.NewTopology()
				if draftErr != nil {
					return nil, draftErr
				}
				text, err = topo.Marshal()
			}
			if err == nil {
				err = a.svc.CreateLab(name, title, text)
			}
			return func() tea.Cmd { return tea.Batch(a.changed(name, "Created "+name), a.openTopology(name)) }, err
		}, nil
	}
	return d
}

func expandHome(p string) string {
	if dir, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, "~/") {
		return dir + p[1:]
	}
	return p
}

func (a *app) findForm() *form {
	start, _ := os.Getwd()
	path := pathField("Search in", home(start)+"/", "Folder with your Compose files, or one file. → completes.", false)
	d := &form{title: "Existing Compose files", fields: []*field{path}, submitLabel: "Search"}
	d.submit = func() (func() (after, error), error) {
		dir := path.value()
		return func() (after, error) {
			found, err := a.svc.Discover(dir)
			if err != nil {
				return nil, err
			}
			if len(found) == 0 {
				return nil, fmt.Errorf("no Compose file found in %s", dir)
			}
			options := make([]option, len(found))
			for i, c := range found {
				options[i] = option{c.Path, fmt.Sprintf("%s (%d services)", home(c.Path), len(c.Services))}
			}
			return func() tea.Cmd { return a.openForm(a.composeForm(options)) }, nil
		}, nil
	}
	return d
}

func (a *app) composeForm(options []option) *form {
	var first []string
	if len(options) == 1 {
		first = []string{options[0].value}
	}
	files := multiField("Compose files", first, "space selects. The numbers show the order, later files override earlier ones.", options...)
	files.ordered = true
	id := textField("ID", "", "Empty: the Compose project name.")
	label := textField("Name", "", "Shown in the list. Optional.")
	root := pathField("Folder", "", "Relative paths of the lab refer to it. Empty: folder of the first file.", true)
	project := textField("Project", "", "Compose project name. Empty: like docker compose chooses it.")
	engine := radioField("Engine", "", "", append([]option{{"", "default"}}, engineOptions...)...)
	context := textField("Context", "", "Docker context or Podman connection.").when(func() bool { return engine.value() != "" })
	d := &form{title: "Add a Compose lab", fields: []*field{files, id, label, root, project, engine, context}, submitLabel: "Add"}
	d.submit = func() (func() (after, error), error) {
		if len(files.picked) == 0 {
			return nil, fieldError{files, "select at least one Compose file with space"}
		}
		lab, err := a.svc.FromCompose(files.picked, root.value())
		if err != nil {
			return nil, err
		}
		lab.Label, lab.Engine = label.value(), engine.value()
		if context.shown() {
			lab.Context = context.value()
		}
		if v := id.value(); v != "" {
			lab.ID = v
		}
		if v := project.value(); v != "" {
			lab.Project = v
		}
		return func() (after, error) {
			return func() tea.Cmd { return a.changed(lab.ID, "Added "+lab.ID) }, a.svc.AddLabs(lab)
		}, nil
	}
	return d
}

func (a *app) importForm() *form {
	path := pathField("labrunner.yml", "", "Configuration of the old labrunner. → completes.", false)
	d := &form{title: "Import from labrunner", fields: []*field{path}, submitLabel: "Read"}
	d.submit = func() (func() (after, error), error) {
		file := path.value()
		if file == "" {
			return nil, fieldError{path, "choose a file"}
		}
		return func() (after, error) {
			found, _, err := a.svc.LegacyLabs(file)
			if err != nil {
				return nil, err
			}
			var options []option
			for _, lab := range found {
				if _, err := a.svc.Lab(lab.ID); err != nil {
					options = append(options, option{lab.ID, lab.ID + "  " + lab.Label})
				}
			}
			if len(options) == 0 {
				return nil, errors.New("the file has no labs that are not in the list already")
			}
			return func() tea.Cmd { return a.openForm(a.importChoice(file, options)) }, nil
		}, nil
	}
	return d
}

func (a *app) importChoice(file string, options []option) *form {
	var all []string
	for _, o := range options {
		all = append(all, o.value)
	}
	labs := multiField("Labs", all, "space selects.", options...)
	d := &form{title: "Import from labrunner", fields: []*field{labs}, submitLabel: "Import"}
	d.submit = func() (func() (after, error), error) {
		only := slices.Clone(labs.picked)
		if len(only) == 0 {
			return nil, fieldError{labs, "select at least one lab"}
		}
		return func() (after, error) {
			added, notes, err := a.svc.ImportLegacy(file, only)
			return func() tea.Cmd {
				if len(notes) > 0 {
					a.push(&message{title: "Imported with notes", body: strings.Join(notes, "\n"), choices: []choice{{label: "Close"}}})
				}
				return a.changed(only[0], fmt.Sprintf("Imported %d labs", len(added)))
			}, err
		}, nil
	}
	return d
}
