package web

import (
	"strings"
	"testing"
)

const adaptivePipeFilterUsageConf = `template pipe BASE {
  table master4;
  peer table t_edge;
  import filter pipe_in_only;
  export filter pipe_out_only;
}

protocol pipe P_FROM_BASE from BASE {
}

protocol pipe P_BOTH {
  table master4;
  peer table t_edge;
  import filter pipe_both;
  export filter pipe_both;
}

protocol pipe P_IN {
  table master4;
  peer table t_edge;
  import filter pipe_in_only;
  export none;
}

protocol pipe P_OUT {
  table master4;
  peer table t_edge;
  import all;
  export filter pipe_out_only;
}
`

func TestAdaptivePoliciesListCountsPipeFilterUsageAndFederationSections(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, env.confPath, `router id 10.99.0.1;
ipv4 table t_edge;
filter pipe_in_only { accept; }
filter pipe_out_only { accept; }
filter pipe_both { accept; }
filter pipe_unused { accept; }
include "bgp.d/*.conf";
cli "/run/birdy/bird.ctl";
`)
	writeAdaptiveFile(t, peerFile(env), adaptivePipeFilterUsageConf)
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", "/policies", nil).Body.String()
	for name, want := range map[string]string{
		"pipe_in_only":  "Used on import only",
		"pipe_out_only": "Used on export only",
		"pipe_both":     "Used in both directions",
		"pipe_unused":   "Unused",
	} {
		if got := sectionTitleOf(t, page, name); got != want {
			t.Errorf("filter %s sits under %q, want %q", name, got, want)
		}
	}
	for _, tc := range []struct{ filter, pipe string }{
		{"pipe_in_only", "P_FROM_BASE"},
		{"pipe_in_only", "P_IN"},
		{"pipe_out_only", "P_OUT"},
		{"pipe_both", "P_BOTH"},
	} {
		row := tableRowNaming(t, page, "/policies/"+tc.filter+"/edit")
		if !strings.Contains(row, tc.pipe) {
			t.Errorf("filter %s should list pipe %s under Used by: %s", tc.filter, tc.pipe, row)
		}
	}

	source, err := env.srv.readAdaptiveConfig()
	if err != nil {
		t.Fatal(err)
	}
	sections := make(map[string]string)
	for _, row := range adaptiveModelPolicies(source).Filters {
		sections[row.Name] = row.Section
	}
	for name, want := range map[string]string{
		"pipe_in_only":  "import",
		"pipe_out_only": "export",
		"pipe_both":     "both",
		"pipe_unused":   "unused",
	} {
		if got := sections[name]; got != want {
			t.Errorf("federation section for %s = %q, want %q", name, got, want)
		}
	}
}
