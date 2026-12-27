package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/config"
)

func newTarget(t *testing.T, lab config.Lab) *Target {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "compose.yml"), []byte("services: {a: {}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	lab.ID, lab.Project, lab.ComposeFiles = "x", "proj", []string{"compose.yml"}
	cfg := &config.Config{Engines: config.Engines{Docker: "docker", Podman: "podman"}}
	return NewTarget(cfg, lab, root, map[string]string{"ONCE": "cli"})
}

func TestDockerContextReachesScripts(t *testing.T) {
	t.Setenv("DOCKER_HOST", "unix:///elsewhere.sock")
	target := newTarget(t, config.Lab{Engine: config.EngineDocker, Context: "remote"})
	cmd, err := target.Build(config.Action{Kind: config.KindCommand, Command: []string{"true"}}, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(cmd.Env, "DOCKER_CONTEXT=remote") {
		t.Error("DOCKER_CONTEXT is missing")
	}
	if slices.ContainsFunc(cmd.Env, func(s string) bool { return strings.HasPrefix(s, "DOCKER_HOST=") }) {
		t.Error("DOCKER_HOST would override the context")
	}
}

func TestComposeCommand(t *testing.T) {
	compose := config.Action{Kind: config.KindCompose, Args: []string{"up", "${LAB_ID}", "${UNKNOWN}"}}
	docker := newTarget(t, config.Lab{Engine: config.EngineDocker, Context: "remote", Env: map[string]string{"API_TOKEN": "hunter2", "ONCE": "lab"}})
	cmd, err := docker.Build(compose, nil, []string{"-x"}, false)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"docker", "--context", "remote", "compose", "-p", "proj", "-f", filepath.Join(docker.Root, "compose.yml"), "up", "x", "${UNKNOWN}", "-x"}
	if !slices.Equal(cmd.Args, want) {
		t.Errorf("got %q", cmd.Args)
	}
	if strings.Contains(cmd.Display, "hunter2") || !strings.Contains(cmd.Display, "ONCE=cli") {
		t.Errorf("display: %s", cmd.Display)
	}

	podman := newTarget(t, config.Lab{Engine: config.EnginePodman, Sudo: true, Env: map[string]string{"FOO": "1"}})
	cmd, err = podman.Build(compose, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Args[0] != "sudo" || cmd.Args[1] != "-n" || !strings.Contains(cmd.Args[2], "FOO") || cmd.Args[3] != "podman" {
		t.Errorf("got %q", cmd.Args)
	}
}

func TestParsePS(t *testing.T) {
	line := func(name, state, status, ports string) string {
		return strings.Join([]string{name, state, status, "img", ports, name}, "\t") + "\n"
	}
	up := line("a", "running", "Up 2 minutes (healthy)", "127.0.0.1:80->80/tcp, 179/tcp")
	for name, tc := range map[string]struct {
		out  string
		want State
	}{
		"none":      {"", StateStopped},
		"running":   {up, StateRunning},
		"init done": {up + line("i", "exited", "Exited (0) 1 minute ago", ""), StateRunning},
		"crashed":   {up + line("b", "exited", "Exited (1) 1 minute ago", ""), StatePartial},
		"unhealthy": {up + line("b", "running", "Up 1 minute (unhealthy)", ""), StateUnhealthy},
		"stopped":   {line("a", "exited", "Exited (137) 1 minute ago", ""), StateStopped},
	} {
		if got := parsePS(tc.out).State; got != tc.want {
			t.Errorf("%s: got %s, want %s", name, got, tc.want)
		}
	}
	c := parsePS(up).Containers[0]
	if c.Health != "healthy" || len(c.Ports) != 1 {
		t.Errorf("unexpected container: %+v", c)
	}
}
