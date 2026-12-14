package store

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "my dir #1")
	os.MkdirAll(dir, 0o755)
	s, err := Open(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func mustServer(t *testing.T, s *Store, name, group string) int64 {
	t.Helper()
	id, err := s.CreateServer(Server{Name: name, Group: group, Host: name + ".lan", Port: 22, User: "root"})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestServerCRUD(t *testing.T) {
	s := newStore(t)
	b := mustServer(t, s, "b", "g1")
	a := mustServer(t, s, "a", "g2")
	c := mustServer(t, s, "c", "g1")

	got, err := s.GetServer(a)
	if err != nil || got.Name != "a" || got.Port != 22 || got.CreatedAt.IsZero() {
		t.Fatalf("get: %+v %v", got, err)
	}
	if err := s.SetAgentInfo(a, "1.0", `{"os":"x"}`); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPoweredOff(a, true); err != nil {
		t.Fatal(err)
	}
	got.Name, got.Host, got.HostKey = "a2", "new.lan", "KEY"
	if err := s.UpdateServer(got); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetServer(a)
	if got.Name != "a2" || got.Host != "new.lan" || got.HostKey != "KEY" || got.AgentVersion != "1.0" || !got.PoweredOff {
		t.Fatalf("update touched wrong fields: %+v", got)
	}
	if err := s.UpdateServer(Server{ID: 999, Name: "zz"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	if err := s.UpdateServer(Server{ID: c, Name: "b", Group: "g1"}); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("want ErrNameTaken, got %v", err)
	}

	list, err := s.ListServers()
	if err != nil || len(list) != 3 {
		t.Fatal(list, err)
	}
	if list[0].ID != b || list[1].ID != c || list[2].ID != a { // group, name: g1/b, g1/c, g2/a2
		t.Fatalf("order: %+v", list)
	}

	if err := s.DeleteServer(a); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetServer(a); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	if err := s.DeleteServer(a); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestServerNameUnique(t *testing.T) {
	s := newStore(t)
	mustServer(t, s, "x", "")
	if _, err := s.CreateServer(Server{Name: "x"}); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("want ErrNameTaken, got %v", err)
	}
}

func TestRangeBuckets(t *testing.T) {
	s := newStore(t)
	id := mustServer(t, s, "m", "")
	start := int64(29_000_000 - 29_000_000%15)
	for i := int64(0); i < 30; i++ {
		if err := s.InsertMinute(MinuteRow{ServerID: id, Minute: start + i, CPUAvg: float64(i), CPUMax: float64(i), MemPct: 10}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.Range(id, start, start+29, 15)
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	if rows[0].Minute != start || rows[0].CPUAvg != 7 || rows[0].CPUMax != 14 || rows[0].MemPct != 10 {
		t.Fatalf("%+v", rows[0])
	}
	if rows[1].Minute != start+15 || rows[1].CPUAvg != 22 || rows[1].CPUMax != 29 {
		t.Fatalf("%+v", rows[1])
	}
}

func TestEventsFilter(t *testing.T) {
	s := newStore(t)
	base := time.Now().Truncate(time.Millisecond)
	for i := 0; i < 6; i++ {
		e := Event{At: base.Add(time.Duration(i) * time.Second), ServerID: int64(1 + i%2), ServerName: "n", Kind: "audit", Msg: "m", Actor: "me"}
		if i >= 4 {
			e.Kind = "alert"
		}
		if err := s.AddEvent(e); err != nil {
			t.Fatal(err)
		}
	}
	all, _ := s.Events(EventFilter{})
	if len(all) != 6 || all[0].ID != 6 || all[5].ID != 1 {
		t.Fatalf("%+v", all)
	}
	if !all[5].At.Equal(base) {
		t.Fatalf("At round trip: %v vs %v", all[5].At, base)
	}
	if r, _ := s.Events(EventFilter{Kind: "alert"}); len(r) != 2 {
		t.Fatal(r)
	}
	if r, _ := s.Events(EventFilter{ServerID: 1}); len(r) != 3 {
		t.Fatal(r)
	}
	if r, _ := s.Events(EventFilter{BeforeID: 4}); len(r) != 3 || r[0].ID != 3 {
		t.Fatal(r)
	}
	if r, _ := s.Events(EventFilter{Limit: 2}); len(r) != 2 {
		t.Fatal(r)
	}
}

func TestDeleteServerKeepsHistory(t *testing.T) {
	s := newStore(t)
	id := mustServer(t, s, "gone", "")
	must(t, s.AddEvent(Event{At: time.Now(), ServerID: id, ServerName: "gone", Kind: "audit", Msg: "x"}))
	must(t, s.InsertMinute(MinuteRow{ServerID: id, Minute: 1}))
	must(t, s.SetAlert(AlertKey{id, "cpu"}, true))
	if a, err := s.ActiveAlerts(); err != nil || len(a) != 1 {
		t.Fatal(a, err)
	}
	if err := s.DeleteServer(id); err != nil {
		t.Fatal(err)
	}
	ev, _ := s.Events(EventFilter{})
	if len(ev) != 1 || ev[0].ServerName != "gone" {
		t.Fatal(ev)
	}
	if a, _ := s.ActiveAlerts(); len(a) != 0 {
		t.Fatal(a)
	}
	if r, _ := s.Range(id, 0, 10, 1); len(r) != 1 {
		t.Fatal("metrics should remain", r)
	}
}

func TestCleanup(t *testing.T) {
	s := newStore(t)
	now := time.Now()
	day := 24 * time.Hour
	for _, d := range []int{31, 29} {
		must(t, s.InsertMinute(MinuteRow{ServerID: 1, Minute: now.Add(-time.Duration(d)*day).Unix() / 60}))
	}
	for _, d := range []time.Duration{366, 29} {
		must(t, s.AddEvent(Event{At: now.Add(-d * day), Kind: "audit"}))
	}
	if err := s.Cleanup(now); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.Range(1, 0, now.Unix()/60, 1); len(r) != 1 {
		t.Fatal(r)
	}
	if e, _ := s.Events(EventFilter{}); len(e) != 1 {
		t.Fatal(e)
	}
}

func TestSettingsJSON(t *testing.T) {
	s := newStore(t)
	type th struct{ CPU, Mem float64 }
	var got th
	if found, err := s.GetSetting("thresholds", &got); found || err != nil {
		t.Fatal(found, err)
	}
	want := th{80, 90}
	if err := s.SetSetting("thresholds", want); err != nil {
		t.Fatal(err)
	}
	if found, err := s.GetSetting("thresholds", &got); !found || err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal(found, err, got)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestAlertStatePersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	s, err := Open(path)
	must(t, err)
	k := AlertKey{1, "disk"}
	must(t, s.SetAlert(k, true))
	must(t, s.SetAlert(k, true))
	if a, err := s.ActiveAlerts(); err != nil || len(a) != 1 || !a[k] {
		t.Fatal(a, err)
	}
	must(t, s.Close())

	s, err = Open(path) // restart on an existing DB
	must(t, err)
	defer s.Close()
	if a, err := s.ActiveAlerts(); err != nil || len(a) != 1 || !a[k] {
		t.Fatal("lost after reopen:", a, err)
	}
	must(t, s.SetAlert(k, false))
	if a, err := s.ActiveAlerts(); err != nil || len(a) != 0 {
		t.Fatal(a, err)
	}
}
