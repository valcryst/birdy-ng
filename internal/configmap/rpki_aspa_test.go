package configmap_test

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestApplyDraftKeepsTheASPATableBindingAcrossARPKIEdit(t *testing.T) {
	parsed, _ := parseRPKIPortConfig(t, `aspa table providers_local;
protocol rpki validator {
  aspa { table providers_local; };
  remote 192.0.2.10;
  refresh 600;
}
`)
	refresh := int64(900)
	edits, err := configmap.ApplyDraft(parsed, configmap.Draft{RPKIServers: []configmap.RPKIServerDraft{
		{Name: "validator", Kind: configmap.ChangeUpdate, Refresh: &refresh},
	}})
	if err != nil {
		t.Fatal(err)
	}
	edited, err := birdcfg.ApplyEdits(parsed.Root, edits)
	if err != nil {
		t.Fatal(err)
	}

	reopened, _ := parseRPKIPortConfig(t, edited)
	server := configmap.ProjectConfig(reopened).RPKIServers[0]

	if server.ASPA.Table.Value != "providers_local" || server.Refresh.Value != "900" || len(server.Unsupported) != 0 {
		t.Errorf("reopened server: aspa table %q, refresh %q, unsupported %v", server.ASPA.Table.Value, server.Refresh.Value, server.Unsupported)
	}
}
