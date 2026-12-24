package web

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

func TestReadOrderKeepsTheFirstUseOfAReusedInclude(t *testing.T) {
	shared, _ := birdcfg.ParseFile("shared.conf", "router id 192.0.2.1;\n")
	entry, _ := birdcfg.ParseFile("bird.conf", "include \"shared.conf\";\nprotocol bgp a {\n}\ninclude \"shared.conf\";\n")
	entry.Nodes[0].Include = []*birdcfg.File{shared}
	entry.Nodes[2].Include = []*birdcfg.File{shared}

	order := newReadOrder([]*birdcfg.File{entry, shared})

	if !order.before(shared.Nodes[0].Span, order.peerPosition("bird.conf", "a")) {
		t.Error("the statement of the reused include is no longer read before the peer")
	}
}
