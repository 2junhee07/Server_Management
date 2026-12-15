package web

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/2junhee07/Server_Management/internal/auth"
	"github.com/2junhee07/Server_Management/internal/conn"
	"github.com/2junhee07/Server_Management/internal/notify"
	"github.com/2junhee07/Server_Management/internal/rules"
	"github.com/2junhee07/Server_Management/internal/store"
)

const testPassword = "correct horse battery"

var (
	t0       = time.Date(2026, 12, 14, 12, 0, 30, 0, time.UTC)
	testHash string
)

func TestMain(m *testing.M) {
	h, err := auth.HashPassword(testPassword)
	if err != nil {
		panic(err)
	}
	testHash = h
	log.SetOutput(io.Discard)
	os.Exit(m.Run())
}

type env struct {
	t      *testing.T
	st     *store.Store
	dbPath string
	d      Deps
	h      http.Handler
}

func newEnv(t *testing.T, withPassword bool) *env {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "hub.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if withPassword {
		if err := st.SetSetting("admin_password_hash", testHash); err != nil {
			t.Fatal(err)
		}
	}
	now := func() time.Time { return t0 }
	d := Deps{
		Store:     st,
		Manager:   conn.New(conn.Deps{Store: st, Now: now}),
		Sessions:  auth.NewSessions(7 * 24 * time.Hour),
		Limiter:   auth.NewLimiter(5, 15*time.Minute),
		Now:       now,
		LiveEvery: 10 * time.Millisecond,
	}
	return &env{t: t, st: st, dbPath: dbPath, d: d, h: New(d)}
}

func (e *env) request(method, path, body string, c *http.Cookie) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Origin", "http://example.com")
	if c != nil {
		r.AddCookie(c)
	}
	return r
}

func (e *env) send(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func (e *env) do(method, path, body string, c *http.Cookie) *httptest.ResponseRecorder {
	return e.send(e.request(method, path, body, c))
}

func (e *env) session() *http.Cookie {
	return &http.Cookie{Name: "sh_session", Value: e.d.Sessions.New(t0)}
}

func (e *env) events(kind string) []store.Event {
	e.t.Helper()
	evs, err := e.st.Events(store.EventFilter{Kind: kind})
	if err != nil {
		e.t.Fatal(err)
	}
	return evs
}

func expect(t *testing.T, w *httptest.ResponseRecorder, code int, errMsg string) {
	t.Helper()
	if w.Code != code {
		t.Fatalf("status %d want %d, body %s", w.Code, code, w.Body)
	}
	if errMsg == "" {
		return
	}
	var b struct{ Error string }
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil || b.Error != errMsg {
		t.Fatalf("error %q want %q", w.Body, errMsg)
	}
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %s: %v", w.Body, err)
	}
	return v
}

func TestAPIRequiresLogin(t *testing.T) {
	e := newEnv(t, true)
	for _, p := range []string{"/api/servers", "/api/servers/1", "/api/live", "/api/events", "/api/settings", "/api/nope"} {
		expect(t, e.do("GET", p, "", nil), 401, "로그인이 필요해요.")
	}
	expect(t, e.do("GET", "/api/servers", "", &http.Cookie{Name: "sh_session", Value: "forged"}), 401, "로그인이 필요해요.")
	expect(t, e.do("GET", "/api/nope", "", e.session()), 404, "요청한 API가 없어요.")
	w := e.do("GET", "/", "", nil)
	expect(t, w, 200, "")
	want := map[string]string{
		"X-Content-Type-Options":  "nosniff",
		"X-Frame-Options":         "DENY",
		"Referrer-Policy":         "no-referrer",
		"Content-Security-Policy": "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'",
		"Cache-Control":           "no-cache",
	}
	for k, v := range want {
		if got := w.Header().Get(k); got != v {
			t.Errorf("%s = %q want %q", k, got, v)
		}
	}
}

func TestLoginFlowAndCookie(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	expect(t, e.do("POST", "/api/login", `{"password":`, nil), 400, "요청 형식이 올바르지 않아요.")
	w := e.do("POST", "/api/login", `{"password":"`+testPassword+`"}`, nil)
	expect(t, w, 204, "")
	set := w.Header().Get("Set-Cookie")
	for _, want := range []string{"sh_session=", "Path=/", "Max-Age=604800", "HttpOnly", "Secure", "SameSite=Strict"} {
		if !strings.Contains(set, want) {
			t.Errorf("Set-Cookie %q missing %q", set, want)
		}
	}
	c := w.Result().Cookies()[0]
	expect(t, e.do("GET", "/api/servers", "", c), 200, "")
	evs := e.events("audit")
	if len(evs) != 1 || evs[0].Msg != "로그인 (192.0.2.1)" || evs[0].Actor != "admin" {
		t.Fatalf("audit %+v", evs)
	}
	w = e.do("POST", "/api/logout", "", c)
	expect(t, w, 204, "")
	if set := w.Header().Get("Set-Cookie"); !strings.Contains(set, "sh_session=;") || !strings.Contains(set, "Max-Age=0") {
		t.Fatalf("logout cookie %q", set)
	}
	expect(t, e.do("GET", "/api/servers", "", c), 401, "로그인이 필요해요.")
}

func TestLoginLockout(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	for range 5 {
		expect(t, e.do("POST", "/api/login", `{"password":"wrong password!"}`, nil), 401, "비밀번호가 틀렸어요.")
	}
	expect(t, e.do("POST", "/api/login", `{"password":"`+testPassword+`"}`, nil), 429, "5번 틀려서 15분 동안 잠겼어요.")
	evs := e.events("audit")
	if len(evs) != 5 {
		t.Fatalf("audit %+v", evs)
	}
	for _, ev := range evs {
		if ev.Msg != "로그인 실패 (192.0.2.1)" || ev.Actor != "시스템" {
			t.Fatalf("audit %+v", ev)
		}
	}
}

func TestLoginLockoutConcurrent(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	codes := make(chan int, 20)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { codes <- e.do("POST", "/api/login", `{"password":"wrong password!"}`, nil).Code })
	}
	wg.Wait()
	close(codes)
	unauthorized := 0
	for c := range codes {
		switch c {
		case 401:
			unauthorized++
		case 429:
		default:
			t.Fatalf("status %d", c)
		}
	}
	if unauthorized > 5 {
		t.Fatalf("%d wrong attempts got 401, want at most 5", unauthorized)
	}
	if n := len(e.events("audit")); n != unauthorized {
		t.Fatalf("%d failure audits for %d 401s", n, unauthorized)
	}
}

func TestStateChangeNeedsOrigin(t *testing.T) {
	e := newEnv(t, true)
	c := e.session()
	r := e.request("PUT", "/api/settings", `{}`, c)
	r.Header.Del("Origin")
	expect(t, e.send(r), 403, "잘못된 요청 출처예요.")
	r = e.request("PUT", "/api/settings", `{}`, c)
	r.Header.Set("Origin", "https://evil.example")
	expect(t, e.send(r), 403, "잘못된 요청 출처예요.")
	r = e.request("POST", "/api/login", `{"password":"`+testPassword+`"}`, nil)
	r.Header.Del("Origin")
	expect(t, e.send(r), 403, "잘못된 요청 출처예요.")
	r = e.request("GET", "/api/settings", "", c)
	r.Header.Del("Origin")
	expect(t, e.send(r), 200, "")
	expect(t, e.do("PUT", "/api/settings", `{}`, c), 200, "")
}

func TestNoPasswordSet(t *testing.T) {
	e := newEnv(t, false)
	msg := "관리자 비밀번호가 없어요. hub 서버에서 server-hub passwd를 실행하세요."
	expect(t, e.do("GET", "/api/servers", "", nil), 503, msg)
	expect(t, e.do("POST", "/api/login", `{"password":"`+testPassword+`"}`, nil), 503, msg)
	expect(t, e.do("GET", "/api/servers", "", e.session()), 503, msg)
	r := e.request("PUT", "/api/settings", `{}`, nil)
	r.Header.Del("Origin")
	expect(t, e.send(r), 503, msg)
}

type minuteSlot struct {
	CPU  float64
	Warn bool
}

type serverOut struct {
	ID           int64
	Name, Group  string
	Host         string
	Port         int
	User         string
	Status       string
	Err          string
	Sample       json.RawMessage
	Sys          json.RawMessage
	Conds        []string
	Minutes      []*minuteSlot
	LastAt       *int64 `json:"last_at"`
	CreatedAt    int64  `json:"created_at"`
	AgentVersion string `json:"agent_version"`
}

func TestServersMinutes(t *testing.T) {
	e := newEnv(t, true)
	id, err := e.st.CreateServer(store.Server{Name: "db-01", Group: "prod", Host: "10.0.0.5", Port: 22, User: "ubuntu"})
	if err != nil {
		t.Fatal(err)
	}
	nowMin := t0.Unix() / 60
	missing := map[int]bool{0: true, 30: true, 59: true}
	for i := range 60 {
		if missing[i] {
			continue
		}
		row := store.MinuteRow{ServerID: id, Minute: nowMin - 60 + int64(i), CPUAvg: float64(i), CPUMax: float64(i), MemPct: 40, DiskPct: 50}
		switch i {
		case 10:
			row.DiskPct = 85
		case 20:
			row.CPUMax, row.MemPct = 99, 99
		}
		if err := e.st.InsertMinute(row); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.st.InsertMinute(store.MinuteRow{ServerID: id, Minute: nowMin, CPUAvg: 7}); err != nil {
		t.Fatal(err)
	}
	w := e.do("GET", "/api/servers", "", e.session())
	expect(t, w, 200, "")
	list := decode[[]serverOut](t, w)
	if len(list) != 1 {
		t.Fatalf("servers %s", w.Body)
	}
	s := list[0]
	if s.ID != id || s.Name != "db-01" || s.Group != "prod" || s.Host != "10.0.0.5" || s.Port != 22 || s.User != "ubuntu" ||
		s.Status != "offline" || string(s.Sample) != "null" || string(s.Sys) != "null" || s.Conds == nil ||
		s.LastAt == nil || *s.LastAt != 0 || toLiveJSON(conn.Live{LastAt: t0}).LastAt != t0.UnixMilli() {
		t.Fatalf("server %s", w.Body)
	}
	if len(s.Minutes) != 60 {
		t.Fatalf("minutes len %d", len(s.Minutes))
	}
	for i, m := range s.Minutes {
		if missing[i] != (m == nil) {
			t.Fatalf("minute %d = %+v", i, m)
		}
		if m != nil && (m.CPU != float64(i) || m.Warn != (i == 10)) {
			t.Fatalf("minute %d = %+v", i, m)
		}
	}
	th := rules.DefaultThresholds
	th.CPUOn = true
	if err := e.d.Manager.SetThresholds(th); err != nil {
		t.Fatal(err)
	}
	list = decode[[]serverOut](t, e.do("GET", "/api/servers", "", e.session()))
	if !list[0].Minutes[20].Warn || list[0].Minutes[21].Warn {
		t.Fatalf("cpu warn %+v %+v", list[0].Minutes[20], list[0].Minutes[21])
	}
}

func TestServerDetail(t *testing.T) {
	e := newEnv(t, true)
	id, err := e.st.CreateServer(store.Server{Name: "web-01", Host: "10.0.0.6", Port: 2222, User: "deploy"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.SetAgentInfo(id, "v1.2.3", `{"os":"Ubuntu 24.04","cores":4}`); err != nil {
		t.Fatal(err)
	}
	c := e.session()
	w := e.do("GET", "/api/servers/"+itoa(id), "", c)
	expect(t, w, 200, "")
	s := decode[serverOut](t, w)
	if s.ID != id || s.AgentVersion != "v1.2.3" || s.CreatedAt < 1e12 || len(s.Minutes) != 60 || !strings.Contains(string(s.Sys), "Ubuntu 24.04") {
		t.Fatalf("detail %s", w.Body)
	}
	expect(t, e.do("GET", "/api/servers/999", "", c), 404, "서버를 찾을 수 없어요.")
	expect(t, e.do("GET", "/api/servers/abc", "", c), 404, "서버를 찾을 수 없어요.")
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestMetrics(t *testing.T) {
	e := newEnv(t, true)
	id, err := e.st.CreateServer(store.Server{Name: "db-01", Host: "10.0.0.5", Port: 22, User: "u"})
	if err != nil {
		t.Fatal(err)
	}
	nowMin := t0.Unix() / 60
	for _, m := range []int64{nowMin - 61, nowMin - 60, nowMin - 1, nowMin} {
		if err := e.st.InsertMinute(store.MinuteRow{ServerID: id, Minute: m, CPUAvg: 10, CPUMax: 20, MemPct: 30, DiskPct: 40, RxBps: 50, TxBps: 60}); err != nil {
			t.Fatal(err)
		}
	}
	c := e.session()
	w := e.do("GET", "/api/servers/"+itoa(id)+"/metrics?range=1h", "", c)
	expect(t, w, 200, "")
	type point struct {
		T                 int64
		CPU               float64
		CPUMax            float64 `json:"cpu_max"`
		Mem, Disk, Rx, Tx float64
	}
	got := decode[struct{ Points []point }](t, w).Points
	want := point{T: (nowMin - 60) * 60000, CPU: 10, CPUMax: 20, Mem: 30, Disk: 40, Rx: 50, Tx: 60}
	if len(got) != 2 || got[0] != want || got[1].T != (nowMin-1)*60000 {
		t.Fatalf("points %s", w.Body)
	}
	for _, r := range []string{"24h", "7d"} {
		w := e.do("GET", "/api/servers/"+itoa(id)+"/metrics?range="+r, "", c)
		expect(t, w, 200, "")
		if len(decode[struct{ Points []point }](t, w).Points) == 0 {
			t.Fatalf("%s points %s", r, w.Body)
		}
	}
	expect(t, e.do("GET", "/api/servers/"+itoa(id)+"/metrics?range=2h", "", c), 400, "")
	expect(t, e.do("GET", "/api/servers/"+itoa(id)+"/metrics", "", c), 400, "")
	expect(t, e.do("GET", "/api/servers/999/metrics?range=1h", "", c), 404, "서버를 찾을 수 없어요.")
}

func TestEventsQuery(t *testing.T) {
	e := newEnv(t, true)
	for i, kind := range []string{"alert", "audit", "alert"} {
		ev := store.Event{At: t0.Add(time.Duration(i) * time.Second), ServerID: int64(i + 1), ServerName: "s", Kind: kind, Msg: "m" + string(rune('0'+i)), Actor: "시스템"}
		if err := e.st.AddEvent(ev); err != nil {
			t.Fatal(err)
		}
	}
	c := e.session()
	type event struct {
		ID         int64
		At         int64
		ServerID   int64  `json:"server_id"`
		ServerName string `json:"server_name"`
		Kind, Msg  string
		Actor      string
	}
	got := decode[[]event](t, e.do("GET", "/api/events?kind=alert", "", c))
	if len(got) != 2 || got[0].Msg != "m2" || got[1].Msg != "m0" || got[0].At != t0.Add(2*time.Second).UnixMilli() || got[0].ServerID != 3 {
		t.Fatalf("events %+v", got)
	}
	got = decode[[]event](t, e.do("GET", "/api/events?limit=1&before="+itoa(got[0].ID), "", c))
	if len(got) != 1 || got[0].Msg != "m1" {
		t.Fatalf("paged %+v", got)
	}
	w := e.do("GET", "/api/events?server=9", "", c)
	expect(t, w, 200, "")
	if strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("empty events %s", w.Body)
	}
	for _, q := range []string{"limit=abc", "limit=-1", "server=x", "before=1.5"} {
		expect(t, e.do("GET", "/api/events?"+q, "", c), 400, "")
	}
}

type settingsOut struct {
	Thresholds rules.Thresholds
	Notify     struct {
		TelegramChat      string `json:"telegram_chat"`
		TelegramTokenSet  bool   `json:"telegram_token_set"`
		DiscordWebhookSet bool   `json:"discord_webhook_set"`
	}
}

func TestSettingsHidesSecrets(t *testing.T) {
	e := newEnv(t, true)
	c := e.session()
	const token, hook = "123456:ABC-def_ghi", "https://discord.com/api/webhooks/1/secret-hook"
	w := e.do("PUT", "/api/settings", `{"notify":{"telegram_token":"`+token+`","telegram_chat":"-100123","discord_webhook":"`+hook+`"}}`, c)
	expect(t, w, 200, "")
	if strings.Contains(w.Body.String(), "ABC-def") || strings.Contains(w.Body.String(), "secret-hook") {
		t.Fatalf("PUT leaks secret: %s", w.Body)
	}
	w = e.do("GET", "/api/settings", "", c)
	expect(t, w, 200, "")
	if strings.Contains(w.Body.String(), "ABC-def") || strings.Contains(w.Body.String(), "secret-hook") {
		t.Fatalf("GET leaks secret: %s", w.Body)
	}
	s := decode[settingsOut](t, w)
	if !s.Notify.TelegramTokenSet || !s.Notify.DiscordWebhookSet || s.Notify.TelegramChat != "-100123" || s.Thresholds != rules.DefaultThresholds {
		t.Fatalf("settings %s", w.Body)
	}
	expect(t, e.do("PUT", "/api/settings", `{"notify":{"telegram_token":"","telegram_chat":"@my_channel","discord_webhook":null}}`, c), 200, "")
	var cfg notify.Config
	if _, err := e.st.GetSetting("notify", &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg != (notify.Config{TelegramToken: token, TelegramChat: "@my_channel"}) {
		t.Fatalf("stored %+v", cfg)
	}
	evs := e.events("audit")
	if len(evs) != 2 || evs[0].Msg != "설정 변경: 알림" || evs[0].Actor != "admin" {
		t.Fatalf("audit %+v", evs)
	}
}

func TestSettingsValidation(t *testing.T) {
	e := newEnv(t, true)
	c := e.session()
	bad := map[string]string{
		`{"thresholds":{"offline_min":0}}`:                                       "기준값이 올바르지 않아요.",
		`{"thresholds":{"offline_min":1441}}`:                                    "기준값이 올바르지 않아요.",
		`{"thresholds":{"disk_pct":0}}`:                                          "기준값이 올바르지 않아요.",
		`{"thresholds":{"mem_pct":100.5}}`:                                       "기준값이 올바르지 않아요.",
		`{"notify":{"telegram_token":"no-colon"}}`:                               "텔레그램 봇 토큰 형식이 올바르지 않아요.",
		`{"notify":{"telegram_token":5}}`:                                        "텔레그램 봇 토큰 형식이 올바르지 않아요.",
		`{"notify":{"discord_webhook":"https://evil.example/api/webhooks/1/x"}}`: "디스코드 웹훅 주소가 올바르지 않아요.",
		`{"notify":{"discord_webhook":"http://discord.com/api/webhooks/1/x"}}`:   "디스코드 웹훅 주소가 올바르지 않아요.",
		`{"notify":{"telegram_chat":"@abc"}}`:                                    "텔레그램 채팅 ID 형식이 올바르지 않아요.",
		`{"thresholds":`:                                                         "요청 형식이 올바르지 않아요.",
	}
	for body, msg := range bad {
		expect(t, e.do("PUT", "/api/settings", body, c), 400, msg)
	}
	if len(e.events("audit")) != 0 || e.d.Manager.Thresholds() != rules.DefaultThresholds {
		t.Fatal("rejected settings changed state")
	}
	w := e.do("PUT", "/api/settings", `{"thresholds":{"offline_min":3,"disk_pct":70,"cpu_on":true}}`, c)
	expect(t, w, 200, "")
	want := rules.Thresholds{OfflineMin: 3, DiskPct: 70, CPUPct: 90, MemPct: 90, CPUOn: true}
	if got := decode[settingsOut](t, w).Thresholds; got != want || e.d.Manager.Thresholds() != want {
		t.Fatalf("thresholds %+v manager %+v", got, e.d.Manager.Thresholds())
	}
	expect(t, e.do("PUT", "/api/settings", `{"thresholds":{"mem_pct":80},"notify":{"telegram_chat":"-5"}}`, c), 200, "")
	evs := e.events("audit")
	if len(evs) != 3 || evs[0].Msg != "설정 변경: 알림" || evs[1].Msg != "설정 변경: 기준값" || evs[2].Msg != "설정 변경: 기준값" {
		t.Fatalf("audit %+v", evs)
	}
}

func TestSettingsAuditsSavedSectionOnLaterFailure(t *testing.T) {
	e := newEnv(t, true)
	db, err := sql.Open("sqlite", e.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER block_notify BEFORE INSERT ON settings WHEN NEW.key = 'notify' BEGIN SELECT RAISE(ABORT, 'blocked'); END`); err != nil {
		t.Fatal(err)
	}
	expect(t, e.do("PUT", "/api/settings", `{"thresholds":{"disk_pct":70},"notify":{"telegram_chat":"-5"}}`, e.session()), 500, "내부 오류예요.")
	if e.d.Manager.Thresholds().DiskPct != 70 {
		t.Fatalf("thresholds %+v", e.d.Manager.Thresholds())
	}
	evs := e.events("audit")
	if len(evs) != 1 || evs[0].Msg != "설정 변경: 기준값" || evs[0].Actor != "admin" {
		t.Fatalf("audit %+v", evs)
	}
}

func TestTestNotify(t *testing.T) {
	e := newEnv(t, true)
	c := e.session()
	expect(t, e.do("POST", "/api/settings/test-notify", `{"channel":"telegram"}`, c), 400, "설정되지 않은 채널이에요.")
	expect(t, e.do("POST", "/api/settings/test-notify", `{"channel":"sms"}`, c), 400, "설정되지 않은 채널이에요.")
	var got string
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		got = r.URL.Path + " " + r.PostForm.Get("text")
	}))
	defer ok.Close()
	if err := e.st.SetSetting("notify", notify.Config{TelegramToken: "1:abc", TelegramChat: "42", DiscordWebhook: ok.URL + "/hook"}); err != nil {
		t.Fatal(err)
	}
	e.d.Sender = notify.Sender{TelegramBase: ok.URL}
	e.h = New(e.d)
	w := e.do("POST", "/api/settings/test-notify", `{"channel":"telegram"}`, c)
	expect(t, w, 200, "")
	if strings.TrimSpace(w.Body.String()) != `{"ok":true}` || got != "/bot1:abc/sendMessage server-hub 테스트 알림이에요." {
		t.Fatalf("body %s sent %q", w.Body, got)
	}
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	e.d.Sender = notify.Sender{TelegramBase: dead.URL}
	e.h = New(e.d)
	w = e.do("POST", "/api/settings/test-notify", `{"channel":"telegram"}`, c)
	expect(t, w, 502, "")
	if msg := decode[struct{ Error string }](t, w).Error; !strings.HasPrefix(msg, "텔레그램 전송 실패:") || strings.Contains(msg, "1:abc") {
		t.Fatalf("502 %q", msg)
	}
}

func TestPasswordChange(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	c := e.session()
	const next = "a brand new passphrase"
	expect(t, e.do("PUT", "/api/admin/password", `{"current":"nope nope nope","new":"`+next+`"}`, c), 403, "현재 비밀번호가 틀렸어요.")
	expect(t, e.do("PUT", "/api/admin/password", `{"current":"`+testPassword+`","new":"short"}`, c), 400, "비밀번호는 10자 이상이어야 해요.")
	expect(t, e.do("PUT", "/api/admin/password", `{"current":"`+testPassword+`","new":"`+next+`"}`, c), 204, "")
	evs := e.events("audit")
	if len(evs) != 1 || evs[0].Msg != "관리자 비밀번호 변경" || evs[0].Actor != "admin" {
		t.Fatalf("audit %+v", evs)
	}
	expect(t, e.do("POST", "/api/login", `{"password":"`+next+`"}`, nil), 204, "")
}

func TestLiveSSE(t *testing.T) {
	e := newEnv(t, true)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := e.session()
	req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/live", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(c)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" ||
		resp.Header.Get("Cache-Control") != "no-cache" || resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("status %d headers %v", resp.StatusCode, resp.Header)
	}
	br := bufio.NewReader(resp.Body)
	for _, want := range []string{"event: snapshot\n", "data: []\n", "\n"} {
		line, err := br.ReadString('\n')
		if err != nil || line != want {
			t.Fatalf("line %q (%v) want %q", line, err, want)
		}
	}
	e.d.Sessions.Delete(c.Value)
	if _, err := io.ReadAll(br); err != nil {
		t.Fatalf("stream did not end after logout: %v", err)
	}
}

func TestAlerterReportsSendFailure(t *testing.T) {
	e := newEnv(t, true)
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	if err := e.st.SetSetting("notify", notify.Config{TelegramToken: "1:abc", TelegramChat: "42"}); err != nil {
		t.Fatal(err)
	}
	alert := Alerter(e.st, notify.Sender{TelegramBase: dead.URL}, func() rules.Thresholds { return rules.DefaultThresholds }, func() time.Time { return t0 })
	alert(store.Server{ID: 7, Name: "db-01"}, rules.Transition{ServerID: 7, Cond: rules.CondDisk, Entered: true}, 91)
	deadline := time.Now().Add(5 * time.Second)
	for {
		evs := e.events("alert")
		if len(evs) == 1 {
			ev := evs[0]
			if ev.Msg != "알림 보내기 실패: 텔레그램" || ev.Actor != "시스템" || ev.ServerID != 7 || ev.ServerName != "db-01" || !ev.At.Equal(t0) {
				t.Fatalf("event %+v", ev)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no failure event, got %+v", evs)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
