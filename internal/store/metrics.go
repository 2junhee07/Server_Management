package store

import (
	"database/sql"
	"time"
)

type MinuteRow struct {
	ServerID, Minute                              int64
	CPUAvg, CPUMax, MemPct, DiskPct, RxBps, TxBps float64
	PowerAvg, PowerMax                            *float64
}

func (s *Store) InsertMinute(r MinuteRow) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO metrics_1m (server_id, minute, cpu_avg, cpu_max, mem_pct, disk_pct, rx_bps, tx_bps, power_avg, power_max) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		r.ServerID, r.Minute, r.CPUAvg, r.CPUMax, r.MemPct, r.DiskPct, r.RxBps, r.TxBps, r.PowerAvg, r.PowerMax)
	return err
}

func nullPtr(n sql.NullFloat64) *float64 {
	if !n.Valid {
		return nil
	}
	return &n.Float64
}

func (s *Store) PowerMaxSince(id, fromMin int64) (*float64, error) {
	var n sql.NullFloat64
	err := s.db.QueryRow(`SELECT MAX(power_max) FROM metrics_1m WHERE server_id=? AND minute>=?`, id, fromMin).Scan(&n)
	return nullPtr(n), err
}

func (s *Store) Range(id, fromMin, toMin, bucketMin int64) ([]MinuteRow, error) {
	if bucketMin < 1 {
		bucketMin = 1
	}
	rows, err := s.db.Query(`SELECT (minute/?)*? AS b, AVG(cpu_avg), MAX(cpu_max), AVG(mem_pct), AVG(disk_pct), AVG(rx_bps), AVG(tx_bps), AVG(power_avg), MAX(power_max)
		FROM metrics_1m WHERE server_id=? AND minute>=? AND minute<=? GROUP BY b ORDER BY b`,
		bucketMin, bucketMin, id, fromMin, toMin)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MinuteRow
	for rows.Next() {
		r := MinuteRow{ServerID: id}
		var pa, pm sql.NullFloat64
		if err := rows.Scan(&r.Minute, &r.CPUAvg, &r.CPUMax, &r.MemPct, &r.DiskPct, &r.RxBps, &r.TxBps, &pa, &pm); err != nil {
			return nil, err
		}
		r.PowerAvg, r.PowerMax = nullPtr(pa), nullPtr(pm)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) Cleanup(now time.Time) error {
	if _, err := s.db.Exec(`DELETE FROM metrics_1m WHERE minute < ?`, now.Unix()/60-30*24*60); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM events WHERE at < ?`, now.Add(-365*24*time.Hour).UnixMilli())
	return err
}
