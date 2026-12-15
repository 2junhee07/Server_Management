package rules

import (
	"errors"
	"testing"
	"time"

	"github.com/2junhee07/Server_Management/internal/store"
)

var t0 = time.Date(2026, 1, 1, 12, 0, 1, 0, time.UTC)

func TestStatusOnlineOK(t *testing.T) {
	tr := &Tracker{LastAt: t0.Add(-3 * time.Second), DiskPct: 50}
	on := DefaultThresholds
	on.CPUOn, on.MemOn = true, true
	for th, n := range map[Thresholds]int{DefaultThresholds: 2, on: 4} {
		st, c := tr.Evaluate(t0, th)
		if st != StatusOK || len(c) != n {
			t.Fatalf("st=%s c=%v", st, c)
		}
		for k, v := range c {
			if v {
				t.Fatalf("%s true", k)
			}
		}
	}
}

func TestDisablingCPUHoldsAlert(t *testing.T) {
	on := DefaultThresholds
	on.CPUOn = true
	tr := &Tracker{}
	end := t0.Add(5 * time.Minute)
	feed(tr, t0, end, 95, on)
	m := NewMachine(nil, func(store.AlertKey, bool) error { return nil })
	if _, c := tr.Evaluate(end, on); len(m.Step(1, c)) != 1 {
		t.Fatalf("cpu not entered: %v", c)
	}
	st, c := tr.Evaluate(end, DefaultThresholds)
	if _, ok := c[CondCPU]; ok || st != StatusOK {
		t.Fatalf("st=%s c=%v", st, c)
	}
	if got := m.Step(1, c); len(got) != 0 {
		t.Fatalf("turning cpu alerts off sent %v", got)
	}
}

func TestStatusOfflineAfter10s(t *testing.T) {
	tr := &Tracker{LastAt: t0.Add(-10 * time.Second)}
	if st, _ := tr.Evaluate(t0, DefaultThresholds); st != StatusOffline {
		t.Fatal(st)
	}
}

func TestStatusWarnDisk(t *testing.T) {
	tr := &Tracker{LastAt: t0, DiskPct: 85}
	st, c := tr.Evaluate(t0, DefaultThresholds)
	if st != StatusWarn || !c[CondDisk] {
		t.Fatalf("st=%s c=%v", st, c)
	}
}

func feed(tr *Tracker, from, to time.Time, cpu float64, th Thresholds) {
	for ts := from; !ts.After(to); ts = ts.Add(2 * time.Second) {
		tr.Observe(ts, cpu, 0, 0, th)
	}
}

func TestCPUNeedsSustainAndEnabled(t *testing.T) {
	off := DefaultThresholds
	tr := &Tracker{}
	feed(tr, t0, t0.Add(6*time.Minute), 99, off)
	if _, c := tr.Evaluate(t0.Add(6*time.Minute), off); c[CondCPU] {
		t.Fatal("cpu fired while CPUOn=false")
	}
	on := DefaultThresholds
	on.CPUOn = true
	tr = &Tracker{}
	feed(tr, t0, t0.Add(4*time.Minute+58*time.Second), 95, on)
	if _, c := tr.Evaluate(t0.Add(4*time.Minute+59*time.Second), on); c[CondCPU] {
		t.Fatal("cpu at 4m59s")
	}
	feed(tr, t0.Add(5*time.Minute), t0.Add(5*time.Minute), 95, on)
	if _, c := tr.Evaluate(t0.Add(5*time.Minute), on); !c[CondCPU] {
		t.Fatal("no cpu at 5m")
	}

	d := t0.Add(5*time.Minute + 2*time.Second)
	tr.Observe(d, 89, 0, 0, on)
	feed(tr, d.Add(2*time.Second), d.Add(5*time.Minute+2*time.Second), 95, on)
	if _, c := tr.Evaluate(d.Add(5*time.Minute-2*time.Second), on); c[CondCPU] {
		t.Fatal("streak not reset")
	}
	if _, c := tr.Evaluate(d.Add(5*time.Minute+2*time.Second), on); !c[CondCPU] {
		t.Fatal("no cpu 5m after restart")
	}
}

func TestCPUDataGapRestartsStreak(t *testing.T) {
	on := DefaultThresholds
	on.CPUOn = true
	tr := &Tracker{}
	end := t0.Add(4 * time.Minute)
	feed(tr, t0, end, 95, on)
	gap := end.Add(15 * time.Second)
	eval := gap.Add(time.Minute)
	feed(tr, gap, eval, 95, on)
	st, c := tr.Evaluate(eval, on)
	if st == StatusOffline || c[CondCPU] {
		t.Fatalf("st=%s c=%v: streak survived data gap", st, c)
	}
}

func TestOfflineCondAfter5Min(t *testing.T) {
	th := DefaultThresholds
	tr := &Tracker{LastAt: t0.Add(-4*time.Minute - 59*time.Second)}
	if _, c := tr.Evaluate(t0, th); c[CondOffline] {
		t.Fatal("4m59s")
	}
	tr.LastAt = t0.Add(-5 * time.Minute)
	if _, c := tr.Evaluate(t0, th); !c[CondOffline] {
		t.Fatal("5m")
	}
}

func TestOfflineCountsFromHubStart(t *testing.T) {
	th := DefaultThresholds
	tr := &Tracker{Since: t0.Add(-4 * time.Minute)}
	if _, c := tr.Evaluate(t0, th); c[CondOffline] {
		t.Fatal("4m")
	}
	tr.Since = t0.Add(-5 * time.Minute)
	if _, c := tr.Evaluate(t0, th); !c[CondOffline] {
		t.Fatal("5m")
	}
}

func TestPoweredOff(t *testing.T) {
	tr := &Tracker{PoweredOff: true, LastAt: t0}
	st, c := tr.Evaluate(t0, DefaultThresholds)
	if st != StatusOff || len(c) != 0 {
		t.Fatalf("st=%s c=%v", st, c)
	}
}

func TestOfflineKeepsMetricConds(t *testing.T) {
	tr := &Tracker{LastAt: t0.Add(-time.Minute)}
	_, c := tr.Evaluate(t0, DefaultThresholds)
	for _, k := range []Cond{CondDisk, CondCPU, CondMem} {
		if _, ok := c[k]; ok {
			t.Fatalf("offline map has %s: %v", k, c)
		}
	}
	m := NewMachine(map[store.AlertKey]bool{{ServerID: 1, Cond: "disk"}: true}, func(store.AlertKey, bool) error { return nil })
	if got := m.Step(1, c); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
	if !m.state[store.AlertKey{ServerID: 1, Cond: "disk"}] {
		t.Fatal("disk state lost")
	}
}

func TestMachineEnterOnceRecoverOnce(t *testing.T) {
	saves := 0
	m := NewMachine(nil, func(store.AlertKey, bool) error { saves++; return nil })
	step := func(v bool) []Transition { return m.Step(1, map[Cond]bool{CondDisk: v}) }
	if got := step(true); len(got) != 1 || !got[0].Entered || got[0].Cond != CondDisk || got[0].ServerID != 1 {
		t.Fatalf("1: %v", got)
	}
	if got := step(true); len(got) != 0 {
		t.Fatalf("2: %v", got)
	}
	if got := step(false); len(got) != 1 || got[0].Entered {
		t.Fatalf("3: %v", got)
	}
	if saves != 2 {
		t.Fatalf("saves=%d", saves)
	}
}

func TestMachineRestoresState(t *testing.T) {
	m := NewMachine(map[store.AlertKey]bool{{ServerID: 1, Cond: "offline"}: true}, func(store.AlertKey, bool) error { return nil })
	if got := m.Step(1, map[Cond]bool{CondOffline: true}); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestMachineSaveFailureStillAlerts(t *testing.T) {
	fail := true
	m := NewMachine(nil, func(store.AlertKey, bool) error {
		if fail {
			return errors.New("db")
		}
		return nil
	})
	c := map[Cond]bool{CondDisk: true}
	if got := m.Step(1, c); len(got) != 1 || !got[0].Entered {
		t.Fatalf("on failure: %v", got)
	}
	fail = false
	if got := m.Step(1, c); len(got) != 0 {
		t.Fatalf("dup: %v", got)
	}
}

func TestRestartNoDuplicateOffline(t *testing.T) {
	th := DefaultThresholds
	m := NewMachine(map[store.AlertKey]bool{{ServerID: 1, Cond: "offline"}: true}, func(store.AlertKey, bool) error { return nil })
	tr := &Tracker{Since: t0}
	for i := 0; i <= 360; i++ {
		now := t0.Add(time.Duration(i) * time.Second)
		_, c := tr.Evaluate(now, th)
		if got := m.Step(1, c); len(got) != 0 {
			t.Fatalf("t+%ds: %v", i, got)
		}
	}
	now := t0.Add(361 * time.Second)
	tr.Observe(now, 0, 0, 0, th)
	_, c := tr.Evaluate(now, th)
	got := m.Step(1, c)
	if len(got) != 1 || got[0].Cond != CondOffline || got[0].Entered {
		t.Fatalf("got %v", got)
	}
}

func TestMinuteAgg(t *testing.T) {
	var a MinuteAgg
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	if r := a.Add(1, base.Add(1*time.Second), 10, 40, 50, 100, 10, nil); r != nil {
		t.Fatal(r)
	}
	if r := a.Add(1, base.Add(31*time.Second), 30, 60, 70, 300, 30, nil); r != nil {
		t.Fatal(r)
	}
	r := a.Add(1, base.Add(61*time.Second), 5, 5, 5, 5, 5, nil)
	if r == nil || r.Minute != base.Unix()/60 || r.ServerID != 1 {
		t.Fatalf("%+v", r)
	}
	if r.CPUAvg != 20 || r.CPUMax != 30 || r.DiskPct != 70 || r.MemPct != 50 || r.RxBps != 200 || r.TxBps != 20 {
		t.Fatalf("%+v", r)
	}
	if r.PowerAvg != nil || r.PowerMax != nil {
		t.Fatalf("no power samples, got avg=%v max=%v", r.PowerAvg, r.PowerMax)
	}
}

func TestMinuteAggPower(t *testing.T) {
	var a MinuteAgg
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	w := func(v float64) *float64 { return &v }
	a.Add(1, base.Add(1*time.Second), 0, 0, 0, 0, 0, w(100))
	a.Add(1, base.Add(3*time.Second), 0, 0, 0, 0, 0, nil)
	a.Add(1, base.Add(5*time.Second), 0, 0, 0, 0, 0, w(140))
	r := a.Add(1, base.Add(61*time.Second), 0, 0, 0, 0, 0, w(1))
	if r == nil || r.PowerAvg == nil || *r.PowerAvg != 120 || *r.PowerMax != 140 {
		t.Fatalf("%+v", r)
	}
}

func TestMinuteAggBackwardsSample(t *testing.T) {
	var a MinuteAgg
	base := time.Date(2026, 1, 1, 12, 5, 0, 0, time.UTC)
	a.Add(1, base.Add(1*time.Second), 10, 0, 0, 0, 0, nil)
	if r := a.Add(1, base.Add(-30*time.Second), 30, 0, 0, 0, 0, nil); r != nil {
		t.Fatalf("backwards flushed: %+v", r)
	}
	r := a.Add(1, base.Add(61*time.Second), 0, 0, 0, 0, 0, nil)
	if r == nil || r.Minute != base.Unix()/60 || r.CPUAvg != 20 || r.CPUMax != 30 {
		t.Fatalf("%+v", r)
	}
}
