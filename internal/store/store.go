package store

import (
	"database/sql"
	"errors"
	"net/url"
	"strings"

	_ "modernc.org/sqlite"
)

var (
	ErrNotFound  = errors.New("store: not found")
	ErrNameTaken = errors.New("store: server name already taken")
)

var pathEscaper = strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23")

type Store struct{ db *sql.DB }

const schemaV1 = `
CREATE TABLE servers (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL UNIQUE,
	grp TEXT NOT NULL DEFAULT '',
	host TEXT NOT NULL DEFAULT '',
	port INTEGER NOT NULL DEFAULT 22,
	user TEXT NOT NULL DEFAULT '',
	host_key TEXT NOT NULL DEFAULT '',
	agent_version TEXT NOT NULL DEFAULT '',
	sysinfo_json TEXT NOT NULL DEFAULT '',
	powered_off INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE TABLE metrics_1m (
	server_id INTEGER NOT NULL,
	minute INTEGER NOT NULL,
	cpu_avg REAL NOT NULL DEFAULT 0,
	cpu_max REAL NOT NULL DEFAULT 0,
	mem_pct REAL NOT NULL DEFAULT 0,
	disk_pct REAL NOT NULL DEFAULT 0,
	rx_bps REAL NOT NULL DEFAULT 0,
	tx_bps REAL NOT NULL DEFAULT 0,
	PRIMARY KEY (server_id, minute)
);
CREATE TABLE events (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	at INTEGER NOT NULL,
	server_id INTEGER NOT NULL DEFAULT 0,
	server_name TEXT NOT NULL DEFAULT '',
	kind TEXT NOT NULL,
	msg TEXT NOT NULL DEFAULT '',
	actor TEXT NOT NULL DEFAULT ''
);
CREATE INDEX events_at ON events(at);
CREATE INDEX events_server ON events(server_id);
CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE alert_state (
	server_id INTEGER NOT NULL,
	cond TEXT NOT NULL,
	PRIMARY KEY (server_id, cond)
);`

const schemaV2 = `
ALTER TABLE metrics_1m ADD COLUMN power_avg REAL;
ALTER TABLE metrics_1m ADD COLUMN power_max REAL;`

func Open(path string) (*Store, error) {
	q := url.Values{"_pragma": {"busy_timeout(5000)", "journal_mode(WAL)", "foreign_keys(1)"}}
	db, err := sql.Open("sqlite", "file:"+pathEscaper.Replace(path)+"?"+strings.ReplaceAll(q.Encode(), "+", "%20"))
	if err != nil {
		return nil, err
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v < 1 {
		if _, err := tx.Exec(schemaV1); err != nil {
			return err
		}
		if _, err := tx.Exec("PRAGMA user_version = 1"); err != nil {
			return err
		}
	}
	if v < 2 {
		if _, err := tx.Exec(schemaV2); err != nil {
			return err
		}
		if _, err := tx.Exec("PRAGMA user_version = 2"); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
