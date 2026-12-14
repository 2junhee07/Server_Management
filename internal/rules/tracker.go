package rules

import "time"

type Thresholds struct {
	OfflineMin int     `json:"offline_min"`
	DiskPct    float64 `json:"disk_pct"`
	CPUPct     float64 `json:"cpu_pct"`
	MemPct     float64 `json:"mem_pct"`
	CPUOn      bool    `json:"cpu_on"`
	MemOn      bool    `json:"mem_on"`
}

var DefaultThresholds = Thresholds{5, 85, 90, 90, false, false}

const (
	OfflineAfter = 10 * time.Second
	SustainFor   = 5 * time.Minute
)

type Status string

const (
	StatusOK      Status = "ok"
	StatusWarn    Status = "warn"
	StatusOffline Status = "offline"
	StatusOff     Status = "off"
)

type Cond string

const (
	CondOffline Cond = "offline"
	CondDisk    Cond = "disk"
	CondCPU     Cond = "cpu"
	CondMem     Cond = "mem"
)

var condOrder = []Cond{CondOffline, CondDisk, CondCPU, CondMem}

type Tracker struct {
	LastAt, Since           time.Time
	PoweredOff              bool
	DiskPct, CPUPct, MemPct float64
	cpuSince, memSince      time.Time
}

func (t *Tracker) Observe(now time.Time, cpu, mem, disk float64, th Thresholds) {
	if !t.LastAt.IsZero() && now.Sub(t.LastAt) >= OfflineAfter {
		t.cpuSince, t.memSince = time.Time{}, time.Time{}
	}
	t.cpuSince = streak(t.cpuSince, now, cpu >= th.CPUPct)
	t.memSince = streak(t.memSince, now, mem >= th.MemPct)
	t.LastAt, t.CPUPct, t.MemPct, t.DiskPct = now, cpu, mem, disk
}

func streak(start, now time.Time, over bool) time.Time {
	if !over {
		return time.Time{}
	}
	if start.IsZero() {
		return now
	}
	return start
}

func (t *Tracker) Evaluate(now time.Time, th Thresholds) (Status, map[Cond]bool) {
	if t.PoweredOff {
		return StatusOff, map[Cond]bool{}
	}
	if t.LastAt.IsZero() || now.Sub(t.LastAt) >= OfflineAfter {
		from := t.LastAt
		if t.Since.After(from) {
			from = t.Since
		}
		c := map[Cond]bool{}

		if now.Sub(from) >= time.Duration(th.OfflineMin)*time.Minute {
			c[CondOffline] = true
		}
		return StatusOffline, c
	}
	sustained := func(on bool, start time.Time) bool {
		return on && !start.IsZero() && now.Sub(start) >= SustainFor
	}
	c := map[Cond]bool{
		CondOffline: false,
		CondDisk:    t.DiskPct >= th.DiskPct,
		CondCPU:     sustained(th.CPUOn, t.cpuSince),
		CondMem:     sustained(th.MemOn, t.memSince),
	}
	if c[CondDisk] || c[CondCPU] || c[CondMem] {
		return StatusWarn, c
	}
	return StatusOK, c
}
