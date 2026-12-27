package engine

import (
	"maps"
	"testing"
)

func TestParseStats(t *testing.T) {
	got := parseStats("r1\t0.07%\t86.96MiB / 62.71GiB\nr2\t112.40%\t1.5GiB / 62.71GiB\npodman\t1.00%\t12.5MB / 67.3GB\nsmall\t0.00%\t512B / 1GiB\ngone\t--\t-- / --\n")
	want := map[string]Usage{"r1": {0.07, 91184168}, "r2": {112.4, 1610612736}, "podman": {1, 12500000}, "small": {0, 512}}
	if !maps.Equal(got, want) {
		t.Errorf("got %v", got)
	}
}

func TestParseProtocols(t *testing.T) {
	got := parseProtocols(`BIRD 3.3.4 ready.
Name       Proto      Table      State  Since         Info
kernel1    Kernel     master4    up     16:51:06.617  
R2_V4      BGP        ---        up     16:51:09.355  Established   
OLD_V4     BGP        ---        up     2026-12-21    Established   
OFF_V4     BGP        ---        down   16:51:09.355  
COLLECTOR_V4 BGP        ---        start  16:51:06.617  Active        Socket: Connection refused
`)
	want := map[string]string{"R2_V4": "Established", "OLD_V4": "Established", "OFF_V4": "down", "COLLECTOR_V4": "Active"}
	if !maps.Equal(got, want) {
		t.Errorf("got %v", got)
	}
}
