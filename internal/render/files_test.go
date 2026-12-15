//go:build integration

package render

import (
	"strings"

	"github.com/valcryst/birdy-ng/internal/store"
)

func richInput() Input {
	in := baseInput()
	in.PrefixSets = bogonSets()
	in.Policies = []store.Policy{sanityPolicy()}
	p := ebgpPeer()
	p.ImportPolicies = []store.Policy{sanityPolicy()}
	in.Peers = []store.Peer{p}
	in.BMPStations = []store.BMPStation{{Name: "collector", Address: "198.51.100.10", Port: 1790, Enabled: true, PrePolicy: true}}
	return in
}

// fullInput is a model that makes the renderer emit every kind of section it
// has, with names that stretch what a model name may contain.
func fullInput() Input {
	in := richInput()
	longName := "P" + strings.Repeat("x", store.MaxPeerNameLen-1)
	in.PrefixSets = append(in.PrefixSets, store.PrefixSet{
		ID: 3, Name: "OUR_NETS_v4", Family: store.FamilyV4, Originate: true,
		Entries: []store.PrefixEntry{{Prefix: "203.0.113.0/24"}},
	})
	in.ASSets = []store.ASSet{{ID: 1, Name: "AS_CUSTOMERS", Entries: []store.ASNRange{{Low: 64500, High: 64510}}}}
	in.Communities = []store.CommunityDef{{ID: 1, Name: "MY_TAG_1", Large: true, A: 65551, B: 100, C: 1}}
	in.RPKIServers = []store.RPKIServer{{ID: 1, Name: "rtr_1", Host: "192.0.2.53", Port: 323, Enabled: true}}
	in.StaticRoutes = []store.StaticRoute{{ID: 1, Prefix: "203.0.113.0/24", Action: store.StaticVia, NextHop: "192.0.2.254", Enabled: true}}
	in.Templates = []store.PeerTemplate{{ID: 1, Name: "_tpl_9", Role: store.RoleUpstream}}
	bfd := ebgpPeer()
	bfd.ID, bfd.Name, bfd.NeighborIP, bfd.BFD = 2, longName, "198.51.100.2", true
	bfd.TemplateID.Int64, bfd.TemplateID.Valid, bfd.TemplateName = 1, true, "_tpl_9"
	in.Peers = append(in.Peers, bfd)
	in.RawConfig = "# raw\n"
	return in
}
