package birdmigrate

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

func TestRouteFamilyIgnoresCommentInsidePrefixLiteral(t *testing.T) {
	tokens, _ := birdcfg.LexConfigText("bird.conf", "192.0.2.0/ /* a:b */ 24")

	family, ok := routeFamily(&birdcfg.Node{Values: tokens[:1]})

	if !ok || family != afIPv4 {
		t.Fatalf("family = %v, known = %v", family, ok)
	}
}
