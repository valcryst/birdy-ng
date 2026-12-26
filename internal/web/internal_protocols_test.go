package web

import (
	"net/http"
	"path/filepath"
	"slices"
	"testing"
)

func TestInternalRowsPairGeneratedNamesWithLiveState(t *testing.T) {
	unnamed := infrastructureCard{Kind: "kernel"}
	named := infrastructureCard{Kind: "kernel", Name: "kernel1"}
	template := infrastructureCard{Kind: "kernel", Name: "t_sync", IsTemplate: true}
	live := func(names ...string) []protoRow {
		var rows []protoRow
		for _, name := range names {
			rows = append(rows, protoRow{Name: name})
		}
		return rows
	}
	for _, tc := range []struct {
		name  string
		cards []infrastructureCard
		live  []protoRow
		want  []string
		state []bool
	}{
		{"in config order", []infrastructureCard{unnamed, template, unnamed}, live("kernel1", "kernel2"),
			[]string{"kernel1", "t_sync", "kernel2"}, []bool{true, false, true}},
		{"taken name is skipped", []infrastructureCard{named, unnamed}, live("kernel1", "kernel2"),
			[]string{"kernel1", "kernel2"}, []bool{true, true}},
		{"files not loaded yet", []infrastructureCard{named, unnamed, unnamed}, live("kernel1", "kernel2"),
			[]string{"kernel1", "unnamed", "unnamed"}, []bool{true, false, false}},
		{"BIRD unreachable", []infrastructureCard{unnamed}, nil, []string{"unnamed"}, []bool{false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var names []string
			var state []bool
			for _, row := range internalRows("kernel", tc.cards, tc.live) {
				names, state = append(names, row.Label()), append(state, row.Live != nil)
			}
			if !slices.Equal(names, tc.want) || !slices.Equal(state, tc.state) {
				t.Errorf("rows = %v %v, want %v %v", names, state, tc.want, tc.state)
			}
		})
	}
}

func TestInternalDetailRefusesUnknownPositions(t *testing.T) {
	env, _ := newAdaptiveEnv(t)
	writeAdaptiveFile(t, filepath.Join(filepath.Dir(env.confPath), "bgp.d", "kernel.conf"), "protocol kernel { ipv4; }\n")
	for path, want := range map[string]int{
		"/internal/kernel/1": http.StatusOK, "/internal/kernel/2": http.StatusNotFound,
		"/internal/kernel/0": http.StatusNotFound, "/internal/kernel/x": http.StatusNotFound,
		"/internal/ospf": http.StatusNotFound, "/internal/ospf/1": http.StatusNotFound,
	} {
		if rec := env.do(t, http.MethodGet, path, nil); rec.Code != want {
			t.Errorf("GET %s = %d, want %d", path, rec.Code, want)
		}
	}
}
