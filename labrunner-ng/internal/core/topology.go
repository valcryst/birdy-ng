package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/config"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/feed"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/labs"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/runner"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/topology"
)

const topologyFile = "topology.yml"

func labImage(id string) string { return "localhost/labrunner-" + id + ":dev" }

func (s *Service) topologyPath(lab config.Lab) (string, error) {
	if lab.Topology == "" {
		return "", fmt.Errorf("lab %q was not created from a topology", lab.ID)
	}
	if filepath.IsAbs(lab.Topology) {
		return lab.Topology, nil
	}
	return filepath.Join(s.Root(lab), lab.Topology), nil
}

// TopologyText returns the file as written, with the user's comments.
func (s *Service) TopologyText(id string) ([]byte, error) {
	lab, err := s.Lab(id)
	if err != nil {
		return nil, err
	}
	path, err := s.topologyPath(lab)
	if err != nil {
		return nil, err
	}
	shipped, err := shippedFiles(lab)
	if err != nil {
		return nil, err
	}
	// Built-in labs are only unpacked on first use.
	if text, ok := shipped[lab.Topology]; ok {
		return labs.Current(s.Root(lab), lab.Topology, text)
	}
	return os.ReadFile(path)
}

// shippedFiles is empty for labs that are not built in or live elsewhere.
func shippedFiles(lab config.Lab) (map[string][]byte, error) {
	if !lab.Builtin || lab.Root != "" {
		return nil, nil
	}
	return labs.Files(lab.ID)
}

func (s *Service) Topology(id string) (*topology.Topology, error) {
	data, err := s.TopologyText(id)
	if err != nil {
		return nil, err
	}
	topo, err := topology.Parse(data)
	if err != nil {
		return nil, err
	}
	return topo, s.countExtra(id, topo)
}

var routeLine = regexp.MustCompile(`(?m)^\s*route\s`)

func (s *Service) countExtra(id string, topo *topology.Topology) error {
	lab, err := s.Lab(id)
	if err != nil {
		return err
	}
	shipped, err := shippedFiles(lab)
	if err != nil {
		return err
	}
	for i := range topo.Routers {
		r := &topo.Routers[i]
		dir := "nodes/" + r.Name + "/custom.d/"
		names := map[string]bool{}
		for name := range shipped {
			if strings.HasPrefix(name, dir) {
				names[name] = true
			}
		}
		// A folder that does not exist yet has no files of the user.
		entries, _ := os.ReadDir(filepath.Join(s.Root(lab), filepath.FromSlash(dir)))
		for _, entry := range entries {
			names[dir+entry.Name()] = true
		}
		for name := range names {
			if !strings.HasSuffix(name, ".conf") {
				continue
			}
			data, err := labs.Current(s.Root(lab), name, shipped[name])
			if err != nil {
				return err
			}
			r.Extra += len(routeLine.FindAll(data, -1))
		}
	}
	return nil
}

// topologyFiles adds what the topology generates to the shipped files.
func (s *Service) topologyFiles(lab config.Lab, shipped map[string][]byte, reset bool) (map[string][]byte, error) {
	text, ok := shipped[lab.Topology]
	if !ok || !reset {
		var err error
		if text, err = s.TopologyText(lab.ID); err != nil {
			return nil, err
		}
	}
	topo, err := topology.Parse(text)
	if err != nil {
		return nil, fmt.Errorf("topology: %w", err)
	}
	files, err := topo.Generate(labImage(lab.ID))
	if err != nil {
		return nil, err
	}
	for name := range shipped {
		// A router with a shipped bird.conf is written by hand, generated files
		// next to it would only look as if they were in use.
		if dir, ok := strings.CutSuffix(name, "/bird.conf"); ok {
			maps.DeleteFunc(files, func(name string, _ []byte) bool {
				return path.Dir(name) == dir && strings.HasSuffix(name, ".conf")
			})
		}
	}
	maps.Copy(files, shipped)
	return files, labs.AddImage(files)
}

// feedStep extracts the routes of routers with a feed before the image is
// built. Without such routers the step is empty.
func (s *Service) feedStep(lab config.Lab) (runner.Step, error) {
	if lab.Topology == "" {
		return runner.Step{}, nil
	}
	topo, err := s.Topology(lab.ID)
	if err != nil {
		return runner.Step{}, err
	}
	feeds := topo.Feeds()
	if len(feeds) == 0 {
		return runner.Step{}, nil
	}
	dump := s.Dump()
	_, err = os.Stat(dump)
	missing := dump == "" || dump == s.downloadedDump() && errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		return runner.Step{}, fmt.Errorf("route dump: %w", err)
	}
	return runner.Step{Name: "routes", Func: func(ctx context.Context, log func(string)) error {
		if missing {
			var err error
			if dump, err = s.DownloadDump(ctx, log); err != nil {
				return err
			}
		}
		log("Reading routes from " + dump)
		targets := map[string]uint32{}
		for name, asn := range feeds {
			targets[filepath.Join(s.Root(lab), "nodes", name, "feed.gz")] = asn
		}
		counts, err := feed.Write(ctx, dump, targets)
		if err != nil {
			return err
		}
		for _, name := range slices.Sorted(maps.Keys(feeds)) {
			n := counts[filepath.Join(s.Root(lab), "nodes", name, "feed.gz")]
			log(fmt.Sprintf("%s: %d IPv4 and %d IPv6 routes of AS%d", name, n.V4, n.V6, feeds[name]))
		}
		return nil
	}}, nil
}

// NewTopology drafts a small network with addresses and ports that no other
// topology lab uses.
func (s *Service) NewTopology() (*topology.Topology, error) {
	subnets, ports := map[string]bool{}, map[int]bool{}
	for _, lab := range s.Labs(true) {
		// A broken topology elsewhere must not block creating a new one.
		if topo, err := s.Topology(lab.ID); err == nil {
			subnets[topo.Subnet], subnets[topo.Subnet6], ports[topo.UIPort] = true, true, true
		}
	}
	for slot := range topology.Slots {
		if t := topology.Starter(slot); !subnets[t.Subnet] && !subnets[t.Subnet6] && !ports[t.UIPort] {
			return t, nil
		}
	}
	return nil, errors.New("no free address range left")
}

func (s *Service) CreateLab(id, label string, text []byte) error {
	if err := config.ValidID(id); err != nil {
		return err
	}
	if _, err := s.Lab(id); err == nil {
		return fmt.Errorf("lab %q already exists", id)
	}
	if _, err := topology.Parse(text); err != nil {
		return err
	}
	root := filepath.Join(s.dataDir, "labs", id)
	if _, err := os.Stat(root); err == nil {
		return fmt.Errorf("%s still exists from an earlier lab, delete it or choose another id", root)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	lab := config.Lab{
		ID: id, Label: label, Project: "labrunner-" + id, Root: root,
		Topology: topologyFile, ComposeFiles: []string{"compose.yml"},
		Birdy: config.Birdy{Stage: ".build/birdy"},
		Actions: map[string]config.Action{
			"build": {Kind: config.KindEngine, Birdy: true, Args: []string{"build", "-f", "image/Dockerfile", "-t", labImage(id), "."}},
			"up":    {Kind: config.KindCompose, Args: []string{"up", "-d", "--no-build", "--remove-orphans"}},
		},
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	err := os.WriteFile(filepath.Join(root, topologyFile), text, 0o644)
	if err == nil {
		err = s.AddLabs(lab)
	}
	if err != nil {
		return errors.Join(err, os.RemoveAll(root))
	}
	_, err = s.prepare(lab, false)
	return err
}

// UpdateTopology replaces the topology file and regenerates the lab. kept
// lists generated files that were not updated because the user changed them.
func (s *Service) UpdateTopology(id string, text []byte) (kept []string, err error) {
	lab, err := s.Lab(id)
	if err != nil {
		return nil, err
	}
	path, err := s.topologyPath(lab)
	if err != nil {
		return nil, err
	}
	if _, err := topology.Parse(text); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, text, 0o644); err != nil {
		return nil, err
	}
	kept, err = s.prepare(lab, false)
	// Of a built-in lab, the topology itself now counts as changed.
	return slices.DeleteFunc(kept, func(name string) bool { return name == lab.Topology }), err
}
