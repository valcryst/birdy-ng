// Package core is the single entry point for every frontend.
package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/birdy"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/config"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/discovery"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/engine"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/feed"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/labs"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/runner"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/topology"
)

var (
	ErrBusy    = errors.New("another action is still running for this lab")
	ErrNoBirdy = birdy.ErrNotConfigured
)

// Service is safe for concurrent use.
type Service struct {
	path      string
	dataDir   string
	templates map[string][]byte

	mu   sync.Mutex
	cfg  *config.Config
	busy map[string]bool
}

func New(configPath, dataDir string) (*Service, error) {
	s := &Service{path: configPath, dataDir: dataDir, templates: labs.Templates(), busy: map[string]bool{}}
	return s, s.Reload()
}

// DefaultDataDir follows the XDG base directory rules.
func DefaultDataDir() (string, error) {
	if dir := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "labrunner-ng"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "labrunner-ng"), nil
}

func (s *Service) ConfigPath() string { return s.path }

// Reload reads the file again. On error the last valid configuration stays.
func (s *Service) Reload() error {
	cfg, err := config.Load(s.path, s.templates)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.cfg = cfg
	s.mu.Unlock()
	return nil
}

func (s *Service) config() *config.Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// Labs returns the visible labs by ID, with hidden ones if all is set.
func (s *Service) Labs(all bool) []config.Lab {
	cfg := s.config()
	var out []config.Lab
	for _, id := range slices.Sorted(maps.Keys(cfg.Labs)) {
		if lab := cfg.Labs[id]; all || !lab.Hidden {
			out = append(out, lab)
		}
	}
	return out
}

func (s *Service) Lab(id string) (config.Lab, error) {
	lab, ok := s.config().Labs[id]
	if !ok {
		return lab, fmt.Errorf("unknown lab %q", id)
	}
	return lab, nil
}

// Root is the folder relative lab paths refer to.
func (s *Service) Root(lab config.Lab) string {
	if lab.Root != "" {
		return s.config().ResolvePath(lab.Root)
	}
	return filepath.Join(s.dataDir, "labs", lab.ID)
}

func (s *Service) Birdy(lab *config.Lab) config.Birdy {
	if lab == nil {
		lab = &config.Lab{}
	}
	return s.config().BirdyFor(*lab)
}

func (s *Service) target(lab config.Lab, env map[string]string) *engine.Target {
	return engine.NewTarget(s.config(), lab, s.Root(lab), env)
}

func (s *Service) Status(ctx context.Context, id string) (engine.Status, error) {
	lab, err := s.Lab(id)
	if err != nil {
		return engine.Status{}, err
	}
	return s.target(lab, nil).Status(ctx), nil
}

// Live is what changes all the time in a running lab.
type Live struct {
	// Usage is by service.
	Usage    map[string]engine.Usage `json:"usage"`
	Sessions []topology.Session      `json:"sessions"`
}

// With a remote context every engine call can be a connection of its own.
const maxCalls = 4

// Live asks the running containers in st. What cannot be found out is missing
// in the result, the error says why.
func (s *Service) Live(ctx context.Context, id string, st engine.Status) (Live, error) {
	lab, err := s.Lab(id)
	if err != nil {
		return Live{}, err
	}
	target := s.target(lab, nil)
	live := Live{Usage: map[string]engine.Usage{}}
	names, services := map[string]string{}, map[string]string{}
	for _, c := range st.Containers {
		if c.State == "running" {
			names[c.Service], services[c.Name] = c.Name, c.Service
		}
	}

	var wg sync.WaitGroup
	var usageErr, topoErr error
	wg.Go(func() {
		var usage map[string]engine.Usage
		usage, usageErr = target.Usage(ctx, slices.Sorted(maps.Keys(services)))
		for name, u := range usage {
			live.Usage[services[name]] = u
		}
	})
	if lab.Topology != "" {
		live.Sessions, topoErr = s.sessions(ctx, target, id, names)
	}
	wg.Wait()
	return live, errors.Join(usageErr, topoErr)
}

func (s *Service) sessions(ctx context.Context, target *engine.Target, id string, names map[string]string) ([]topology.Session, error) {
	text, err := s.TopologyText(id)
	if err != nil {
		return nil, err
	}
	topo, err := topology.Parse(text)
	if err != nil {
		return nil, err
	}
	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		states = map[string]map[string]string{}
		slots  = make(chan struct{}, maxCalls)
	)
	for _, r := range topo.Routers {
		if names[r.Name] == "" {
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			// BIRD does not answer yet right after the start, the session is then
			// unknown.
			if bgp, err := target.BGPStates(ctx, names[r.Name]); err == nil {
				mu.Lock()
				states[r.Name] = bgp
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return topo.Sessions(states), nil
}

// WebURLs returns the addresses under which a container's web interfaces can
// be opened from this machine.
func (s *Service) WebURLs(ctx context.Context, id string, c engine.Container) ([]string, error) {
	lab, err := s.Lab(id)
	if err != nil {
		return nil, err
	}
	return s.target(lab, nil).WebURLs(ctx, c)
}

type Request struct {
	Lab    string
	Action string
	Args   []string
	Env    map[string]string
	Attach bool
}

// Plan resolves a request into steps without starting anything. Files of
// built-in labs are unpacked, since the steps refer to them.
func (s *Service) Plan(req Request) ([]runner.Step, error) {
	lab, err := s.Lab(req.Lab)
	if err != nil {
		return nil, err
	}
	action, ok := lab.Actions[req.Action]
	if !ok {
		return nil, fmt.Errorf("lab %s has no action %q", lab.ID, req.Action)
	}
	if len(req.Args) > 0 && action.Kind == config.KindSequence {
		return nil, fmt.Errorf("action %q is a sequence and takes no extra arguments", req.Action)
	}
	if _, err := s.prepare(lab, false); err != nil {
		return nil, err
	}
	return s.plan(s.target(lab, req.Env), req.Action, req, nil)
}

func (s *Service) plan(t *engine.Target, name string, req Request, layers []map[string]string) ([]runner.Step, error) {
	a := t.Lab.Actions[name]
	var steps []runner.Step
	if a.Birdy {
		step, err := birdy.Step(t)
		if err != nil {
			return nil, err
		}
		steps = append(steps, step)
		if step, err = s.feedStep(t.Lab); err != nil {
			return nil, err
		} else if step.Func != nil {
			steps = append(steps, step)
		}
	}
	if a.Kind == config.KindSequence {
		inner := append(slices.Clone(layers), a.Env)
		for _, step := range a.Steps {
			sub, err := s.plan(t, step, req, inner)
			if err != nil {
				return nil, err
			}
			steps = append(steps, sub...)
		}
		return steps, nil
	}
	if a.Kind == config.KindNone {
		return nil, fmt.Errorf("action %q is disabled for lab %s", name, t.Lab.ID)
	}
	cmd, err := t.Build(a, layers, req.Args, req.Attach)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	steps = append(steps, runner.Step{Name: name, Command: cmd})
	if name == "down" && t.Lab.Topology != "" {
		// Compose only knows the networks in the current file. The network of a
		// renamed or removed link would stay and block its address range.
		prune := config.Action{Kind: config.KindEngine, Args: []string{"network", "prune", "--force", "--filter", "label=com.docker.compose.project=" + t.Project}}
		cmd, err := t.Build(prune, nil, nil, req.Attach)
		if err != nil {
			return nil, err
		}
		steps = append(steps, runner.Step{Name: "networks", Command: cmd})
	}
	return steps, nil
}

// RemovesVolumes tells frontends to ask before the request deletes lab data.
func (s *Service) RemovesVolumes(req Request) bool {
	lab, err := s.Lab(req.Lab)
	if err != nil {
		return false
	}
	isVolumeFlag := func(arg string) bool { return arg == "-v" || arg == "--volumes" }
	var check func(name string) bool
	check = func(name string) bool {
		a := lab.Actions[name]
		if a.Kind == config.KindSequence {
			return slices.ContainsFunc(a.Steps, check)
		}
		args := slices.Concat(a.Command, a.Args)
		if name == req.Action {
			args = append(args, req.Args...)
		}
		return slices.Contains(args, "down") && slices.ContainsFunc(args, isVolumeFlag)
	}
	return check(req.Action)
}

// Run executes the request. It blocks; frontends
// that stay responsive call it from a goroutine and cancel through ctx.
func (s *Service) Run(ctx context.Context, req Request, emit func(runner.Event)) error {
	lab, err := s.Lab(req.Lab)
	if err != nil {
		return err
	}
	// Reading logs changes nothing and may run next to another action.
	if req.Action != "logs" {
		s.mu.Lock()
		if s.busy[lab.ID] {
			s.mu.Unlock()
			return ErrBusy
		}
		s.busy[lab.ID] = true
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			delete(s.busy, lab.ID)
			s.mu.Unlock()
		}()
	}
	steps, err := s.Plan(req)
	if err != nil {
		return err
	}
	return runner.Run(ctx, steps, runner.Options{Attach: req.Attach}, emit)
}

// prepare brings generated and shipped files up to date. It returns the ones
// it left alone because the user changed them.
func (s *Service) prepare(lab config.Lab, overwrite bool) (kept []string, err error) {
	files, err := shippedFiles(lab)
	if err == nil && lab.Topology != "" {
		files, err = s.topologyFiles(lab, files, overwrite)
	}
	if err != nil || files == nil {
		return nil, err
	}
	return labs.Sync(files, s.Root(lab), overwrite)
}

func (s *Service) edit(change func(*config.Editor) error) error {
	ed, err := config.OpenEditor(s.path, s.templates)
	if err != nil {
		return err
	}
	if err := change(ed); err != nil {
		return err
	}
	cfg, err := ed.Save()
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.cfg = cfg
	s.mu.Unlock()
	return nil
}

// AddLabs stores new labs, all or none.
func (s *Service) AddLabs(added ...config.Lab) error {
	return s.edit(func(ed *config.Editor) error {
		for _, lab := range added {
			if _, err := s.Lab(lab.ID); err == nil {
				return fmt.Errorf("lab %q already exists", lab.ID)
			}
			if err := ed.SetLab(lab); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Service) UpdateLab(lab config.Lab) error {
	if _, err := s.Lab(lab.ID); err != nil {
		return err
	}
	return s.edit(func(ed *config.Editor) error { return ed.SetLab(lab) })
}

// RemoveLab forgets a lab. Files, containers and volumes stay. Built-in labs
// are hidden and come back with RestoreLab.
func (s *Service) RemoveLab(id string) error {
	lab, err := s.Lab(id)
	if err != nil {
		return err
	}
	if lab.Builtin {
		lab.Hidden = true
		return s.UpdateLab(lab)
	}
	return s.edit(func(ed *config.Editor) error { ed.RemoveLab(id); return nil })
}

// RestoreLab resets a built-in lab to its shipped definition and files.
func (s *Service) RestoreLab(id string) error {
	lab, err := s.Lab(id)
	if err != nil {
		return err
	}
	if !lab.Builtin {
		return fmt.Errorf("lab %q is not a built-in lab", id)
	}
	if err := s.edit(func(ed *config.Editor) error { ed.RemoveLab(id); return nil }); err != nil {
		return err
	}
	lab, err = s.Lab(id)
	if err != nil {
		return err
	}
	_, err = s.prepare(lab, true)
	return err
}

// SetBirdy sets the Birdy-ng origin globally, or for one lab if id is given.
func (s *Service) SetBirdy(id string, b config.Birdy) error {
	b.Source, b.Binary = absolute(b.Source), absolute(b.Binary)
	if err := birdy.Check(b); err != nil {
		return err
	}
	if id == "" {
		current := s.config().Birdy
		return s.edit(func(ed *config.Editor) error { return ed.SetBirdy(mergeBirdy(current, b)) })
	}
	lab, err := s.Lab(id)
	if err != nil {
		return err
	}
	lab.Birdy = mergeBirdy(lab.Birdy, b)
	return s.UpdateLab(lab)
}

// Dump is the route dump for routers with a feed, empty if none is set.
func (s *Service) Dump() string {
	cfg := s.config()
	return cfg.ResolvePath(cfg.Dump)
}

func (s *Service) downloadedDump() string {
	return filepath.Join(s.dataDir, "dumps", feed.Default.Name())
}

// DownloadDump fetches the default dump unless it is already there and uses it
// from now on.
func (s *Service) DownloadDump(ctx context.Context, log func(string)) (string, error) {
	target := s.downloadedDump()
	if _, err := os.Stat(target); errors.Is(err, fs.ErrNotExist) {
		log("Downloading real routes once, about 330 MB: " + feed.Default.URL)
		if err := feed.Default.Download(ctx, target, log); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	return target, s.SetDump(target)
}

func (s *Service) SetDump(path string) error {
	path = absolute(path)
	if _, err := os.Stat(path); err != nil {
		return err
	}
	return s.edit(func(ed *config.Editor) error { return ed.SetDump(path) })
}

func mergeBirdy(old, b config.Birdy) config.Birdy {
	old.Mode = b.Mode
	switch b.Mode {
	case config.BirdySource:
		old.Source = b.Source
	case config.BirdyBinary:
		old.Binary = b.Binary
	case config.BirdyImage:
		old.Image = b.Image
	}
	return old
}

func absolute(p string) string {
	if p == "" {
		return ""
	}
	// Frontends without a shell in front pass ~ through unexpanded.
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, p[1:])
		}
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

func (s *Service) Discover(dir string) ([]discovery.Candidate, error) {
	d := s.config().Discovery
	return discovery.Find(absolute(dir), d.Depth, d.Ignore)
}

// FromCompose drafts a lab from Compose files. An empty root means the folder
// of the first file.
func (s *Service) FromCompose(files []string, root string) (config.Lab, error) {
	if len(files) == 0 {
		return config.Lab{}, errors.New("no Compose file given")
	}
	abs := make([]string, len(files))
	for i, f := range files {
		abs[i] = absolute(f)
		if _, ok := discovery.Inspect(abs[i]); !ok {
			return config.Lab{}, fmt.Errorf("%s is not a Compose file", f)
		}
	}
	root = absolute(root)
	if root == "" {
		root = filepath.Dir(abs[0])
	}
	lab := config.Lab{Root: root, Project: discovery.ProjectName(abs)}
	for _, f := range abs {
		if rel, err := filepath.Rel(root, f); err == nil && !strings.HasPrefix(rel, "..") {
			f = rel
		}
		lab.ComposeFiles = append(lab.ComposeFiles, f)
	}
	lab.ID = lab.Project
	return lab, nil
}

// LegacyLabs lists what ImportLegacy would add.
func (s *Service) LegacyLabs(path string) (found []config.Lab, notes []string, err error) {
	return config.ReadLegacy(absolute(path))
}

// ImportLegacy adds the labs of a labrunner 1.x file; only limits it to some.
func (s *Service) ImportLegacy(path string, only []string) (added []config.Lab, notes []string, err error) {
	found, notes, err := s.LegacyLabs(path)
	if err != nil {
		return nil, nil, err
	}
	for _, id := range only {
		if !slices.ContainsFunc(found, func(l config.Lab) bool { return l.ID == id }) {
			return nil, nil, fmt.Errorf("%s has no lab %q", path, id)
		}
	}
	for _, lab := range found {
		if len(only) == 0 || slices.Contains(only, lab.ID) {
			added = append(added, lab)
		}
	}
	return added, notes, s.AddLabs(added...)
}

// ReplaceConfig stores an externally edited configuration if it is valid. It
// needs no Service, so a file that no longer loads can still be repaired.
func ReplaceConfig(path string, data []byte) error {
	ed, err := config.OpenReplace(path, labs.Templates())
	if err != nil {
		return err
	}
	_, err = ed.Replace(data)
	return err
}
