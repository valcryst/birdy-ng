package store

import "testing"

func TestBMPStationCRUD(t *testing.T) {
	s := openTest(t)

	st := BMPStation{
		Name: "collector", Description: "route collector", Address: "198.51.100.10",
		Port: 1790, Enabled: true, PrePolicy: true, PostPolicy: true, TxBufferLimit: 64,
	}
	if errs := st.Validate(); len(errs) != 0 {
		t.Fatalf("valid station rejected: %v", errs)
	}
	id, err := s.CreateBMPStation(st)
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	got, err := s.GetBMPStationByName("collector")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.ID != id || got.Address != "198.51.100.10" || got.Port != 1790 ||
		!got.PrePolicy || !got.PostPolicy || got.TxBufferLimit != 64 {
		t.Fatalf("round-trip mismatch: %+v", got)
	}

	got.PostPolicy = false
	got.Port = 6543
	if err := s.UpdateBMPStation(got); err != nil {
		t.Fatalf("update: %v", err)
	}
	again, _ := s.GetBMPStationByName("collector")
	if again.PostPolicy || again.Port != 6543 {
		t.Fatalf("update not persisted: %+v", again)
	}

	if err := s.DeleteBMPStation(again.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := s.GetBMPStationByName("collector"); err != ErrNotFound {
		t.Fatalf("want ErrNotFound after delete, got %v", err)
	}
}
