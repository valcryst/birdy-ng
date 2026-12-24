package birdcfg_test

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

func TestParseFileAcceptsDebugMasksInAChannel(t *testing.T) {
	for _, tt := range []struct{ name, statement string }{
		{"keyword mask", "debug all;"},
		{"flag list", "debug { states, events };"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, diagnostics := birdcfg.ParseFile("/bird.conf", "protocol rpki validator { aspa { "+tt.statement+" }; }\n")

			if len(diagnostics) != 0 {
				t.Errorf("ParseFile diagnostics = %v, want none", diagnostics)
			}
		})
	}
}
