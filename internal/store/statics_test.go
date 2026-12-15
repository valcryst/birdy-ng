package store

import "testing"

func TestStaticRouteCRUD(t *testing.T) {
	s := openTest(t)
	id, err := s.CreateStaticRoute(StaticRoute{Prefix: "192.0.2.0/24", Action: "blackhole", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.GetStaticRoute(id)
	if err != nil || got.Prefix != "192.0.2.0/24" {
		t.Fatalf("get: %v %+v", err, got)
	}
	got.Action, got.Enabled = "via", false
	got.NextHop = "10.0.0.2"
	if err := s.UpdateStaticRoute(got); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListStaticRoutes()
	if err != nil || len(list) != 1 || list[0].Action != "via" {
		t.Fatalf("list: %v %+v", err, list)
	}
	if err := s.DeleteStaticRoute(id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetStaticRoute(id); err != ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}
