package store

import (
	"database/sql"
	"encoding/json"
)

// GetSetting unmarshals the JSON value for key into dst; a missing key gives found=false.
func (s *Store) GetSetting(key string, dst any) (bool, error) {
	var raw string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&raw)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(raw), dst)
}

func (s *Store) SetSetting(key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT OR REPLACE INTO settings (key, value) VALUES (?,?)`, key, string(b))
	return err
}

type AlertKey struct {
	ServerID int64
	Cond     string
}

func (s *Store) ActiveAlerts() (map[AlertKey]bool, error) {
	rows, err := s.db.Query(`SELECT server_id, cond FROM alert_state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[AlertKey]bool{}
	for rows.Next() {
		var k AlertKey
		if err := rows.Scan(&k.ServerID, &k.Cond); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

func (s *Store) SetAlert(k AlertKey, active bool) error {
	if active {
		_, err := s.db.Exec(`INSERT OR IGNORE INTO alert_state (server_id, cond) VALUES (?,?)`, k.ServerID, k.Cond)
		return err
	}
	_, err := s.db.Exec(`DELETE FROM alert_state WHERE server_id=? AND cond=?`, k.ServerID, k.Cond)
	return err
}
