package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestPowerRoundTrip(t *testing.T) {
	s := newStore(t)
	id := mustServer(t, s, "p", "")
	w := func(v float64) *float64 { return &v }
	must(t, s.InsertMinute(MinuteRow{ServerID: id, Minute: 100, PowerAvg: w(100), PowerMax: w(150)}))
	must(t, s.InsertMinute(MinuteRow{ServerID: id, Minute: 101, PowerAvg: w(200), PowerMax: w(260)}))
	must(t, s.InsertMinute(MinuteRow{ServerID: id, Minute: 102}))
	rows, err := s.Range(id, 100, 102, 15)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if rows[0].PowerAvg == nil || *rows[0].PowerAvg != 150 || *rows[0].PowerMax != 260 {
		t.Fatalf("%+v", rows[0])
	}
	if m, err := s.PowerMaxSince(id, 101); err != nil || m == nil || *m != 260 {
		t.Fatal(m, err)
	}
	if m, err := s.PowerMaxSince(id, 102); err != nil || m != nil {
		t.Fatal(m, err)
	}
	if r, _ := s.Range(id, 102, 102, 1); len(r) != 1 || r[0].PowerAvg != nil {
		t.Fatalf("%+v", r)
	}
}

func TestMigrateV1AddsPower(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(schemaV1 + "; PRAGMA user_version = 1;"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO metrics_1m (server_id, minute, cpu_avg) VALUES (1, 5, 42)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, err := s.Range(1, 0, 10, 1)
	if err != nil || len(rows) != 1 || rows[0].CPUAvg != 42 || rows[0].PowerAvg != nil {
		t.Fatal(rows, err)
	}
	var v int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v != 2 {
		t.Fatal(v, err)
	}
}
