package rules

import (
	"time"

	"github.com/2junhee07/Server_Management/internal/store"
)

type acc struct {
	minute                          int64
	n                               float64
	cpuSum, cpuMax, memSum, diskMax float64
	rxSum, txSum                    float64
}

// MinuteAgg builds per-minute rows per server. Not goroutine-safe; the manager locks.
type MinuteAgg struct{ cur map[int64]*acc }

// Add returns the finished row when ts falls in a later minute than the
// server's open one; otherwise nil. Earlier-minute samples fold into the open minute.
func (a *MinuteAgg) Add(serverID int64, ts time.Time, cpu, mem, disk, rx, tx float64) *store.MinuteRow {
	if a.cur == nil {
		a.cur = map[int64]*acc{}
	}
	minute := ts.Unix() / 60
	var done *store.MinuteRow
	c := a.cur[serverID]
	if c != nil && minute > c.minute {
		done = &store.MinuteRow{ServerID: serverID, Minute: c.minute,
			CPUAvg: c.cpuSum / c.n, CPUMax: c.cpuMax, MemPct: c.memSum / c.n,
			DiskPct: c.diskMax, RxBps: c.rxSum / c.n, TxBps: c.txSum / c.n}
		c = nil
	}
	if c == nil {
		c = &acc{minute: minute, cpuMax: cpu, diskMax: disk}
		a.cur[serverID] = c
	}
	c.n++
	c.cpuSum += cpu
	c.memSum += mem
	c.rxSum += rx
	c.txSum += tx
	if cpu > c.cpuMax {
		c.cpuMax = cpu
	}
	if disk > c.diskMax {
		c.diskMax = disk
	}
	return done
}
