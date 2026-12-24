package configmap_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestProjectRPKIEndpointPortFollowsBIRDPrecedence(t *testing.T) {
	for _, tt := range []struct {
		name, statements string
		want             int
		known            bool
	}{
		{"standalone", "remote 192.0.2.10; port 3323;", 3323, true},
		{"standalone before remote", "port 3323; remote 192.0.2.10;", 3323, true},
		{"later standalone wins", "remote 192.0.2.10 port 1000; port 2000; port 3000;", 3000, true},
		{"later remote wins", "port 3323; remote 192.0.2.10 port 1000;", 1000, true},
		{"zero selects the default", "remote 192.0.2.10 port 1000; port 0;", 323, true},
		{"ssh default", "remote 192.0.2.10; transport ssh { user \"rtr\"; };", 22, true},
		{"symbol", "remote 192.0.2.10; port RTR_PORT;", 0, false},
		{"expression in remote", "remote 192.0.2.10 port (3000 + 323);", 0, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			parsed, _ := parseRPKIPortConfig(t, "protocol rpki validator { "+tt.statements+" }\n")
			server := configmap.ProjectConfig(parsed).RPKIServers[0]
			if got, known := server.EndpointPort(); got != tt.want || known != tt.known {
				t.Errorf("EndpointPort() = %d, %t, want %d, %t", got, known, tt.want, tt.known)
			}
		})
	}
}

func TestApplyDraftRefusesAnOverriddenRPKIRemotePort(t *testing.T) {
	parsed, _ := parseRPKIPortConfig(t, "protocol rpki validator { remote 192.0.2.10 port 1000; port 3323; }\n")
	port := int64(4000)

	edits, err := configmap.ApplyDraft(parsed, configmap.Draft{RPKIServers: []configmap.RPKIServerDraft{
		{Name: "validator", Kind: configmap.ChangeUpdate, Port: &port},
	}})

	if err == nil || len(edits) != 0 {
		t.Errorf("ApplyDraft = %v edits, error %v, want a refusal", edits, err)
	}
}

func parseRPKIPortConfig(t *testing.T, config string) (*birdcfg.ParsedConfig, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "bird.conf"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	parsed := birdcfg.ParseConfigTree(root, "/bird.conf")
	if len(parsed.Diagnostics) != 0 {
		t.Fatalf("ParseConfigTree reported %v", parsed.Diagnostics)
	}
	return parsed, root
}
