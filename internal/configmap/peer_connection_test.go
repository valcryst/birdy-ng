package configmap_test

import (
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestApplyDraftKeepsTheOtherPartsOfTheNeighborStatement(t *testing.T) {
	both := configmap.PeerDraft{Neighbor: pointer("192.0.2.9"), RemoteAS: pointer(int64(64511))}
	for _, tt := range []struct {
		name, stated, want string
		draft              configmap.PeerDraft
	}{
		{"port behind", "neighbor 192.0.2.2 as 64500 port 1179;", "neighbor 192.0.2.9 as 64511 port 1179;", both},
		{"port in front", "neighbor 192.0.2.2 port 1179 as 64500;", "neighbor 192.0.2.9 port 1179 as 64511;", both},
		{"peer type and onlink", "neighbor 192.0.2.2 as 64500 external onlink;", "neighbor 192.0.2.9 as 64511 external onlink;", both},
		{"port from a define", "neighbor 192.0.2.2 port BGP_PORT as 64500;", "neighbor 192.0.2.9 port BGP_PORT as 64511;", both},
		{"two statements", "neighbor 192.0.2.2;\n  neighbor as 64500;", "neighbor 192.0.2.9;\n  neighbor as 64511;", both},
		{"interface scope", "neighbor fe80::1%eth0 as 64500;", "neighbor fe80::2%eth0 as 64500;", configmap.PeerDraft{Neighbor: pointer("fe80::2")}},
		{"AS expression stays", "neighbor 192.0.2.2 as (64500);", "neighbor 192.0.2.9 as (64500);", configmap.PeerDraft{Neighbor: pointer("192.0.2.9")}},
		{"peer type without an AS", "neighbor 192.0.2.2 external;", "neighbor 192.0.2.9 external;", configmap.PeerDraft{Neighbor: pointer("192.0.2.9")}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := connectionEdit(t, tt.stated, tt.draft); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestApplyDraftWritesConnectionOptions(t *testing.T) {
	const neighbor = "neighbor 192.0.2.2 as 64500;"
	for _, tt := range []struct {
		name, stated, want string
		draft              configmap.PeerDraft
	}{
		{"all added", "", `interface "eth0";
  onlink on;
  check link off;
  strict bind on;
  free bind off;
  connect retry time 30;
  rr cluster id 192.0.2.1;
  allow local as 2;`, configmap.PeerDraft{
			Interface: pointer("eth0"), Onlink: pointer(true), CheckLink: pointer(false), StrictBind: pointer(true), FreeBind: pointer(false),
			ConnectRetryTime: pointer(int64(30)), RRClusterID: pointer("192.0.2.1"), AllowLocalAS: pointer("2"),
		}},
		{"count to unlimited", "allow local as 2;", "allow local as;", configmap.PeerDraft{AllowLocalAS: pointer(configmap.LocalASUnlimited)}},
		{"unlimited to count", "allow local as;", "allow local as 1;", configmap.PeerDraft{AllowLocalAS: pointer("1")}},
		{"interface replaced", `interface "eth0";`, `interface "eth1";`, configmap.PeerDraft{Interface: pointer("eth1")}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stated, want := neighbor, neighbor+"\n  "+tt.want
			if tt.stated != "" {
				stated += "\n  " + tt.stated
			}
			if got := connectionEdit(t, stated, tt.draft); got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}

func connectionEdit(t *testing.T, stated string, draft configmap.PeerDraft) string {
	t.Helper()
	const head, tail = "protocol bgp a {\n  ", "\n}\n"
	parsed, root := parseConfigFiles(t, birdConf(head+stated+tail))
	draft.Name, draft.Kind = "a", configmap.ChangeUpdate
	files := applyDraft(t, parsed, root, configmap.Draft{Peers: []configmap.PeerDraft{draft}})
	return strings.TrimSuffix(strings.TrimPrefix(files["bird.conf"], head), tail)
}

func TestProjectReadsConnectionOptions(t *testing.T) {
	template := projectSingleFile(t, `template bgp T {
  interface "eth0";
  onlink;
  check link no;
  strict bind;
  free bind yes;
  connect retry time 30;
  rr cluster id 7;
  allow local as;
}
protocol bgp a from T {
  neighbor 192.0.2.2 as 64500;
}
`)
	peer := template.Peers[0]
	requireEqual(t, "unsupported", len(peer.Unsupported), 0)
	for _, tt := range []struct {
		field, want string
		value       configmap.ModelValue
	}{
		{"interface", `"eth0"`, peer.Interface},
		{"onlink", "on", peer.Onlink},
		{"check link", "off", peer.CheckLink},
		{"strict bind", "on", peer.StrictBind},
		{"free bind", "on", peer.FreeBind},
		{"connect retry time", "30", peer.ConnectRetryTime},
		{"rr cluster id", "7", peer.RRClusterID},
		{"allow local as", configmap.LocalASUnlimited, peer.AllowLocalAS},
	} {
		assertSessionValue(t, tt.field, tt.value, tt.want, configmap.OriginInherited, "T")
	}
}

// Both share a field with an option of their own, so a second statement would compete
// with the one on the neighbor line.
func TestProjectLocksOptionsTheNeighborStatementCarries(t *testing.T) {
	projection := projectSingleFile(t, "protocol bgp a {\n  neighbor fe80::1%eth0 as 64500 onlink;\n}\n")
	peer := projection.Peers[0]
	assertSessionValue(t, "neighbor", peer.Neighbor, "fe80::1", configmap.OriginLocal, "")
	assertSessionValue(t, "remote as", peer.RemoteAS, "64500", configmap.OriginLocal, "")
	if peer.Interface.Origin != configmap.OriginUnsupported || peer.Onlink.Origin != configmap.OriginUnsupported {
		t.Errorf("interface = %+v, onlink = %+v, want both read-only", peer.Interface, peer.Onlink)
	}
}
