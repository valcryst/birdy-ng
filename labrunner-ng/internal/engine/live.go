package engine

import (
	"context"
	"regexp"
	"strconv"
	"strings"
)

// Usage is what a container takes right now. As in both engines, a CPU value of
// 100 is one full core.
type Usage struct {
	CPU    float64 `json:"cpu"`
	Memory uint64  `json:"memory"`
}

// Usage returns the values by container name. It takes about two seconds, the
// engine has to measure over a period of time.
func (t *Target) Usage(ctx context.Context, containers []string) (map[string]Usage, error) {
	if len(containers) == 0 {
		return nil, nil
	}
	args := []string{"stats", "--no-stream", "--format", "{{.Name}}\t{{.CPUPerc}}\t{{.MemUsage}}"}
	out, err := t.Output(ctx, append(args, containers...)...)
	if err != nil {
		return nil, err
	}
	return parseStats(out), nil
}

func parseStats(out string) map[string]Usage {
	usage := map[string]Usage{}
	for line := range strings.Lines(out) {
		f := strings.Split(strings.TrimSpace(line), "\t")
		if len(f) != 3 {
			continue
		}
		cpu, err := strconv.ParseFloat(strings.TrimSuffix(f[1], "%"), 64)
		used, _, _ := strings.Cut(f[2], "/")
		memory, ok := parseSize(used)
		// A container that has just stopped is listed with dashes.
		if err == nil && ok {
			usage[f[0]] = Usage{cpu, memory}
		}
	}
	return usage
}

var sizePattern = regexp.MustCompile(`^([0-9.]+)\s*([kKMGT]?)(i?)B$`)

// Docker prints binary units, Podman decimal ones.
func parseSize(s string) (uint64, bool) {
	m := sizePattern.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, false
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, false
	}
	base := 1000.0
	if m[3] != "" {
		base = 1024
	}
	if m[2] != "" {
		for range strings.Index("KMGT", strings.ToUpper(m[2])) + 1 {
			n *= base
		}
	}
	return uint64(n), true
}

func (t *Target) BGPStates(ctx context.Context, container string) (map[string]string, error) {
	out, err := t.Output(ctx, "exec", container, "birdc", "show", "protocols")
	if err != nil {
		return nil, err
	}
	return parseProtocols(out), nil
}

var bgpState = regexp.MustCompile(`\b(Idle|Connect|Active|OpenSent|OpenConfirm|Established|Close|Down)\b`)

func parseProtocols(out string) map[string]string {
	states := map[string]string{}
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		if len(f) < 4 || f[1] != "BGP" {
			continue
		}
		// Disabled protocols have no BGP state, only that of the protocol.
		state := f[3]
		if s := bgpState.FindString(strings.Join(f[4:], " ")); s != "" {
			state = s
		}
		states[f[0]] = state
	}
	return states
}
