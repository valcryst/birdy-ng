package config

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"go.yaml.in/yaml/v4"
)

type legacyFile struct {
	Root string               `yaml:"root"`
	Labs map[string]legacyLab `yaml:"labs"`
}

type legacyLab struct {
	Label        string            `yaml:"label"`
	Description  string            `yaml:"description"`
	Enabled      *bool             `yaml:"enabled"`
	Engine       string            `yaml:"engine"`
	Context      string            `yaml:"context"`
	PodmanSudo   string            `yaml:"podman_sudo"`
	PodmanLib    string            `yaml:"podman_engine_lib"`
	Project      string            `yaml:"project"`
	Workdir      string            `yaml:"workdir"`
	ComposeFiles []string          `yaml:"compose_files"`
	Env          map[string]string `yaml:"env"`
	Actions      map[string]Action `yaml:"actions"`
}

// ReadLegacy converts the labs of a labrunner 1.x file. Notes name settings
// that have no equivalent.
func ReadLegacy(path string) (labs []Lab, notes []string, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var file legacyFile
	if err := yaml.Unmarshal(data, &file); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, nil, err
	}
	root := resolve(filepath.Dir(abs), file.Root)
	for _, id := range slices.Sorted(maps.Keys(file.Labs)) {
		old := file.Labs[id]
		lab := Lab{
			ID: id, Label: old.Label, Description: old.Description,
			Hidden: old.Enabled != nil && !*old.Enabled,
			Engine: old.Engine, Context: old.Context, Project: old.Project,
			Root: resolve(root, old.Workdir), ComposeFiles: old.ComposeFiles,
			Env: old.Env, Actions: old.Actions,
		}
		setDefault(&lab.Engine, EngineDocker)
		lab.Sudo = lab.Engine == EnginePodman && old.PodmanSudo == "true"
		if lab.Engine == EnginePodman {
			// The old tool ignored context here; now it would select a connection.
			lab.Context = ""
		}
		if old.PodmanLib != "" {
			notes = append(notes, id+": podman_engine_lib is not supported, set sudo: true if needed")
		}
		// Status is no longer an action, it is read from the engine directly.
		delete(lab.Actions, "status")
		for name, a := range lab.Actions {
			if a.Kind == KindCommand && len(a.Command) > 1 && a.Command[0] == lab.Engine {
				a.Kind, a.Args, a.Command = KindEngine, append(a.Command[1:], a.Args...), nil
			}
			if len(a.Env) == 0 {
				a.Env = nil
			}
			if len(a.Args) == 0 {
				a.Args = nil
			}
			lab.Actions[name] = a
		}
		labs = append(labs, lab)
	}
	return labs, notes, nil
}
