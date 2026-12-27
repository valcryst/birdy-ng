package engine

import (
	"context"
	"regexp"
	"slices"
	"strings"
)

type State string

const (
	StateRunning   State = "running"
	StatePartial   State = "partial"
	StateUnhealthy State = "unhealthy"
	StateStopped   State = "stopped"
	StateUnknown   State = "unknown"
)

type Container struct {
	Service string   `json:"service"`
	Name    string   `json:"name"`
	State   string   `json:"state"`
	Health  string   `json:"health,omitempty"`
	Status  string   `json:"status"`
	Image   string   `json:"image"`
	Ports   []string `json:"ports,omitempty"`
}

type Status struct {
	State      State       `json:"state"`
	Running    int         `json:"running"`
	Total      int         `json:"total"`
	Containers []Container `json:"containers"`
	Error      string      `json:"error,omitempty"`
}

const psFormat = `{{.Names}}	{{.State}}	{{.Status}}	{{.Image}}	{{.Ports}}	{{.Label "com.docker.compose.service"}}`

// Status asks the engine by project label instead of `compose ps`: that needs
// no valid Compose file and has the same output on Docker and Podman.
func (t *Target) Status(ctx context.Context) Status {
	out, err := t.Output(ctx, "ps", "-a", "--filter", "label=com.docker.compose.project="+t.Project, "--format", psFormat)
	if err != nil {
		return Status{State: StateUnknown, Error: err.Error()}
	}
	return parsePS(out)
}

var healthPattern = regexp.MustCompile(`\((?:health: )?(healthy|unhealthy|starting)\)`)

func parsePS(out string) Status {
	st := Status{State: StateStopped, Containers: []Container{}}
	finished, unhealthy := 0, false
	for line := range strings.Lines(out) {
		f := strings.Split(strings.TrimRight(line, "\r\n"), "\t")
		if len(f) < 4 {
			continue
		}
		// Trailing empty columns are lost when the output is trimmed.
		f = append(f, "", "")
		c := Container{Name: f[0], State: strings.ToLower(f[1]), Status: f[2], Image: f[3], Service: f[5]}
		if c.Service == "" {
			c.Service = c.Name
		}
		if m := healthPattern.FindStringSubmatch(c.Status); m != nil {
			c.Health = m[1]
		}
		for p := range strings.SplitSeq(f[4], ", ") {
			// Exposed but unpublished ports are no use to anyone on the host.
			if strings.Contains(p, "->") {
				c.Ports = append(c.Ports, p)
			}
		}
		switch {
		case c.State == "running":
			st.Running++
			unhealthy = unhealthy || c.Health == "unhealthy"
		case strings.HasPrefix(c.Status, "Exited (0)"):
			finished++
		}
		st.Containers = append(st.Containers, c)
	}
	slices.SortFunc(st.Containers, func(a, b Container) int { return strings.Compare(a.Service, b.Service) })
	st.Total = len(st.Containers)
	switch {
	case st.Running == 0:
	case unhealthy:
		st.State = StateUnhealthy
	// One-shot init containers end with exit code 0 and are not a failure.
	case st.Running+finished < st.Total:
		st.State = StatePartial
	default:
		st.State = StateRunning
	}
	return st
}
