package store

import "testing"

func TestSettingsKernelPrefSrcRoundTrip(t *testing.T) {
	s := openTest(t)
	if err := s.SaveSettings(Settings{
		RouterID:          "192.0.2.1",
		KernelPrefSrcV4:   "203.0.113.1",
		KernelPrefSrcV6:   "2001:db8::1",
		KernelExportBGPV4: true,
		KernelExportBGPV6: true,
		UpdateChannel:     "development",
	}); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.GetSettings()
	if err != nil || !ok {
		t.Fatalf("get settings: ok=%v err=%v", ok, err)
	}
	if got.KernelPrefSrcV4 != "203.0.113.1" || got.KernelPrefSrcV6 != "2001:db8::1" {
		t.Errorf("kernel preferred source not persisted: %+v", got)
	}
	if !got.KernelExportBGPV4 || !got.KernelExportBGPV6 {
		t.Errorf("kernel BGP export flags not persisted: %+v", got)
	}
	if got.UpdateChannel != "development" {
		t.Errorf("update channel not persisted: %+v", got)
	}
}

func TestSaveUpdateChannelIsScoped(t *testing.T) {
	s := openTest(t)
	want := Settings{RouterID: "192.0.2.1", UpdateChannel: "stable"}
	if err := s.SaveSettings(want); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveUpdateChannel("development"); err != nil {
		t.Fatal(err)
	}
	got, _, err := s.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got.UpdateChannel != "development" || got.RouterID != want.RouterID {
		t.Fatalf("scoped update changed unrelated settings: %+v", got)
	}
}

func TestSaveUpdateChannelCreatesSettingsRow(t *testing.T) {
	s := openTest(t)
	if err := s.SaveUpdateChannel("development"); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.GetSettings()
	if err != nil || !ok {
		t.Fatalf("get settings: ok=%v err=%v", ok, err)
	}
	if got.UpdateChannel != "development" {
		t.Fatalf("update channel = %q", got.UpdateChannel)
	}
}

func TestSettingsKernelNetlinkRxBufferRoundTrip(t *testing.T) {
	s := openTest(t)
	st, _, err := s.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	if st.KernelNetlinkRxBufferMB != 0 {
		t.Fatalf("default = %d MB, want 0 (BIRD's own default)", st.KernelNetlinkRxBufferMB)
	}
	st.KernelNetlinkRxBufferMB = 32
	if err := s.SaveSettings(st); err != nil {
		t.Fatal(err)
	}
	got, _, err := s.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got.KernelNetlinkRxBufferMB != 32 {
		t.Errorf("KernelNetlinkRxBufferMB = %d after a round trip, want 32", got.KernelNetlinkRxBufferMB)
	}
}

// The identity form writes a whole Settings value; it must not be able to flip
// the mode or drop the baseline, which belong to the mode path alone.
func TestSaveSettingsKeepsConfigModeAndBaseline(t *testing.T) {
	s := openTest(t)
	adopted := testConfigBaseline()
	if err := s.AdoptConfigBaseline(adopted); err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if err := s.SaveSettings(Settings{RouterID: "192.0.2.1", RouterLabel: "edge"}); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.GetSettings()
	if err != nil || !ok {
		t.Fatalf("get settings: ok=%v err=%v", ok, err)
	}
	if got.ConfigMode != ConfigModeAdaptive || got.ConfigBaseline.LogicalHash != adopted.LogicalHash {
		t.Errorf("SaveSettings changed the mode path: mode=%q hash=%q", got.ConfigMode, got.ConfigBaseline.LogicalHash)
	}
	if got.RouterID != "192.0.2.1" || got.RouterLabel != "edge" {
		t.Errorf("SaveSettings did not write its own fields: %+v", got)
	}
}
