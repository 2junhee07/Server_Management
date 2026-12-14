package store

import "time"

// Event Kind is "audit" or "alert". ServerName is denormalized so history outlives the server.
type Event struct {
	ID                           int64
	At                           time.Time
	ServerID                     int64
	ServerName, Kind, Msg, Actor string
}

type EventFilter struct {
	ServerID int64  // 0 = any
	Kind     string // "" = any
	BeforeID int64  // >0 = id < BeforeID
	Limit    int    // <=0 = 50, max 200
}

func (s *Store) AddEvent(e Event) error {
	_, err := s.db.Exec(`INSERT INTO events (at, server_id, server_name, kind, msg, actor) VALUES (?,?,?,?,?,?)`,
		e.At.UnixMilli(), e.ServerID, e.ServerName, e.Kind, e.Msg, e.Actor)
	return err
}

// Events returns matching events, newest first.
func (s *Store) Events(f EventFilter) ([]Event, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.Limit > 200 {
		f.Limit = 200
	}
	rows, err := s.db.Query(`SELECT id, at, server_id, server_name, kind, msg, actor FROM events
		WHERE (?1=0 OR server_id=?1) AND (?2='' OR kind=?2) AND (?3<=0 OR id<?3) ORDER BY id DESC LIMIT ?4`,
		f.ServerID, f.Kind, f.BeforeID, f.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var at int64
		if err := rows.Scan(&e.ID, &at, &e.ServerID, &e.ServerName, &e.Kind, &e.Msg, &e.Actor); err != nil {
			return nil, err
		}
		e.At = time.UnixMilli(at)
		out = append(out, e)
	}
	return out, rows.Err()
}
