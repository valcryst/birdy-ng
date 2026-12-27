package config

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"go.yaml.in/yaml/v4"
)

// Editor changes the file through its node tree, so comments and settings the
// change does not touch survive.
type Editor struct {
	path     string
	builtins map[string][]byte
	original []byte
	doc      *yaml.Node
}

func OpenEditor(path string, builtins map[string][]byte) (*Editor, error) {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	doc, err := parseDocument(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &Editor{path: path, builtins: builtins, original: data, doc: doc}, nil
}

// OpenReplace is OpenEditor for files that may not even parse.
func OpenReplace(path string, builtins map[string][]byte) (*Editor, error) {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return &Editor{path: path, builtins: builtins, original: data}, nil
}

// SetLab stores lab under its ID. For built-in labs only the differences to
// the shipped template are written, so later template updates still arrive.
func (e *Editor) SetLab(lab Lab) error {
	if err := ValidID(lab.ID); err != nil {
		return err
	}
	stored := lab
	stored.Actions = maps.Clone(lab.Actions)
	base := Lab{}
	if raw, ok := e.builtins[lab.ID]; ok {
		var err error
		if base, err = parseTemplate(raw); err != nil {
			return err
		}
		stored.Env = maps.Clone(lab.Env)
		if stored.Env == nil {
			stored.Env = map[string]string{}
		}
		// Overrides merge by key, so a removed key needs an explicit value.
		for name := range base.Env {
			if _, ok := stored.Env[name]; !ok {
				stored.Env[name] = ""
			}
		}
		if stored.Actions == nil {
			stored.Actions = map[string]Action{}
		}
		for name := range base.Actions {
			if _, ok := stored.Actions[name]; !ok {
				stored.Actions[name] = Action{Kind: KindNone}
			}
		}
		maps.DeleteFunc(stored.Env, func(k, v string) bool { b, ok := base.Env[k]; return ok && b == v })
	}
	maps.DeleteFunc(stored.Actions, func(name string, a Action) bool {
		if b, ok := base.Actions[name]; ok {
			return reflect.DeepEqual(a, b)
		}
		return reflect.DeepEqual(a, defaultActions[name])
	})
	if stored.Label == lab.ID {
		stored.Label = ""
	}
	// Loading fills in the defaults; writing them back would pin the lab to them.
	defaults, err := e.defaults()
	if err != nil {
		return err
	}
	if stored.Engine == defaults.Engine && stored.Context == defaults.Context {
		stored.Engine, stored.Context = "", ""
	}

	var fresh, baseNode yaml.Node
	if err := fresh.Encode(stored); err != nil {
		return err
	}
	if err := baseNode.Encode(base); err != nil {
		return err
	}
	for i := 0; i < len(fresh.Content); i += 2 {
		key := fresh.Content[i].Value
		if key == "env" || key == "actions" {
			continue
		}
		var a, b any
		if err := fresh.Content[i+1].Decode(&a); err != nil {
			return err
		}
		if node := mapValue(&baseNode, key); node != nil {
			if err := node.Decode(&b); err != nil {
				return err
			}
			if reflect.DeepEqual(a, b) {
				removeKey(&fresh, key)
				i -= 2
			}
		}
	}

	labs := ensureMap(e.doc.Content[0], "labs")
	target := ensureMap(labs, lab.ID)
	for _, key := range mapKeys(target) {
		if mapValue(&fresh, key) == nil {
			removeKey(target, key)
		}
	}
	for i := 0; i < len(fresh.Content); i += 2 {
		setKey(target, fresh.Content[i].Value, fresh.Content[i+1])
	}
	return nil
}

func (e *Editor) defaults() (Defaults, error) {
	var d Defaults
	if node := mapValue(e.doc.Content[0], "defaults"); node != nil {
		if err := node.Decode(&d); err != nil {
			return d, err
		}
	}
	setDefault(&d.Engine, EngineDocker)
	return d, nil
}

func (e *Editor) RemoveLab(id string) {
	if labs := mapValue(e.doc.Content[0], "labs"); labs != nil {
		removeKey(labs, id)
		if len(labs.Content) == 0 {
			removeKey(e.doc.Content[0], "labs")
		}
	}
}

func (e *Editor) SetBirdy(b Birdy) error {
	var node yaml.Node
	if err := node.Encode(b); err != nil {
		return err
	}
	setKey(e.doc.Content[0], "birdy", &node)
	return nil
}

func (e *Editor) SetDump(path string) error {
	var node yaml.Node
	if err := node.Encode(path); err != nil {
		return err
	}
	setKey(e.doc.Content[0], "dump", &node)
	return nil
}

// Save validates the result before it replaces the file. The previous version
// stays next to it as .bak.
func (e *Editor) Save() (*Config, error) {
	data := []byte{}
	if len(e.doc.Content[0].Content) > 0 {
		var err error
		if data, err = yaml.Dump(e.doc, yaml.WithIndent(2)); err != nil {
			return nil, err
		}
	}
	return e.write(data)
}

// Replace validates and stores a complete, externally edited file.
func (e *Editor) Replace(data []byte) (*Config, error) { return e.write(data) }

func (e *Editor) write(data []byte) (*Config, error) {
	cfg, err := parse(data, e.path, e.builtins)
	if err != nil {
		return nil, err
	}
	current, err := os.ReadFile(e.path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if !slices.Equal(current, e.original) {
		return nil, fmt.Errorf("%s was changed by another program, nothing was written", e.path)
	}
	// Rename would replace a symlink (dotfile setups) instead of its target.
	path := e.path
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if len(e.original) > 0 {
		if err := os.WriteFile(path+".bak", e.original, 0o600); err != nil {
			return nil, err
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.yml")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return nil, err
	}
	e.original = data
	return cfg, nil
}

// MarshalLab renders the editable part of a lab for an external editor.
func MarshalLab(lab Lab) ([]byte, error) {
	return yaml.Dump(lab, yaml.WithIndent(2))
}

func UnmarshalLab(data []byte, id string, builtin bool) (Lab, error) {
	lab, err := parseTemplate(data)
	if err != nil {
		return lab, err
	}
	lab.ID, lab.Builtin = id, builtin
	return lab, nil
}

func parseDocument(data []byte) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if doc.Kind == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode}
	}
	if len(doc.Content) == 0 {
		doc.Content = []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}
	}
	if root := doc.Content[0]; root.Kind == yaml.ScalarNode && root.Tag == "!!null" {
		root.Kind, root.Tag, root.Value = yaml.MappingNode, "!!map", ""
	}
	if doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("the top level must be a mapping")
	}
	return &doc, nil
}

func mapValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func mapKeys(m *yaml.Node) []string {
	var keys []string
	for i := 0; i+1 < len(m.Content); i += 2 {
		keys = append(keys, m.Content[i].Value)
	}
	return keys
}

func setKey(m *yaml.Node, key string, value *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = value
			return
		}
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value)
}

func removeKey(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = slices.Delete(m.Content, i, i+2)
			return
		}
	}
}

func ensureMap(m *yaml.Node, key string) *yaml.Node {
	if v := mapValue(m, key); v != nil && v.Kind == yaml.MappingNode {
		// `labs: {}` would otherwise keep flow style for everything added below.
		v.Style = 0
		return v
	}
	v := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	setKey(m, key, v)
	return v
}
