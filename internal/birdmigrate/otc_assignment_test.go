package birdmigrate_test

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdmigrate"
)

func TestMigrateRenamesOTCOnBothSidesOfAnAssignment(t *testing.T) {
	const src = "filter f {\n\totc = otc + 1;\n\taccept;\n}\n"
	const want = "filter f {\n\tbgp_otc = bgp_otc + 1;\n\taccept;\n}\n"

	assertMigration(t, src, want,
		[]birdmigrate.Rule{birdmigrate.RuleAttributeRename, birdmigrate.RuleAttributeRename}, "")
}
