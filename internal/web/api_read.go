package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/2junhee07/Server_Management/internal/conn"
	"github.com/2junhee07/Server_Management/internal/proto"
	"github.com/2junhee07/Server_Management/internal/rules"
	"github.com/2junhee07/Server_Management/internal/store"
)

const msgNoServer = "서버를 찾을 수 없어요."

type liveJSON struct {
	ID      int64         `json:"id"`
	Status  rules.Status  `json:"status"`
	Err     string        `json:"err"`
	Sample  *proto.Sample `json:"sample"`
	RxBps   float64       `json:"rx_bps"`
	TxBps   float64       `json:"tx_bps"`
	DiskPct float64       `json:"disk_pct"`
	Conds   []rules.Cond  `json:"conds"`
	LastAt  int64         `json:"last_at"`
}

type minuteJSON struct {
	CPU  float64 `json:"cpu"`
	Warn bool    `json:"warn"`
}

type serverJSON struct {
	liveJSON
	Name     string         `json:"name"`
	Group    string         `json:"group"`
	Host     string         `json:"host"`
	Port     int            `json:"port"`
	User     string         `json:"user"`
	Sys      *proto.SysInfo `json:"sys"`
	Minutes  []*minuteJSON  `json:"minutes"`
	PowerMax *float64       `json:"power_max"`
}

type serverDetailJSON struct {
	serverJSON
	CreatedAt    int64  `json:"created_at"`
	AgentVersion string `json:"agent_version"`
}

type pointJSON struct {
	T      int64    `json:"t"`
	CPU    float64  `json:"cpu"`
	CPUMax float64  `json:"cpu_max"`
	Mem    float64  `json:"mem"`
	Disk   float64  `json:"disk"`
	Rx     float64  `json:"rx"`
	Tx     float64  `json:"tx"`
	Power  *float64 `json:"power"`
	PwrMax *float64 `json:"power_max"`
}

type eventJSON struct {
	ID         int64  `json:"id"`
	At         int64  `json:"at"`
	ServerID   int64  `json:"server_id"`
	ServerName string `json:"server_name"`
	Kind       string `json:"kind"`
	Msg        string `json:"msg"`
	Actor      string `json:"actor"`
}

var metricRanges = map[string]struct{ span, bucket int64 }{
	"1h":  {60, 1},
	"24h": {1440, 15},
	"7d":  {10080, 60},
}

func toLiveJSON(l conn.Live) liveJSON {
	var lastAt int64
	if !l.LastAt.IsZero() {
		lastAt = l.LastAt.UnixMilli()
	}
	return liveJSON{l.ID, l.Status, l.Err, l.Sample, l.RxBps, l.TxBps, l.DiskPct, l.Conds, lastAt}
}

func (h *handler) liveByID() map[int64]conn.Live {
	out := map[int64]conn.Live{}
	for _, l := range h.d.Manager.Snapshot() {
		out[l.ID] = l
	}
	return out
}

func (h *handler) view(s store.Server, live map[int64]conn.Live, th rules.Thresholds, nowMin int64) (serverJSON, error) {
	l, ok := live[s.ID]
	if !ok {
		l = conn.Live{ID: s.ID, Status: rules.StatusOffline, Conds: []rules.Cond{}}
	}
	sys := l.Sys
	if sys == nil && s.SysInfoJSON != "" {
		var v proto.SysInfo
		if err := json.Unmarshal([]byte(s.SysInfoJSON), &v); err == nil {
			sys = &v
		}
	}
	minutes, err := h.minutes(s.ID, th, nowMin)
	if err != nil {
		return serverJSON{}, err
	}
	peak, err := h.d.Store.PowerMaxSince(s.ID, nowMin-1440)
	return serverJSON{toLiveJSON(l), s.Name, s.Group, s.Host, s.Port, s.User, sys, minutes, peak}, err
}

func (h *handler) minutes(id int64, th rules.Thresholds, nowMin int64) ([]*minuteJSON, error) {
	from := nowMin - 60
	rows, err := h.d.Store.Range(id, from, nowMin-1, 1)
	if err != nil {
		return nil, err
	}
	out := make([]*minuteJSON, 60)
	for _, r := range rows {
		warn := r.DiskPct >= th.DiskPct || th.CPUOn && r.CPUMax >= th.CPUPct || th.MemOn && r.MemPct >= th.MemPct
		out[r.Minute-from] = &minuteJSON{CPU: r.CPUAvg, Warn: warn}
	}
	return out, nil
}

func (h *handler) nowMin() int64 { return h.d.Now().Unix() / 60 }

func (h *handler) servers(w http.ResponseWriter, r *http.Request) {
	list, err := h.d.Store.ListServers()
	if err != nil {
		h.internal(w, err)
		return
	}
	live, th, nowMin := h.liveByID(), h.d.Manager.Thresholds(), h.nowMin()
	out := make([]serverJSON, 0, len(list))
	for _, s := range list {
		v, err := h.view(s, live, th, nowMin)
		if err != nil {
			h.internal(w, err)
			return
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *handler) serverByID(w http.ResponseWriter, r *http.Request) (store.Server, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusNotFound, msgNoServer)
		return store.Server{}, false
	}
	s, err := h.d.Store.GetServer(id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, msgNoServer)
		return s, false
	}
	if err != nil {
		h.internal(w, err)
		return s, false
	}
	return s, true
}

func (h *handler) server(w http.ResponseWriter, r *http.Request) {
	s, ok := h.serverByID(w, r)
	if !ok {
		return
	}
	v, err := h.view(s, h.liveByID(), h.d.Manager.Thresholds(), h.nowMin())
	if err != nil {
		h.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, serverDetailJSON{v, s.CreatedAt.UnixMilli(), s.AgentVersion})
}

func (h *handler) metrics(w http.ResponseWriter, r *http.Request) {
	s, ok := h.serverByID(w, r)
	if !ok {
		return
	}
	rg, ok := metricRanges[r.URL.Query().Get("range")]
	if !ok {
		writeErr(w, http.StatusBadRequest, "그래프 구간이 올바르지 않아요.")
		return
	}
	nowMin := h.nowMin()
	rows, err := h.d.Store.Range(s.ID, nowMin-rg.span, nowMin-1, rg.bucket)
	if err != nil {
		h.internal(w, err)
		return
	}
	points := make([]pointJSON, len(rows))
	for i, p := range rows {
		points[i] = pointJSON{p.Minute * 60000, p.CPUAvg, p.CPUMax, p.MemPct, p.DiskPct, p.RxBps, p.TxBps, p.PowerAvg, p.PowerMax}
	}
	writeJSON(w, http.StatusOK, map[string][]pointJSON{"points": points})
}

func positiveParam(q url.Values, name string) (int64, bool) {
	v := q.Get(name)
	if v == "" {
		return 0, true
	}
	n, err := strconv.ParseInt(v, 10, 64)
	return n, err == nil && n > 0
}

func (h *handler) events(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	server, okServer := positiveParam(q, "server")
	before, okBefore := positiveParam(q, "before")
	limit, okLimit := positiveParam(q, "limit")
	if !okServer || !okBefore || !okLimit {
		writeErr(w, http.StatusBadRequest, "조회 조건이 올바르지 않아요.")
		return
	}
	evs, err := h.d.Store.Events(store.EventFilter{ServerID: server, Kind: q.Get("kind"), BeforeID: before, Limit: int(min(limit, 200))})
	if err != nil {
		h.internal(w, err)
		return
	}
	out := make([]eventJSON, len(evs))
	for i, e := range evs {
		out[i] = eventJSON{e.ID, e.At.UnixMilli(), e.ServerID, e.ServerName, e.Kind, e.Msg, e.Actor}
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *handler) live(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, msgLoginNeeded)
		return
	}
	hd := w.Header()
	hd.Set("Content-Type", "text/event-stream")
	hd.Set("Cache-Control", "no-cache")
	hd.Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	tick := time.NewTicker(h.d.LiveEvery)
	defer tick.Stop()
	for {
		snap := h.d.Manager.Snapshot()
		items := make([]liveJSON, len(snap))
		for i, l := range snap {
			items[i] = toLiveJSON(l)
		}
		b, err := json.Marshal(items)
		if err != nil {
			log.Printf("web: live snapshot: %v", err)
			return
		}
		if _, err := fmt.Fprintf(w, "event: snapshot\ndata: %s\n\n", b); err != nil {
			return
		}
		if err := rc.Flush(); err != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
		if !h.d.Sessions.Valid(c.Value, h.d.Now()) {
			return
		}
	}
}
