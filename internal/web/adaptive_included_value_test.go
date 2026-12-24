package web

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestAdaptivePeerRemoteASFromAnIncludeIsShownReadOnly(t *testing.T) {
	var view adaptivePeerFormView

	editable := adaptivePeerRemoteASValue(&view, configmap.ModelValue{Value: "64497", Origin: configmap.OriginIncluded}, nil, nil)

	if editable || view.RemoteAS != "64497" || view.RemoteASOrigin != adaptiveIncludedNote {
		t.Errorf("editable = %v, remote AS = %q, note = %q", editable, view.RemoteAS, view.RemoteASOrigin)
	}
}

func TestAdaptivePeerFormShowsNoLimitForARestatementAroundAnInclude(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, filepath.Join(filepath.Dir(peerFile(env)), "limit.inc"), "import limit 10;\n")
	writeAdaptiveFile(t, peerFile(env), switchPeerConf("",
		"  ipv4 {\n    import limit 5;\n    include \"limit.inc\";\n    import limit 20;\n    import all;\n    export none;\n  };\n"))
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()

	if !strings.Contains(page, "The import limit stays read-only") || strings.Contains(page, `value="10"`) {
		t.Error("the form should report the restated limit as unknown, not show the included one")
	}
}

func TestAdaptivePeerFormDoesNotCallARestatedHopCountDirect(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), switchPeerConf("", "  direct;\n  multihop 3;\n"))
	adoptValidAdaptiveConfig(t, env)

	page := env.do(t, "GET", "/peers/AS702_SR3_V4/edit", nil).Body.String()

	if strings.Contains(page, "The session is direct") || !strings.Contains(page, "set more than once") {
		t.Error("the form should report the hop count as restated, not the session as direct")
	}
}
