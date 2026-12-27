// Package engine turns lab actions into Docker and Podman command lines and
// reads container state.
package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/config"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/discovery"
)

// Target is a lab with all paths and names resolved.
type Target struct {
	Lab     config.Lab
	Birdy   config.Birdy
	Root    string
	Project string
	Files   []string
	binary  string
	vars    map[string]string
	extra   map[string]string
}

// Command is ready to run; Display is safe to show, secrets are masked.
type Command struct {
	Args    []string
	Dir     string
	Env     []string
	Display string
}

// NewTarget resolves lab. extra holds one-off variables that win over
// everything configured.
func NewTarget(cfg *config.Config, lab config.Lab, root string, extra map[string]string) *Target {
	t := &Target{Lab: lab, Birdy: cfg.BirdyFor(lab), Root: root, extra: extra, binary: cfg.Engines.Docker}
	if lab.Engine == config.EnginePodman {
		t.binary = cfg.Engines.Podman
	}
	t.vars = map[string]string{
		"LAB_ID":       lab.ID,
		"LAB_ROOT":     root,
		"LAB_ENGINE":   t.binary,
		"LAB_CONTEXT":  lab.Context,
		"BIRDY_SOURCE": t.Birdy.Source,
		"BIRDY_BINARY": t.Birdy.Binary,
		"BIRDY_IMAGE":  t.Birdy.Image,
	}
	for _, f := range lab.ComposeFiles {
		t.Files = append(t.Files, t.path(root, f))
	}
	t.Project = lab.Project
	if t.Project == "" {
		t.Project = discovery.ProjectName(t.Files)
	}
	t.vars["LAB_PROJECT"] = t.Project
	// Empty values would hide variables of the same name from the user's shell.
	maps.DeleteFunc(t.vars, func(_, v string) bool { return v == "" })
	return t
}

var varPattern = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// expand leaves unknown variables alone: they may be meant for a shell that
// the action starts.
func expand(s string, vars map[string]string) string {
	return varPattern.ReplaceAllStringFunc(s, func(m string) string {
		if v, ok := vars[m[2:len(m)-1]]; ok {
			return v
		}
		return m
	})
}

func (t *Target) path(base, p string) string {
	p = expand(p, t.vars)
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, "~/") {
		p = filepath.Join(home, p[2:])
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	return filepath.Clean(p)
}

// env returns the variables labrunner-ng sets itself and those the user
// configured; only the latter are worth showing.
func (t *Target) env(layers ...map[string]string) (all, configured map[string]string) {
	all, configured = maps.Clone(t.vars), map[string]string{}
	for _, layer := range append([]map[string]string{t.Lab.Env}, append(layers, t.extra)...) {
		resolved := map[string]string{}
		for k, v := range layer {
			resolved[k] = expand(v, all)
		}
		maps.Copy(all, resolved)
		maps.Copy(configured, resolved)
	}
	return all, configured
}

// Base returns the engine call up to the first subcommand. sudo drops the
// environment, so the variables in keep are passed through by name.
func (t *Target) Base(interactive bool, keep []string) []string {
	if t.Lab.Engine == config.EngineDocker {
		args := []string{t.binary}
		if t.Lab.Context != "" {
			args = append(args, "--context", t.Lab.Context)
		}
		return args
	}
	var args []string
	if t.Lab.Sudo {
		args = append(args, "sudo")
		if !interactive {
			// Without a terminal a password prompt would hang forever.
			args = append(args, "-n")
		}
		if len(keep) > 0 {
			args = append(args, "--preserve-env="+strings.Join(keep, ","))
		}
	}
	args = append(args, t.binary)
	if t.Lab.Context != "" {
		args = append(args, "--connection", t.Lab.Context)
	}
	return args
}

func (t *Target) composeArgs() ([]string, error) {
	if len(t.Files) == 0 {
		return nil, errors.New("no compose_files configured")
	}
	args := []string{"compose", "-p", t.Project}
	for _, f := range t.Files {
		if _, err := os.Stat(f); err != nil {
			return nil, fmt.Errorf("compose file: %w", err)
		}
		args = append(args, "-f", f)
	}
	return args, nil
}

// Build resolves one non-sequence action. extraArgs are appended to it.
func (t *Target) Build(a config.Action, layers []map[string]string, extraArgs []string, interactive bool) (Command, error) {
	all, configured := t.env(append(slices.Clone(layers), a.Env)...)
	keep := slices.Sorted(maps.Keys(all))
	args := make([]string, 0, len(a.Args)+len(extraArgs))
	for _, arg := range a.Args {
		args = append(args, expand(arg, all))
	}
	args = append(args, extraArgs...)
	dir := t.Root
	if a.Workdir != "" {
		dir = t.path(t.Root, expand(a.Workdir, all))
	}

	var argv []string
	switch a.Kind {
	case config.KindCompose:
		compose, err := t.composeArgs()
		if err != nil {
			return Command{}, err
		}
		argv = slices.Concat(t.Base(interactive, keep), compose, args)
	case config.KindEngine:
		argv = slices.Concat(t.Base(interactive, keep), args)
	case config.KindScript:
		script := t.path(dir, expand(a.Script, all))
		if _, err := os.Stat(script); err != nil {
			return Command{}, fmt.Errorf("script: %w", err)
		}
		argv = append([]string{script}, args...)
		if info, err := os.Stat(script); err == nil && info.Mode()&0o111 == 0 {
			argv = append([]string{"bash"}, argv...)
		}
	case config.KindCommand:
		for _, arg := range a.Command {
			argv = append(argv, expand(arg, all))
		}
		argv = append(argv, args...)
	default:
		return Command{}, fmt.Errorf("action kind %q cannot be run", a.Kind)
	}
	if info, err := os.Stat(dir); err != nil {
		return Command{}, fmt.Errorf("working directory: %w", err)
	} else if !info.IsDir() {
		return Command{}, fmt.Errorf("working directory %s is not a directory", dir)
	}
	return Command{Args: argv, Dir: dir, Env: t.processEnv(all), Display: display(argv, configured)}, nil
}

func (t *Target) processEnv(all map[string]string) []string {
	env := os.Environ()
	if t.Lab.Engine == config.EngineDocker && t.Lab.Context != "" {
		// Scripts call docker themselves. DOCKER_HOST would win over
		// DOCKER_CONTEXT and send them to a different daemon.
		env = slices.DeleteFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "DOCKER_HOST=") })
		env = append(env, "DOCKER_CONTEXT="+t.Lab.Context)
	}
	if t.Lab.Engine == config.EnginePodman && t.Lab.Context != "" {
		env = append(env, "CONTAINER_CONNECTION="+t.Lab.Context)
	}
	for _, k := range slices.Sorted(maps.Keys(all)) {
		env = append(env, k+"="+all[k])
	}
	return env
}

func (t *Target) Output(ctx context.Context, args ...string) (string, error) {
	argv := append(t.Base(false, nil), args...)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("%s: %w", t.binary, ctx.Err())
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", errors.New(msg)
		}
		return "", err
	}
	return strings.TrimSpace(stdout.String()), nil
}

// Arch returns the daemon's architecture, which can differ from this machine
// with a remote context.
func (t *Target) Arch(ctx context.Context) (string, error) {
	if t.Lab.Engine == config.EnginePodman {
		return t.Output(ctx, "info", "--format", "{{.Host.Arch}}")
	}
	return t.Output(ctx, "version", "--format", "{{.Server.Arch}}")
}

var (
	secretPattern = regexp.MustCompile(`(?i)(pass|secret|token|api_?key|private)`)
	plainPattern  = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)
)

func display(argv []string, env map[string]string) string {
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(env)) {
		v := quote(env[k])
		if secretPattern.MatchString(k) {
			v = "***"
		}
		parts = append(parts, k+"="+v)
	}
	for _, a := range argv {
		if strings.HasPrefix(a, "--preserve-env=") {
			continue
		}
		parts = append(parts, quote(a))
	}
	return strings.Join(parts, " ")
}

func quote(s string) string {
	if plainPattern.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
