package store

import "time"

// MinuteRow is one per-minute sample; Minute is unix minutes.
type MinuteRow struct {
	ServerID, Minute                              int64
	CPUAvg, CPUMax, MemPct, DiskPct, RxBps, TxBps float64
}

func (s *Store) InsertMinute(r MinuteRow) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO metrics_1m (server_id, minute, cpu_avg, cpu_max, mem_pct, disk_pct, rx_bps, tx_bps) VALUES (?,?,?,?,?,?,?,?)`,
		r.ServerID, r.Minute, r.CPUAvg, r.CPUMax, r.MemPct, r.DiskPct, r.RxBps, r.TxBps)
	return err
}

// Range returns rows with fromMin <= minute <= toMin, averaged into bucketMin-minute buckets (Minute = bucket start).
func (s *Store) Range(id, fromMin, toMin, bucketMin int64) ([]MinuteRow, error) {
	if bucketMin < 1 {
		bucketMin = 1
	}
	rows, err := s.db.Query(`SELECT (minute/?)*? AS b, AVG(cpu_avg), MAX(cpu_max), AVG(mem_pct), AVG(disk_pct), AVG(rx_bps), AVG(tx_bps)
		FROM metrics_1m WHERE server_id=? AND minute>=? AND minute<=? GROUP BY b ORDER BY b`,
		bucketMin, bucketMin, id, fromMin, toMin)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MinuteRow
	for rows.Next() {
		r := MinuteRow{ServerID: id}
		if err := rows.Scan(&r.Minute, &r.CPUAvg, &r.CPUMax, &r.MemPct, &r.DiskPct, &r.RxBps, &r.TxBps); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Cleanup drops metrics older than 30 days and events older than 365 days.
func (s *Store) Cleanup(now time.Time) error {
	if _, err := s.db.Exec(`DELETE FROM metrics_1m WHERE minute < ?`, now.Unix()/60-30*24*60); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM events WHERE at < ?`, now.Add(-365*24*time.Hour).UnixMilli())
	return err
}
