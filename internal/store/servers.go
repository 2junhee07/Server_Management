package store

import (
	"database/sql"
	"time"
)

type Server struct {
	ID                                       int64
	Name, Group, Host                        string
	Port                                     int
	User, HostKey, AgentVersion, SysInfoJSON string
	PoweredOff                               bool
	CreatedAt, UpdatedAt                     time.Time
}

const serverCols = `id, name, grp, host, port, user, host_key, agent_version, sysinfo_json, powered_off, created_at, updated_at`

type scanner interface{ Scan(...any) error }

func scanServer(r scanner) (Server, error) {
	var v Server
	var c, u int64
	err := r.Scan(&v.ID, &v.Name, &v.Group, &v.Host, &v.Port, &v.User, &v.HostKey, &v.AgentVersion, &v.SysInfoJSON, &v.PoweredOff, &c, &u)
	v.CreatedAt, v.UpdatedAt = time.Unix(c, 0), time.Unix(u, 0)
	return v, err
}

func (s *Store) CreateServer(v Server) (int64, error) {
	now := time.Now().Unix()
	res, err := s.db.Exec(`INSERT INTO servers (name, grp, host, port, user, host_key, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?)`,
		v.Name, v.Group, v.Host, v.Port, v.User, v.HostKey, now, now)
	if isUnique(err) {
		return 0, ErrNameTaken
	}
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateServer changes the editable fields only; agent info and powered_off have their own setters.
func (s *Store) UpdateServer(v Server) error {
	res, err := s.db.Exec(`UPDATE servers SET name=?, grp=?, host=?, port=?, user=?, host_key=?, updated_at=? WHERE id=?`,
		v.Name, v.Group, v.Host, v.Port, v.User, v.HostKey, time.Now().Unix(), v.ID)
	if isUnique(err) {
		return ErrNameTaken
	}
	return affected(res, err)
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteServer(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := affected(tx.Exec(`DELETE FROM servers WHERE id=?`, id)); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM alert_state WHERE server_id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetServer(id int64) (Server, error) {
	v, err := scanServer(s.db.QueryRow(`SELECT `+serverCols+` FROM servers WHERE id=?`, id))
	if err == sql.ErrNoRows {
		return v, ErrNotFound
	}
	return v, err
}

func (s *Store) ListServers() ([]Server, error) {
	rows, err := s.db.Query(`SELECT ` + serverCols + ` FROM servers ORDER BY grp, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Server
	for rows.Next() {
		v, err := scanServer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) SetPoweredOff(id int64, off bool) error {
	return affected(s.db.Exec(`UPDATE servers SET powered_off=? WHERE id=?`, off, id))
}

func (s *Store) SetAgentInfo(id int64, version, sysJSON string) error {
	return affected(s.db.Exec(`UPDATE servers SET agent_version=?, sysinfo_json=? WHERE id=?`, version, sysJSON, id))
}
