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
	pwN, pwSum, pwMax               float64
}

type MinuteAgg struct{ cur map[int64]*acc }

func (a *MinuteAgg) Add(serverID int64, ts time.Time, cpu, mem, disk, rx, tx float64, power *float64) *store.MinuteRow {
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
		if c.pwN > 0 {
			avg, peak := c.pwSum/c.pwN, c.pwMax
			done.PowerAvg, done.PowerMax = &avg, &peak
		}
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
	if power != nil {
		if c.pwN == 0 || *power > c.pwMax {
			c.pwMax = *power
		}
		c.pwN++
		c.pwSum += *power
	}
	return done
}
