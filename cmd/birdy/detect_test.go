package main

import (
	"log/slog"
	"testing"
)

func TestAutoFindsABgpq4InstalledLater(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for flag, want := range map[string]string{"auto": "bgpq4", "": "bgpq4", "off": "", "/opt/bgpq4": "/opt/bgpq4"} {
		if got := detectFeatures(flag, false, false, false, slog.New(slog.DiscardHandler)).Bgpq4Bin; got != want {
			t.Errorf("--bgpq4 %q uses %q, want %q", flag, got, want)
		}
	}
}
