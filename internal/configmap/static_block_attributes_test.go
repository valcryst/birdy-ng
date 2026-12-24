package configmap_test

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestStaticBlockBuildKeepsSemicolonOutsideLineComments(t *testing.T) {
	block, ok := configmap.ParseStaticBlock("protocol static tagged4 {\n  ipv4;\n  route 192.0.2.0/24 blackhole;\n}")
	if !ok {
		t.Fatal("block did not parse")
	}
	const clause = "recursive 198.51.100.1 # trailing note"
	got, err := block.Build("tagged4", "ipv4", "", "", "", []configmap.StaticBlockRoute{
		{Prefix: "192.0.2.0/24", Clause: clause},
		{Prefix: "203.0.113.0/24", Clause: clause},
	})
	if err != nil {
		t.Fatal(err)
	}
	const want = "protocol static tagged4 {\n  ipv4;\n  route 192.0.2.0/24 " + clause + "\n;\n  route 203.0.113.0/24 " + clause + "\n;\n}"
	if got != want {
		t.Fatalf("built %q, want %q", got, want)
	}
}
