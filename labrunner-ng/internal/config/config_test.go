package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var testBuiltins = map[string][]byte{"demo": []byte(`
label: Demo
project: demo
compose_files: [compose.yml]
env: {A: "1", B: "2"}
actions:
  build: {kind: engine, args: [build, .]}
`)}

func writeConfig(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func load(t *testing.T, path string) *Config {
	t.Helper()
	cfg, err := Load(path, testBuiltins)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func saveLab(t *testing.T, path string, lab Lab) string {
	t.Helper()
	ed, err := OpenEditor(path, testBuiltins)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.SetLab(lab); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.Save(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestMissingEmptyAndCommentOnlyFilesLoad(t *testing.T) {
	for name, path := range map[string]string{
		"missing":  filepath.Join(t.TempDir(), "none.yml"),
		"empty":    writeConfig(t, ""),
		"comments": writeConfig(t, "# nothing yet\n"),
	} {
		t.Run(name, func(t *testing.T) {
			if lab := load(t, path).Labs["demo"]; !lab.Builtin || lab.Engine != EngineDocker || lab.Actions["up"].Kind != KindCompose {
				t.Fatalf("incomplete lab: %+v", lab)
			}
		})
	}
}

func TestBuiltinStoresOnlyDifferences(t *testing.T) {
	path := writeConfig(t, "# mine\nlabs:\n  demo:\n    label: Old # why\n")
	lab := load(t, path).Labs["demo"]
	lab.Env["B"] = "3"
	delete(lab.Env, "A")
	text := saveLab(t, path, lab)
	for _, unwanted := range []string{"compose_files", "actions", "project", "engine"} {
		if strings.Contains(text, unwanted) {
			t.Errorf("template field %s was copied:\n%s", unwanted, text)
		}
	}
	if !strings.Contains(text, "# mine") {
		t.Errorf("comment lost:\n%s", text)
	}
	got := load(t, path).Labs["demo"]
	if got.Env["A"] != "" || got.Env["B"] != "3" || got.Label != "Old" {
		t.Errorf("unexpected lab: %+v", got)
	}
}

func TestSaveKeepsDefaultsUnpinned(t *testing.T) {
	path := writeConfig(t, "defaults: {context: one}\nlabs:\n  x: {root: /tmp}\n")
	text := saveLab(t, path, load(t, path).Labs["x"])
	if strings.Contains(text, "engine:") || strings.Count(text, "context") != 1 {
		t.Errorf("defaults were pinned:\n%s", text)
	}
}

func TestSaveRejectsForeignChangesAndInvalidLabs(t *testing.T) {
	path := writeConfig(t, "labs:\n  x: {root: /tmp}\n")
	ed, err := OpenEditor(path, testBuiltins)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.SetLab(Lab{ID: "y"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.Save(); err == nil {
		t.Error("lab without root was saved")
	}
	if err := ed.SetLab(Lab{ID: "y", Root: "/tmp"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("# changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.Save(); err == nil {
		t.Error("foreign change was overwritten")
	}
}

func TestValidation(t *testing.T) {
	for name, text := range map[string]string{
		"unknown field": "labs: {x: {root: /tmp, foo: 1}}",
		"unknown kind":  "labs: {x: {root: /tmp, actions: {up: {kind: magic}}}}",
		"loop":          "labs: {x: {root: /tmp, actions: {a: {kind: sequence, steps: [b]}, b: {kind: sequence, steps: [a]}}}}",
		"unknown step":  "labs: {x: {root: /tmp, actions: {a: {kind: sequence, steps: [nope]}}}}",
		"docker sudo":   "labs: {x: {root: /tmp, sudo: true}}",
		"birdy stage":   "labs: {x: {root: /tmp, actions: {build: {kind: engine, birdy: true, args: [build]}}}}",
		"birdy mode":    "birdy: {mode: guess}",
	} {
		if _, err := Load(writeConfig(t, text), testBuiltins); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
