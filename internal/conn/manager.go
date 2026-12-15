package conn

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/2junhee07/Server_Management/internal/install"
	"github.com/2junhee07/Server_Management/internal/notify"
	"github.com/2junhee07/Server_Management/internal/proto"
	"github.com/2junhee07/Server_Management/internal/rules"
	"github.com/2junhee07/Server_Management/internal/sshx"
	"github.com/2junhee07/Server_Management/internal/store"
)

const agentPath = "/usr/local/bin/server-hub-agent"

var ErrNotConnected = errors.New("서버에 연결돼 있지 않아요")

type Live struct {
	ID      int64          `json:"id"`
	Name    string         `json:"name"`
	Status  rules.Status   `json:"status"`
	Err     string         `json:"err"`
	Sample  *proto.Sample  `json:"sample"`
	RxBps   float64        `json:"rx_bps"`
	TxBps   float64        `json:"tx_bps"`
	DiskPct float64        `json:"disk_pct"`
	Sys     *proto.SysInfo `json:"sys"`
	LastAt  time.Time      `json:"last_at"`
	Conds   []rules.Cond   `json:"conds"`
}

type Deps struct {
	Store        *store.Store
	Signer       ssh.Signer
	Installer    *install.Installer
	AgentVersion string
	Dial         func(ctx context.Context, host string, port int, user string, a sshx.Auth, pinned string) (*sshx.Client, error)
	Now          func() time.Time
	Alert        func(s store.Server, t rules.Transition, value float64)
}

type entry struct {
	srv     store.Server
	live    Live
	tracker rules.Tracker
	prev    *proto.Sample
	prevAt  time.Time
	client  *sshx.Client
	cancel  context.CancelFunc
	gen     int
	offGen  int
}

type Manager struct {
	d        Deps
	tick     time.Duration
	watchdog time.Duration
	wait     func(context.Context, time.Duration)

	wg      sync.WaitGroup
	mu      sync.Mutex
	ctx     context.Context
	entries map[int64]*entry
	th      rules.Thresholds
	machine *rules.Machine
	agg     rules.MinuteAgg
}

func New(d Deps) *Manager {
	if d.Dial == nil {
		d.Dial = sshx.Dial
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Manager{d: d, tick: time.Second, watchdog: 30 * time.Second, wait: sleepCtx,
		entries: map[int64]*entry{}, th: rules.DefaultThresholds}
}

func sleepCtx(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

func (m *Manager) Start(ctx context.Context) error {
	th := rules.DefaultThresholds
	if _, err := m.d.Store.GetSetting("thresholds", &th); err != nil {
		return err
	}
	active, err := m.d.Store.ActiveAlerts()
	if err != nil {
		return err
	}
	servers, err := m.d.Store.ListServers()
	if err != nil {
		return err
	}
	m.cleanup()
	now := m.d.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ctx, m.th = ctx, th
	m.machine = rules.NewMachine(active, m.saveAlert)
	for _, s := range servers {
		m.spawn(m.newEntry(s, now))
	}
	m.wg.Add(1)
	go m.background(ctx)
	return nil
}

func (m *Manager) Wait() { m.wg.Wait() }

func (m *Manager) Add(s store.Server) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx == nil || m.entries[s.ID] != nil {
		return
	}
	m.spawn(m.newEntry(s, m.d.Now()))
}

func (m *Manager) Update(s store.Server) { m.update(s, false) }

func (m *Manager) Reconnect(s store.Server) { m.update(s, true) }

func (m *Manager) update(s store.Server, reconnect bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.entries[s.ID]
	if e == nil {
		return
	}
	reconnect = reconnect || s.Host != e.srv.Host || s.Port != e.srv.Port || s.User != e.srv.User || s.HostKey != e.srv.HostKey
	e.srv, e.live.Name = s, s.Name
	if !reconnect {
		return
	}
	e.cancel()
	e.client = nil
	m.spawn(e)
}

func (m *Manager) Remove(id int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e := m.entries[id]; e != nil {
		e.cancel()
		delete(m.entries, id)
	}
}

func (m *Manager) Snapshot() []Live {
	m.mu.Lock()
	defer m.mu.Unlock()
	es := slices.SortedFunc(maps.Values(m.entries), func(a, b *entry) int {
		return cmp.Or(cmp.Compare(a.srv.Group, b.srv.Group), cmp.Compare(a.srv.Name, b.srv.Name))
	})
	out := make([]Live, len(es))
	for i, e := range es {
		out[i] = e.live
	}
	return out
}

func (m *Manager) Client(id int64) (*sshx.Client, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e := m.entries[id]; e != nil && e.client != nil {
		return e.client, nil
	}
	return nil, ErrNotConnected
}

func (m *Manager) MarkPoweredOff(id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.entries[id]
	if e == nil {
		return store.ErrNotFound
	}
	if err := m.d.Store.SetPoweredOff(id, true); err != nil {
		return err
	}
	e.tracker.PoweredOff = true
	e.offGen = e.gen
	return nil
}

func (m *Manager) Thresholds() rules.Thresholds {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.th
}

func (m *Manager) SetThresholds(th rules.Thresholds) error {
	if err := m.d.Store.SetSetting("thresholds", th); err != nil {
		return err
	}
	m.mu.Lock()
	m.th = th
	m.mu.Unlock()
	return nil
}

func (m *Manager) newEntry(s store.Server, now time.Time) *entry {
	e := &entry{srv: s, cancel: func() {}, tracker: rules.Tracker{Since: now, PoweredOff: s.PoweredOff},
		live: Live{ID: s.ID, Name: s.Name, Conds: []rules.Cond{}}}
	e.live.Status, _ = e.tracker.Evaluate(now, m.th)
	m.entries[s.ID] = e
	return e
}

func (m *Manager) spawn(e *entry) {
	if m.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(m.ctx)
	e.cancel = cancel
	m.wg.Add(1)
	go m.run(ctx, e, e.srv)
}

func (m *Manager) mutate(ctx context.Context, f func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ctx.Err() == nil {
		f()
	}
}

func (m *Manager) run(ctx context.Context, e *entry, srv store.Server) {
	defer m.wg.Done()
	var backoff time.Duration
	for ctx.Err() == nil {
		if m.connect(ctx, e, srv) {
			backoff = 0
		}
		backoff = nextBackoff(backoff)
		m.wait(ctx, backoff)
	}
}

func DialErrText(err error) string {
	switch {
	case errors.Is(err, sshx.ErrHostKeyMismatch):
		return "호스트 키가 달라요"
	case errors.Is(err, sshx.ErrAuth):
		return "hub 키로 접속이 거부됐어요"
	}
	return "연결 안 됨"
}

func (m *Manager) connect(ctx context.Context, e *entry, srv store.Server) (sampled bool) {
	c, err := m.d.Dial(ctx, srv.Host, srv.Port, "root", sshx.Auth{Signer: m.d.Signer}, srv.HostKey)
	if err != nil {
		m.mutate(ctx, func() { e.live.Err = DialErrText(err) })
		return false
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	gen := 0
	m.mutate(ctx, func() {
		e.gen++
		e.client, e.prev, e.prevAt, gen = c, nil, time.Time{}, e.gen
	})
	defer func() {
		m.mu.Lock()
		if e.client == c {
			e.client = nil
		}
		m.mu.Unlock()
	}()
	versionCtx, cancel := context.WithTimeout(ctx, m.watchdog)
	defer cancel()
	out, err := c.Run(versionCtx, agentPath+" version", nil)
	if versionCtx.Err() != nil {
		return false
	}
	if err != nil || strings.TrimSpace(string(out)) != m.d.AgentVersion {
		uploadCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		_, err := m.d.Installer.UploadAgent(uploadCtx, c)
		cancel()
		if err != nil {
			m.mutate(ctx, func() { e.live.Err = "에이전트 올리기 실패" })
			return false
		}
	}
	return m.stream(ctx, e, c, gen)
}

func (m *Manager) stream(ctx context.Context, e *entry, c *sshx.Client, gen int) (sampled bool) {
	watchdog := time.AfterFunc(m.watchdog, func() { c.Close() })
	defer watchdog.Stop()
	s, err := c.NewSession()
	if err != nil {
		return false
	}
	defer s.Close()
	stdin, err := s.StdinPipe()
	if err != nil {
		return false
	}
	defer stdin.Close()
	stdout, err := s.StdoutPipe()
	if err != nil {
		return false
	}
	if err := s.Start(agentPath + " stream"); err != nil {
		return false
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		watchdog.Reset(m.watchdog)
		var l proto.Line
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		switch {
		case l.Type == "sysinfo" && l.Sys != nil:
			m.mutate(ctx, func() { m.setSys(e, l.Sys) })
		case l.Type == "sample" && l.Sample != nil:
			now := m.d.Now()
			m.mutate(ctx, func() { m.observe(e, l.Sample, gen, now) })
			sampled = true
		}
	}
	return sampled
}

func (m *Manager) setSys(e *entry, sys *proto.SysInfo) {
	b, _ := json.Marshal(sys)
	if err := m.d.Store.SetAgentInfo(e.srv.ID, m.d.AgentVersion, string(b)); err != nil {
		log.Printf("conn: server %d: save agent info: %v", e.srv.ID, err)
	}
	e.live.Sys = sys
}

func diskPct(ds []proto.Disk) float64 {
	pct := 0.0
	for _, d := range ds {
		if d.Total > 0 {
			pct = max(pct, float64(d.Used)/float64(d.Total)*100)
		}
	}
	return pct
}

func (m *Manager) observe(e *entry, s *proto.Sample, gen int, now time.Time) {
	var rx, tx float64
	if p := e.prev; p != nil {
		dt := now.Sub(e.prevAt)
		rx, tx = Rate(p.NetRx, s.NetRx, dt), Rate(p.NetTx, s.NetTx, dt)
	}
	disk, mem := diskPct(s.Disks), 0.0
	if s.MemTotal > 0 {
		mem = float64(s.MemUsed) / float64(s.MemTotal) * 100
	}
	id := e.srv.ID
	e.tracker.Observe(now, s.CPUPct, mem, disk, m.th)
	if row := m.agg.Add(id, now, s.CPUPct, mem, disk, rx, tx, s.PowerW); row != nil {
		if err := m.d.Store.InsertMinute(*row); err != nil {
			log.Printf("conn: server %d: save minute row: %v", id, err)
		}
	}
	if e.tracker.PoweredOff && gen > e.offGen {
		e.tracker.PoweredOff = false
		if err := m.d.Store.SetPoweredOff(id, false); err != nil {
			log.Printf("conn: server %d: clear powered off: %v", id, err)
		}
	}
	e.prev, e.prevAt = s, now
	e.live.Sample, e.live.RxBps, e.live.TxBps, e.live.DiskPct, e.live.LastAt, e.live.Err = s, rx, tx, disk, now, ""
}

func (m *Manager) background(ctx context.Context) {
	defer m.wg.Done()
	tick := time.NewTicker(m.tick)
	defer tick.Stop()
	daily := time.NewTicker(24 * time.Hour)
	defer daily.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			m.evaluate()
		case <-daily.C:
			m.cleanup()
		}
	}
}

func (m *Manager) cleanup() {
	if err := m.d.Store.Cleanup(m.d.Now()); err != nil {
		log.Printf("conn: cleanup: %v", err)
	}
}

func (m *Manager) saveAlert(k store.AlertKey, active bool) error {
	err := m.d.Store.SetAlert(k, active)
	if err != nil {
		log.Printf("conn: server %d: save alert %s: %v", k.ServerID, k.Cond, err)
	}
	return err
}

func activeConds(c map[rules.Cond]bool) []rules.Cond {
	out := []rules.Cond{}
	for _, k := range []rules.Cond{rules.CondDisk, rules.CondCPU, rules.CondMem} {
		if c[k] {
			out = append(out, k)
		}
	}
	return out
}

func condValue(t *rules.Tracker, c rules.Cond) float64 {
	switch c {
	case rules.CondDisk:
		return t.DiskPct
	case rules.CondCPU:
		return t.CPUPct
	case rules.CondMem:
		return t.MemPct
	}
	return 0
}

type pendingAlert struct {
	srv   store.Server
	t     rules.Transition
	value float64
	msg   string
}

func (m *Manager) evaluate() {
	now := m.d.Now()
	var pending []pendingAlert
	m.mu.Lock()
	for _, id := range slices.Sorted(maps.Keys(m.entries)) {
		e := m.entries[id]
		st, conds := e.tracker.Evaluate(now, m.th)
		e.live.Status, e.live.Conds = st, activeConds(conds)
		for _, t := range m.machine.Step(id, conds) {
			v := condValue(&e.tracker, t.Cond)
			pending = append(pending, pendingAlert{e.srv, t, v, notify.Message(e.srv.Name, t.Cond, t.Entered, v, m.th)})
		}
	}
	m.mu.Unlock()
	for _, p := range pending {
		if m.d.Alert != nil {
			m.d.Alert(p.srv, p.t, p.value)
		}
		ev := store.Event{At: now, ServerID: p.srv.ID, ServerName: p.srv.Name, Kind: "alert", Msg: p.msg, Actor: "시스템"}
		if err := m.d.Store.AddEvent(ev); err != nil {
			log.Printf("conn: server %d: save alert event: %v", p.srv.ID, err)
		}
	}
}
