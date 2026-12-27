// Package config reads, validates and edits the labrunner-ng YAML file.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

const (
	EngineDocker = "docker"
	EnginePodman = "podman"

	KindCompose  = "compose"
	KindEngine   = "engine"
	KindScript   = "script"
	KindCommand  = "command"
	KindSequence = "sequence"
	KindNone     = "none"

	BirdySource = "source"
	BirdyBinary = "binary"
	BirdyImage  = "image"
)

type Config struct {
	Birdy Birdy `yaml:"birdy,omitempty"`
	// Dump is a RIPE RIS table dump, the source of routers with a feed.
	Dump      string         `yaml:"dump,omitempty"`
	Engines   Engines        `yaml:"engines,omitempty"`
	Defaults  Defaults       `yaml:"defaults,omitempty"`
	Discovery Discovery      `yaml:"discovery,omitempty"`
	Labs      map[string]Lab `yaml:"labs,omitempty"`

	Path string `yaml:"-"`
}

type Birdy struct {
	Mode   string `yaml:"mode,omitempty"`
	Source string `yaml:"source,omitempty"`
	Binary string `yaml:"binary,omitempty"`
	Image  string `yaml:"image,omitempty"`
	// Stage is where the lab's image build expects the binary, relative to the lab root.
	Stage string `yaml:"stage,omitempty"`
}

type Engines struct {
	Docker string `yaml:"docker,omitempty"`
	Podman string `yaml:"podman,omitempty"`
}

type Defaults struct {
	Engine  string `yaml:"engine,omitempty"`
	Context string `yaml:"context,omitempty"`
}

type Discovery struct {
	Depth  int      `yaml:"depth,omitempty"`
	Ignore []string `yaml:"ignore,omitempty"`
}

type Lab struct {
	Label       string `yaml:"label,omitempty"`
	Description string `yaml:"description,omitempty"`
	Hidden      bool   `yaml:"hidden,omitempty"`
	Engine      string `yaml:"engine,omitempty"`
	// Context is a Docker context or a Podman connection.
	Context string `yaml:"context,omitempty"`
	Sudo    bool   `yaml:"sudo,omitempty"`
	Project string `yaml:"project,omitempty"`
	Root    string `yaml:"root,omitempty"`
	// Topology is the file the lab's other files are generated from.
	Topology     string            `yaml:"topology,omitempty"`
	ComposeFiles []string          `yaml:"compose_files,omitempty"`
	Birdy        Birdy             `yaml:"birdy,omitempty"`
	Env          map[string]string `yaml:"env,omitempty"`
	Actions      map[string]Action `yaml:"actions,omitempty"`

	ID      string `yaml:"-"`
	Builtin bool   `yaml:"-"`
}

type Action struct {
	Kind    string   `yaml:"kind"`
	Workdir string   `yaml:"workdir,omitempty"`
	Script  string   `yaml:"script,omitempty"`
	Command []string `yaml:"command,omitempty,flow"`
	Args    []string `yaml:"args,omitempty,flow"`
	Steps   []string `yaml:"steps,omitempty,flow"`
	// Birdy requests a staged Birdy-ng binary before the action runs.
	Birdy bool              `yaml:"birdy,omitempty"`
	Env   map[string]string `yaml:"env,omitempty"`
}

// StandardActions lists the actions every lab has, in display order.
var StandardActions = []string{"up", "down", "restart", "build", "rebuild", "logs"}

var defaultActions = map[string]Action{
	"up":      {Kind: KindCompose, Args: []string{"up", "-d"}},
	"down":    {Kind: KindCompose, Args: []string{"down"}},
	"restart": {Kind: KindCompose, Args: []string{"restart"}},
	"build":   {Kind: KindCompose, Args: []string{"build"}},
	"rebuild": {Kind: KindSequence, Steps: []string{"down", "build", "up"}},
	"logs":    {Kind: KindCompose, Args: []string{"logs", "--tail", "200"}},
}

var (
	idPattern      = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	envNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "labrunner-ng", "config.yml"), nil
}

// Load reads path and overlays it on the built-in lab templates. A missing
// file is a valid, empty configuration.
func Load(path string, builtins map[string][]byte) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return parse(data, path, builtins)
}

func parse(data []byte, path string, builtins map[string][]byte) (*Config, error) {
	cfg := &Config{Path: path, Labs: map[string]Lab{}}
	if err := yamlLoad(data, cfg); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if cfg.Labs == nil {
		cfg.Labs = map[string]Lab{}
	}
	doc, err := parseDocument(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	overrides := mapValue(doc.Content[0], "labs")
	for id, raw := range builtins {
		lab, err := parseTemplate(raw)
		if err != nil {
			return nil, fmt.Errorf("built-in lab %s: %w", id, err)
		}
		if node := mapValue(overrides, id); node != nil {
			// Decoding onto the template keeps every field the user did not set.
			if err := node.Decode(&lab); err != nil {
				return nil, fmt.Errorf("%s: labs.%s: %w", path, id, err)
			}
		}
		lab.Builtin = true
		cfg.Labs[id] = lab
	}

	cfg.applyDefaults()
	var errs []error
	for _, id := range slices.Sorted(maps.Keys(cfg.Labs)) {
		lab := cfg.normalize(id, cfg.Labs[id])
		cfg.Labs[id] = lab
		if err := lab.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("labs.%s: %w", id, err))
		}
	}
	if err := cfg.validateGlobals(); err != nil {
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("%s:\n%w", path, err)
	}
	return cfg, nil
}

func parseTemplate(raw []byte) (Lab, error) {
	var lab Lab
	err := yamlLoad(raw, &lab)
	return lab, err
}

func (c *Config) applyDefaults() {
	setDefault(&c.Engines.Docker, "docker")
	setDefault(&c.Engines.Podman, "podman")
	setDefault(&c.Defaults.Engine, EngineDocker)
	if c.Discovery.Depth == 0 {
		c.Discovery.Depth = 3
	}
	if c.Discovery.Ignore == nil {
		c.Discovery.Ignore = []string{".git", "node_modules", "vendor"}
	}
}

func (c *Config) normalize(id string, lab Lab) Lab {
	lab.ID = id
	setDefault(&lab.Label, id)
	if lab.Engine == "" {
		lab.Engine = c.Defaults.Engine
		setDefault(&lab.Context, c.Defaults.Context)
	}
	if lab.Env == nil {
		lab.Env = map[string]string{}
	}
	actions := maps.Clone(defaultActions)
	maps.Copy(actions, lab.Actions)
	lab.Actions = actions
	return lab
}

func setDefault(target *string, value string) {
	if *target == "" {
		*target = value
	}
}

// BirdyFor merges the lab's Birdy settings over the global ones.
func (c *Config) BirdyFor(lab Lab) Birdy {
	b := lab.Birdy
	setDefault(&b.Source, c.Birdy.Source)
	setDefault(&b.Binary, c.Birdy.Binary)
	setDefault(&b.Image, c.Birdy.Image)
	setDefault(&b.Mode, c.Birdy.Mode)
	b.Source = c.ResolvePath(b.Source)
	b.Binary = c.ResolvePath(b.Binary)
	return b
}

// ResolvePath expands ~ and resolves relative paths against the config file.
func (c *Config) ResolvePath(p string) string {
	if p == "" {
		return ""
	}
	return resolve(filepath.Dir(c.Path), p)
}

func resolve(base, p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, p[1:])
		}
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	return filepath.Clean(p)
}

func (c *Config) validateGlobals() error {
	var errs []error
	if err := validEngine(c.Defaults.Engine); err != nil {
		errs = append(errs, fmt.Errorf("defaults.engine: %w", err))
	}
	if err := validBirdyMode(c.Birdy.Mode); err != nil {
		errs = append(errs, err)
	}
	if c.Birdy.Stage != "" {
		errs = append(errs, errors.New("birdy.stage belongs into a lab, not into the global section"))
	}
	if c.Discovery.Depth < 0 {
		errs = append(errs, errors.New("discovery.depth must not be negative"))
	}
	return errors.Join(errs...)
}

func ValidID(id string) error {
	if !idPattern.MatchString(id) {
		return fmt.Errorf("invalid lab id %q: use lowercase letters, digits, '-' and '_'", id)
	}
	return nil
}

func validEngine(e string) error {
	if e != EngineDocker && e != EnginePodman {
		return fmt.Errorf("unknown engine %q: use docker or podman", e)
	}
	return nil
}

func validBirdyMode(m string) error {
	switch m {
	case "", BirdySource, BirdyBinary, BirdyImage:
		return nil
	}
	return fmt.Errorf("birdy.mode: unknown mode %q: use source, binary or image", m)
}

// Validate checks the definition itself, not whether its files exist, so a
// lab on an unmounted disk does not make the whole configuration unusable.
func (l Lab) Validate() error {
	var errs []error
	errs = append(errs, ValidID(l.ID), validEngine(l.Engine), validBirdyMode(l.Birdy.Mode))
	if !l.Builtin && l.Root == "" {
		errs = append(errs, errors.New("root is required"))
	}
	if l.Sudo && l.Engine != EnginePodman {
		errs = append(errs, errors.New("sudo is only supported with engine podman"))
	}
	errs = append(errs, validEnv("env", l.Env))
	for _, name := range slices.Sorted(maps.Keys(l.Actions)) {
		if err := l.validateAction(name); err != nil {
			errs = append(errs, fmt.Errorf("actions.%s: %w", name, err))
		}
	}
	return errors.Join(errs...)
}

func (l Lab) validateAction(name string) error {
	if err := ValidID(name); err != nil {
		return errors.New("invalid action name")
	}
	a := l.Actions[name]
	if err := validEnv("env", a.Env); err != nil {
		return err
	}
	if a.Birdy && l.Birdy.Stage == "" {
		return errors.New("birdy: true needs birdy.stage in the lab")
	}
	switch a.Kind {
	case KindCompose, KindEngine:
		if len(a.Args) == 0 {
			return fmt.Errorf("kind %s needs args", a.Kind)
		}
	case KindScript:
		if a.Script == "" {
			return errors.New("kind script needs script")
		}
	case KindCommand:
		if len(a.Command) == 0 {
			return errors.New("kind command needs command")
		}
	case KindSequence:
		if len(a.Steps) == 0 {
			return errors.New("kind sequence needs steps")
		}
		return l.checkCycle(name, nil)
	case KindNone:
	default:
		return fmt.Errorf("unknown kind %q", a.Kind)
	}
	return nil
}

func (l Lab) checkCycle(name string, seen []string) error {
	if slices.Contains(seen, name) {
		return fmt.Errorf("sequence loops: %s", strings.Join(append(seen, name), " -> "))
	}
	a, ok := l.Actions[name]
	if !ok {
		return fmt.Errorf("unknown step %q", name)
	}
	if a.Kind != KindSequence {
		return nil
	}
	for _, step := range a.Steps {
		if err := l.checkCycle(step, append(slices.Clone(seen), name)); err != nil {
			return err
		}
	}
	return nil
}

func validEnv(field string, env map[string]string) error {
	for name := range env {
		if !envNamePattern.MatchString(name) {
			return fmt.Errorf("%s: invalid variable name %q", field, name)
		}
	}
	return nil
}

func yamlLoad(data []byte, target any) error {
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil
	}
	doc, err := parseDocument(data)
	if err != nil {
		return err
	}
	// A file holding only comments has no document to load.
	if len(doc.Content[0].Content) == 0 {
		return nil
	}
	return yaml.Load(data, target, yaml.WithKnownFields())
}
