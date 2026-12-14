package conn

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/2junhee07/Server_Management/internal/install"
	"github.com/2junhee07/Server_Management/internal/notify"
	"github.com/2junhee07/Server_Management/internal/proto"
	"github.com/2junhee07/Server_Management/internal/rules"
	"github.com/2junhee07/Server_Management/internal/sshtest"
	"github.com/2junhee07/Server_Management/internal/sshx"
	"github.com/2junhee07/Server_Management/internal/store"
)

var t0 = time.Date(2026, 12, 14, 12, 0, 30, 0, time.UTC)

const (
	versionCmd   = "/usr/local/bin/server-hub-agent version"
	streamCmd    = "/usr/local/bin/server-hub-agent stream"
	uploadPrefix = `sh -c 't=$(mktemp /usr/local/bin/.server-hub-agent.XXXXXX) && cat > "$t" && [ "$(wc -c < "$t")" -eq 3 ]`
)

type fakeClock struct {
	mu     sync.Mutex
	t      time.Time
	onRead func()
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	t, onRead := c.t, c.onRead
	c.mu.Unlock()
	if onRead != nil {
		onRead()
	}
	return t
}

func (c *fakeClock) OnRead(f func()) {
	c.mu.Lock()
	c.onRead = f
	c.mu.Unlock()
}

func (c *fakeClock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type remote struct {
	feed        chan string
	hangVersion chan struct{}
	streams     atomic.Int32
	active      atomic.Int32

	mu      sync.Mutex
	version string
	upload  []byte
}

func (r *remote) handle(user, cmd string, stdin io.Reader, stdout, stderr io.Writer) int {
	switch {
	case cmd == versionCmd && r.hangVersion != nil:
		<-r.hangVersion
		return 1
	case cmd == versionCmd:
		r.mu.Lock()
		v := r.version
		r.mu.Unlock()
		fmt.Fprintln(stdout, v)
	case cmd == "uname -m":
		fmt.Fprintln(stdout, "x86_64")
	case strings.HasPrefix(cmd, uploadPrefix):
		b, _ := io.ReadAll(stdin)
		r.mu.Lock()
		r.upload, r.version = b, "new"
		r.mu.Unlock()
	case cmd == streamCmd:
		r.streams.Add(1)
		r.active.Add(1)
		defer r.active.Add(-1)
		eof := make(chan struct{})
		go func() {
			io.Copy(io.Discard, stdin)
			close(eof)
		}()
		for {
			select {
			case l := <-r.feed:
				fmt.Fprintln(stdout, l)
			case <-eof:
				return 0
			}
		}
	default:
		fmt.Fprintln(stderr, "unknown command")
		return 127
	}
	return 0
}

type alertCall struct {
	srv   store.Server
	t     rules.Transition
	value float64
}

type rig struct {
	t     *testing.T
	st    *store.Store
	m     *Manager
	rem   *remote
	ssh   *sshtest.Server
	clock *fakeClock
	id    int64
	dials atomic.Int32

	mu     sync.Mutex
	alerts []alertCall
}

func newSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func authorized(k ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
}

func checkNoLeaks(t *testing.T) {
	base := runtime.NumGoroutine()
	t.Cleanup(func() {
		deadline := time.Now().Add(5 * time.Second)
		for runtime.NumGoroutine() > base {
			if time.Now().After(deadline) {
				buf := make([]byte, 1<<20)
				t.Fatalf("goroutines %d > %d\n%s", runtime.NumGoroutine(), base, buf[:runtime.Stack(buf, true)])
			}
			time.Sleep(5 * time.Millisecond)
		}
	})
}

func newStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func newRig(t *testing.T, version string) *rig {
	t.Helper()
	checkNoLeaks(t)
	r := &rig{t: t, st: newStore(t), rem: &remote{feed: make(chan string), version: version}, clock: &fakeClock{t: t0}}
	hub, host := newSigner(t), newSigner(t)
	r.ssh = &sshtest.Server{Keys: map[string][]ssh.PublicKey{"root": {hub.PublicKey()}}, HostSigner: host, Handle: r.rem.handle}
	addr, port := sshtest.Start(t, r.ssh)
	var err error
	r.id, err = r.st.CreateServer(store.Server{Name: "web1", Group: "g", Host: addr, Port: port, User: "root", HostKey: authorized(host.PublicKey())})
	if err != nil {
		t.Fatal(err)
	}
	r.m = New(Deps{
		Store:  r.st,
		Signer: hub,
		Installer: &install.Installer{
			Agent:        func(string) ([]byte, error) { return []byte("bin"), nil },
			AgentVersion: "new",
			Dial:         sshx.Dial,
		},
		AgentVersion: "new",
		Dial: func(ctx context.Context, host string, port int, user string, a sshx.Auth, pinned string) (*sshx.Client, error) {
			r.dials.Add(1)
			return sshx.Dial(ctx, host, port, user, a, pinned)
		},
		Now: r.clock.Now,
		Alert: func(s store.Server, tr rules.Transition, v float64) {
			r.mu.Lock()
			r.alerts = append(r.alerts, alertCall{s, tr, v})
			r.mu.Unlock()
		},
	})
	r.m.tick = 5 * time.Millisecond
	r.m.wait = func(ctx context.Context, _ time.Duration) { sleepCtx(ctx, time.Millisecond) }
	return r
}

func startManager(t *testing.T, m *Manager) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	stop = func() {
		cancel()
		m.Wait()
	}
	t.Cleanup(stop)
	return stop
}

func (r *rig) send(l string) {
	r.t.Helper()
	select {
	case r.rem.feed <- l:
	case <-time.After(5 * time.Second):
		r.t.Fatalf("no stream took %s", l)
	}
}

func (r *rig) live() Live {
	r.t.Helper()
	s := r.m.Snapshot()
	if len(s) != 1 {
		r.t.Fatalf("snapshot %+v", s)
	}
	return s[0]
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func sampleLine(t *testing.T, s proto.Sample) string {
	t.Helper()
	b, err := json.Marshal(proto.Line{Type: "sample", Sample: &s})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func latestTS(l Live) int64 {
	if l.Sample == nil {
		return 0
	}
	return l.Sample.TS
}

func TestRateCounterReset(t *testing.T) {
	if got := Rate(1000, 500, 2*time.Second); got != 0 {
		t.Fatalf("reset: %v", got)
	}
	if got := Rate(0, 250_000, 2*time.Second); got != 1_000_000 {
		t.Fatalf("bps: %v", got)
	}
	if got := Rate(0, 250_000, 0); got != 0 {
		t.Fatalf("dt 0: %v", got)
	}
}

func TestNextBackoff(t *testing.T) {
	var d time.Duration
	for i, want := range []time.Duration{2, 4, 8, 16, 32, 60, 60} {
		if d = nextBackoff(d); d != want*time.Second {
			t.Fatalf("step %d: %v", i, d)
		}
	}
}

func TestManagerStreamsLive(t *testing.T) {
	r := newRig(t, "new")
	startManager(t, r.m)
	disks := []proto.Disk{{Mount: "/", Used: 30, Total: 100}, {Mount: "/data", Used: 20, Total: 50}}
	r.send(`{"type":"sysinfo","sys":{"os":"Ubuntu 24.04","hostname":"web1"}}`)
	r.send(sampleLine(t, proto.Sample{TS: 1, CPUPct: 10, MemUsed: 1, MemTotal: 4, Disks: disks}))
	r.send(`{"type":"sample",`)
	r.send(sampleLine(t, proto.Sample{TS: 3, CPUPct: 11, MemUsed: 1, MemTotal: 4, Disks: disks, NetRx: 250_000, NetTx: 50_000}))
	eventually(t, "sample 3", func() bool { return latestTS(r.live()) == 3 })
	r.clock.Add(2 * time.Second)
	r.send(sampleLine(t, proto.Sample{TS: 4, CPUPct: 12, MemUsed: 1, MemTotal: 4, Disks: disks, NetRx: 500_000, NetTx: 100_000}))
	eventually(t, "latest sample and ok", func() bool {
		l := r.live()
		return latestTS(l) == 4 && l.Status == rules.StatusOK
	})
	l := r.live()
	if l.ID != r.id || l.Name != "web1" || l.Err != "" || l.Sys == nil || l.Sys.Hostname != "web1" {
		t.Fatalf("%+v", l)
	}
	if l.RxBps != 1_000_000 || l.TxBps != 200_000 || l.DiskPct != 40 || !l.LastAt.Equal(t0.Add(2*time.Second)) || len(l.Conds) != 0 {
		t.Fatalf("%+v", l)
	}
	srv, err := r.st.GetServer(r.id)
	if err != nil || srv.AgentVersion != "new" {
		t.Fatalf("%+v %v", srv, err)
	}
	var sys proto.SysInfo
	if err := json.Unmarshal([]byte(srv.SysInfoJSON), &sys); err != nil || sys.OS != "Ubuntu 24.04" || sys.Hostname != "web1" {
		t.Fatalf("sysinfo %q %v", srv.SysInfoJSON, err)
	}
	if got := r.ssh.Cmds(); !slices.Equal(got, []string{versionCmd, streamCmd}) {
		t.Fatalf("cmds %q", got)
	}
	if c, err := r.m.Client(r.id); err != nil || c == nil {
		t.Fatalf("client %v %v", c, err)
	}
	if _, err := r.m.Client(r.id + 1); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("unknown id: %v", err)
	}
}

func TestManagerUploadsOnVersionMismatch(t *testing.T) {
	r := newRig(t, "old")
	startManager(t, r.m)
	r.send(sampleLine(t, proto.Sample{TS: 1}))
	eventually(t, "sample", func() bool { return latestTS(r.live()) == 1 })
	got := r.ssh.Cmds()
	if len(got) != 4 || got[0] != versionCmd || got[1] != "uname -m" || !strings.HasPrefix(got[2], uploadPrefix) || got[3] != streamCmd {
		t.Fatalf("cmds %q", got)
	}
	r.rem.mu.Lock()
	defer r.rem.mu.Unlock()
	if string(r.rem.upload) != "bin" {
		t.Fatalf("uploaded %q", r.rem.upload)
	}
}

func TestManagerHostKeyMismatch(t *testing.T) {
	r := newRig(t, "new")
	srv, _ := r.st.GetServer(r.id)
	srv.HostKey = authorized(newSigner(t).PublicKey())
	if err := r.st.UpdateServer(srv); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var waits []time.Duration
	r.m.wait = func(ctx context.Context, d time.Duration) {
		mu.Lock()
		waits = append(waits, d)
		mu.Unlock()
		sleepCtx(ctx, time.Millisecond)
	}
	r.m.tick = time.Hour
	startManager(t, r.m)
	eventually(t, "three backoffs", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(waits) >= 3
	})
	mu.Lock()
	got := slices.Clone(waits[:3])
	mu.Unlock()
	if !slices.Equal(got, []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second}) {
		t.Fatalf("backoffs %v", got)
	}
	if n := r.dials.Load(); n < 3 {
		t.Fatalf("dials %d", n)
	}
	l := r.live()
	if l.Status != rules.StatusOffline || l.Err != "호스트 키가 달라요" {
		t.Fatalf("%+v", l)
	}
	if c := r.ssh.Cmds(); len(c) != 0 {
		t.Fatalf("ran %q", c)
	}
	r.clock.Add(5*time.Minute - time.Second)
	r.m.evaluate()
	r.mu.Lock()
	early := len(r.alerts)
	r.mu.Unlock()
	if early != 0 {
		t.Fatalf("offline alert before 5m from hub start")
	}
	r.clock.Add(time.Second)
	r.m.evaluate()
	r.mu.Lock()
	alerts := slices.Clone(r.alerts)
	r.mu.Unlock()
	if len(alerts) != 1 || alerts[0].t != (rules.Transition{ServerID: r.id, Cond: rules.CondOffline, Entered: true}) || alerts[0].value != 0 {
		t.Fatalf("%+v", alerts)
	}
	evs, err := r.st.Events(store.EventFilter{Kind: "alert"})
	if err != nil || len(evs) != 1 || evs[0].Msg != notify.Message("web1", rules.CondOffline, true, 0, rules.DefaultThresholds) {
		t.Fatalf("%+v %v", evs, err)
	}
	if l := r.live(); l.Status != rules.StatusOffline || len(l.Conds) != 0 {
		t.Fatalf("%+v", l)
	}
}

func TestManagerWritesMinuteRows(t *testing.T) {
	r := newRig(t, "new")
	startManager(t, r.m)
	r.send(sampleLine(t, proto.Sample{TS: 1, CPUPct: 20, MemUsed: 1, MemTotal: 2, Disks: []proto.Disk{{Mount: "/", Used: 1, Total: 4}}}))
	eventually(t, "first sample", func() bool { return latestTS(r.live()) == 1 })
	r.clock.Add(40 * time.Second)
	r.send(sampleLine(t, proto.Sample{TS: 41, CPUPct: 30}))
	var rows []store.MinuteRow
	eventually(t, "minute row", func() bool {
		var err error
		rows, err = r.st.Range(r.id, 0, 1<<40, 1)
		return err == nil && len(rows) > 0
	})
	if len(rows) != 1 {
		t.Fatalf("%+v", rows)
	}
	w := store.MinuteRow{ServerID: r.id, Minute: t0.Unix() / 60, CPUAvg: 20, CPUMax: 20, MemPct: 50, DiskPct: 25}
	if rows[0] != w {
		t.Fatalf("%+v", rows[0])
	}
}

func TestManagerPoweredOffClears(t *testing.T) {
	r := newRig(t, "new")
	if err := r.st.SetPoweredOff(r.id, true); err != nil {
		t.Fatal(err)
	}
	r.m.tick = time.Hour
	startManager(t, r.m)
	poweredOff := func() bool {
		srv, err := r.st.GetServer(r.id)
		if err != nil {
			t.Fatal(err)
		}
		return srv.PoweredOff
	}
	statusAfter := func(ts int64) rules.Status {
		eventually(t, fmt.Sprintf("sample %d", ts), func() bool { return latestTS(r.live()) == ts })
		r.m.evaluate()
		return r.live().Status
	}
	if st := r.live().Status; st != rules.StatusOff {
		t.Fatal(st)
	}
	r.send(sampleLine(t, proto.Sample{TS: 1}))
	if st := statusAfter(1); st != rules.StatusOK || poweredOff() {
		t.Fatalf("loaded flag not cleared on first connection: %s", st)
	}
	if err := r.m.MarkPoweredOff(r.id); err != nil {
		t.Fatal(err)
	}
	r.send(sampleLine(t, proto.Sample{TS: 3}))
	if st := statusAfter(3); st != rules.StatusOff || !poweredOff() {
		t.Fatalf("same-stream sample cleared powered off: %s", st)
	}
	srv, _ := r.st.GetServer(r.id)
	r.m.Reconnect(srv)
	eventually(t, "reconnect", func() bool { return r.rem.streams.Load() == 2 && r.rem.active.Load() == 1 })
	r.send(sampleLine(t, proto.Sample{TS: 5}))
	if st := statusAfter(5); st != rules.StatusOK || poweredOff() {
		t.Fatalf("reconnect did not clear powered off: %s", st)
	}
	if err := r.m.MarkPoweredOff(r.id + 1); err == nil {
		t.Fatal("unknown id accepted")
	}
}

func TestManagerRestartNoDuplicateAlert(t *testing.T) {
	r := newRig(t, "new")
	if err := r.st.SetAlert(store.AlertKey{ServerID: r.id, Cond: "disk"}, true); err != nil {
		t.Fatal(err)
	}
	r.m.tick = time.Hour
	startManager(t, r.m)
	for i := range int64(3) {
		r.send(sampleLine(t, proto.Sample{TS: 1 + 2*i, Disks: []proto.Disk{{Mount: "/", Used: 90, Total: 100}}}))
	}
	eventually(t, "samples", func() bool { return latestTS(r.live()) == 5 })
	for range 3 {
		r.clock.Add(time.Second)
		r.m.evaluate()
	}
	r.mu.Lock()
	n := len(r.alerts)
	r.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d duplicate alerts", n)
	}
	if evs, err := r.st.Events(store.EventFilter{Kind: "alert"}); err != nil || len(evs) != 0 {
		t.Fatalf("%+v %v", evs, err)
	}
	if l := r.live(); l.Status != rules.StatusWarn {
		t.Fatalf("%+v", l)
	}
}

func TestManagerRemovedGoroutineWritesNothing(t *testing.T) {
	r := newRig(t, "new")
	r.m.tick = time.Hour
	stop := startManager(t, r.m)
	r.send(sampleLine(t, proto.Sample{TS: 1, CPUPct: 20}))
	eventually(t, "first sample", func() bool { return latestTS(r.live()) == 1 })
	r.m.mu.Lock()
	e := r.m.entries[r.id]
	e.tracker.PoweredOff = true
	r.m.mu.Unlock()
	if err := r.st.SetPoweredOff(r.id, true); err != nil {
		t.Fatal(err)
	}
	r.clock.Add(40 * time.Second)
	reached, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	r.clock.OnRead(func() { once.Do(func() { close(reached); <-release }) })
	r.send(sampleLine(t, proto.Sample{TS: 41, CPUPct: 30}))
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		t.Fatal("sample never read")
	}
	r.m.Remove(r.id)
	close(release)
	stop()
	r.m.mu.Lock()
	ts := latestTS(e.live)
	r.m.mu.Unlock()
	if ts != 1 {
		t.Fatalf("live written after remove: ts %d", ts)
	}
	if rows, err := r.st.Range(r.id, 0, 1<<40, 1); err != nil || len(rows) != 0 {
		t.Fatalf("minute row after remove: %+v %v", rows, err)
	}
	if srv, err := r.st.GetServer(r.id); err != nil || !srv.PoweredOff {
		t.Fatalf("powered off cleared after remove: %+v %v", srv, err)
	}
}

func TestManagerAlertsOnce(t *testing.T) {
	r := newRig(t, "new")
	r.m.tick = time.Hour
	startManager(t, r.m)
	for i := range int64(3) {
		r.send(sampleLine(t, proto.Sample{TS: 1 + 2*i, Disks: []proto.Disk{{Mount: "/", Used: 90, Total: 100}}}))
	}
	eventually(t, "samples", func() bool { return latestTS(r.live()) == 5 })
	for range 3 {
		r.clock.Add(time.Second)
		r.m.evaluate()
	}
	r.mu.Lock()
	alerts := slices.Clone(r.alerts)
	r.mu.Unlock()
	if len(alerts) != 1 || alerts[0].t != (rules.Transition{ServerID: r.id, Cond: rules.CondDisk, Entered: true}) ||
		alerts[0].value != 90 || alerts[0].srv.Name != "web1" {
		t.Fatalf("%+v", alerts)
	}
	evs, err := r.st.Events(store.EventFilter{Kind: "alert"})
	if err != nil || len(evs) != 1 {
		t.Fatalf("%+v %v", evs, err)
	}
	e := evs[0]
	if e.Actor != "시스템" || e.ServerID != r.id || e.ServerName != "web1" ||
		e.Msg != notify.Message("web1", rules.CondDisk, true, 90, rules.DefaultThresholds) {
		t.Fatalf("%+v", e)
	}
	if active, _ := r.st.ActiveAlerts(); !active[store.AlertKey{ServerID: r.id, Cond: "disk"}] {
		t.Fatalf("alert state %v", active)
	}
	if l := r.live(); l.Status != rules.StatusWarn || !slices.Equal(l.Conds, []rules.Cond{rules.CondDisk}) {
		t.Fatalf("%+v", l)
	}
}

func TestManagerVersionTimeoutReconnects(t *testing.T) {
	r := newRig(t, "new")
	r.rem.hangVersion = make(chan struct{})
	t.Cleanup(func() { close(r.rem.hangVersion) })
	r.m.watchdog = 20 * time.Millisecond
	startManager(t, r.m)
	eventually(t, "redial after version timeout", func() bool { return r.dials.Load() >= 2 })
	for _, c := range r.ssh.Cmds() {
		if c != versionCmd {
			t.Fatalf("ran %q after version timeout", c)
		}
	}
}

func TestManagerWatchdogReconnects(t *testing.T) {
	r := newRig(t, "new")
	r.m.watchdog = 20 * time.Millisecond
	startManager(t, r.m)
	eventually(t, "second stream", func() bool { return r.rem.streams.Load() >= 2 })
}

func TestManagerUpdateAndRemove(t *testing.T) {
	r := newRig(t, "new")
	good, _ := r.st.GetServer(r.id)
	bad := good
	bad.HostKey = authorized(newSigner(t).PublicKey())
	if err := r.st.UpdateServer(bad); err != nil {
		t.Fatal(err)
	}
	startManager(t, r.m)
	eventually(t, "host key error", func() bool { return r.live().Err == "호스트 키가 달라요" })
	good.Name = "web2"
	r.m.Update(good)
	if l := r.live(); l.Name != "web2" {
		t.Fatalf("%+v", l)
	}
	r.send(sampleLine(t, proto.Sample{TS: 1}))
	eventually(t, "sample clears err", func() bool { l := r.live(); return latestTS(l) == 1 && l.Err == "" })
	dials := r.dials.Load()
	old, err := r.m.Client(r.id)
	if err != nil {
		t.Fatal(err)
	}
	r.m.Reconnect(good)
	if latestTS(r.live()) != 1 {
		t.Fatalf("%+v", r.live())
	}
	if c, err := r.m.Client(r.id); err == nil && c == old {
		t.Fatal("closing client handed out after Update")
	}
	eventually(t, "reconnect", func() bool { return r.rem.streams.Load() == 2 && r.rem.active.Load() == 1 })
	if n := r.dials.Load(); n != dials+1 {
		t.Fatalf("dials %d -> %d", dials, n)
	}
	r.send(sampleLine(t, proto.Sample{TS: 3, NetRx: 1000, NetTx: 1000}))
	eventually(t, "sample after reconnect", func() bool { return latestTS(r.live()) == 3 })
	if l := r.live(); l.RxBps != 0 || l.TxBps != 0 {
		t.Fatalf("rate across reconnect: %+v", l)
	}
	r.m.Remove(r.id)
	if s := r.m.Snapshot(); len(s) != 0 {
		t.Fatalf("%+v", s)
	}
	if _, err := r.m.Client(r.id); !errors.Is(err, ErrNotConnected) {
		t.Fatal(err)
	}
	eventually(t, "stream closed", func() bool { return r.rem.active.Load() == 0 })
}

func TestManagerRenameKeepsConnection(t *testing.T) {
	r := newRig(t, "new")
	startManager(t, r.m)
	r.send(sampleLine(t, proto.Sample{TS: 1}))
	eventually(t, "sample", func() bool { return latestTS(r.live()) == 1 })
	old, err := r.m.Client(r.id)
	if err != nil {
		t.Fatal(err)
	}
	dials := r.dials.Load()
	srv, _ := r.st.GetServer(r.id)
	srv.Name, srv.Group = "web2", "g2"
	r.m.Update(srv)
	if l := r.live(); l.Name != "web2" || latestTS(l) != 1 {
		t.Fatalf("%+v", l)
	}
	if c, err := r.m.Client(r.id); err != nil || c != old {
		t.Fatalf("rename dropped the connection: %v", err)
	}
	r.send(sampleLine(t, proto.Sample{TS: 3}))
	eventually(t, "sample on the same stream", func() bool { return latestTS(r.live()) == 3 })
	if n := r.dials.Load(); n != dials || r.rem.streams.Load() != 1 {
		t.Fatalf("dials %d -> %d, streams %d", dials, n, r.rem.streams.Load())
	}
}

func TestMarkPoweredOffSaveFails(t *testing.T) {
	r := newRig(t, "new")
	r.m.tick = time.Hour
	startManager(t, r.m)
	r.send(sampleLine(t, proto.Sample{TS: 1}))
	eventually(t, "sample", func() bool { return latestTS(r.live()) == 1 })
	r.st.Close()
	if err := r.m.MarkPoweredOff(r.id); err == nil {
		t.Fatal("save error not returned")
	}
	r.m.evaluate()
	if st := r.live().Status; st == rules.StatusOff {
		t.Fatal("marked off in memory after the save failed")
	}
}

func TestSnapshotOrderAndDialErrors(t *testing.T) {
	checkNoLeaks(t)
	st := newStore(t)
	for _, s := range []store.Server{{Name: "b", Group: "g2", Host: "auth"}, {Name: "a", Group: "g2", Host: "key"}, {Name: "c", Group: "g1", Host: "down"}} {
		if _, err := st.CreateServer(s); err != nil {
			t.Fatal(err)
		}
	}
	m := New(Deps{Store: st, Dial: func(_ context.Context, host string, _ int, _ string, _ sshx.Auth, _ string) (*sshx.Client, error) {
		switch host {
		case "auth":
			return nil, fmt.Errorf("%w: denied", sshx.ErrAuth)
		case "key":
			return nil, sshx.ErrHostKeyMismatch
		}
		return nil, errors.New("connection refused")
	}})
	m.wait = func(ctx context.Context, _ time.Duration) { <-ctx.Done() }
	startManager(t, m)
	want := []string{"c 연결 안 됨", "a 호스트 키가 달라요", "b hub 키로 접속이 거부됐어요"}
	var got []string
	eventually(t, "dial errors", func() bool {
		got = got[:0]
		for _, l := range m.Snapshot() {
			got = append(got, l.Name+" "+l.Err)
		}
		return slices.Equal(got, want)
	})
}

func TestThresholdsPersist(t *testing.T) {
	checkNoLeaks(t)
	st := newStore(t)
	saved := rules.Thresholds{OfflineMin: 3, DiskPct: 70, CPUPct: 80, MemPct: 85, CPUOn: true}
	if err := st.SetSetting("thresholds", saved); err != nil {
		t.Fatal(err)
	}
	m := New(Deps{Store: st})
	startManager(t, m)
	if got := m.Thresholds(); got != saved {
		t.Fatalf("%+v", got)
	}
	next := rules.DefaultThresholds
	next.MemOn = true
	if err := m.SetThresholds(next); err != nil {
		t.Fatal(err)
	}
	var stored rules.Thresholds
	if ok, err := st.GetSetting("thresholds", &stored); !ok || err != nil || stored != next || m.Thresholds() != next {
		t.Fatalf("%+v %v %v", stored, ok, err)
	}
}
