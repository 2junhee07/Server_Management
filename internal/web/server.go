package web

import (
	"embed"
	"encoding/json"
	"io/fs"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/2junhee07/Server_Management/internal/auth"
	"github.com/2junhee07/Server_Management/internal/conn"
	"github.com/2junhee07/Server_Management/internal/install"
	"github.com/2junhee07/Server_Management/internal/notify"
	"github.com/2junhee07/Server_Management/internal/store"
)

//go:embed static
var staticFiles embed.FS

type Deps struct {
	Store        *store.Store
	Manager      *conn.Manager
	Installer    *install.Installer
	Sessions     *auth.Sessions
	Limiter      *auth.Limiter
	Sender       notify.Sender
	Now          func() time.Time
	LiveEvery    time.Duration
	ConsoleIdle  time.Duration
	SessionCheck time.Duration
}

type handler struct {
	d      Deps
	authMu sync.Mutex

	containersMu sync.Mutex
	containers   map[int64]map[string]string
}

const (
	cookieName      = "sh_session"
	sessionMaxAge   = 7 * 24 * 60 * 60
	passwordKey     = "admin_password_hash"
	msgNoPassword   = "관리자 비밀번호가 없어요. hub 서버에서 server-hub passwd를 실행하세요."
	msgLocked       = "5번 틀려서 15분 동안 잠겼어요."
	msgBadOrigin    = "잘못된 요청 출처예요."
	msgLoginNeeded  = "로그인이 필요해요."
	msgInternal     = "내부 오류예요."
	msgBadRequest   = "요청 형식이 올바르지 않아요."
	contentSecurity = "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
)

func New(d Deps) http.Handler {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.LiveEvery == 0 {
		d.LiveEvery = 2 * time.Second
	}
	if d.ConsoleIdle == 0 {
		d.ConsoleIdle = 30 * time.Minute
	}
	if d.SessionCheck == 0 {
		d.SessionCheck = 30 * time.Second
	}
	h := &handler{d: d, containers: map[int64]map[string]string{}}
	api := http.NewServeMux()
	api.HandleFunc("POST /api/login", h.login)
	api.HandleFunc("POST /api/logout", h.logout)
	api.HandleFunc("GET /api/servers", h.servers)
	api.HandleFunc("GET /api/servers/{id}", h.server)
	api.HandleFunc("GET /api/servers/{id}/metrics", h.metrics)
	api.HandleFunc("POST /api/servers", h.createServer)
	api.HandleFunc("PATCH /api/servers/{id}", h.updateServer)
	api.HandleFunc("DELETE /api/servers/{id}", h.deleteServer)
	api.HandleFunc("POST /api/servers/{id}/test", h.testServer)
	api.HandleFunc("POST /api/servers/{id}/reinstall-agent", h.reinstallAgent)
	api.HandleFunc("POST /api/servers/{id}/reinstall", h.reinstall)
	api.HandleFunc("GET /api/servers/{id}/inventory", h.inventory)
	api.HandleFunc("POST /api/servers/{id}/docker", h.docker)
	api.HandleFunc("POST /api/servers/{id}/power", h.power)
	api.HandleFunc("GET /api/servers/{id}/console", h.console)
	api.HandleFunc("GET /api/live", h.live)
	api.HandleFunc("GET /api/events", h.events)
	api.HandleFunc("GET /api/settings", h.getSettings)
	api.HandleFunc("PUT /api/settings", h.putSettings)
	api.HandleFunc("POST /api/settings/test-notify", h.testNotify)
	api.HandleFunc("PUT /api/admin/password", h.changePassword)
	api.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "요청한 API가 없어요.")
	})
	static, _ := fs.Sub(staticFiles, "static")
	mux := http.NewServeMux()
	mux.Handle("/api/", h.guard(api))
	files := http.FileServerFS(static)
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	}))
	return securityHeaders(mux)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("X-Frame-Options", "DENY")
		hd.Set("Referrer-Policy", "no-referrer")
		hd.Set("Content-Security-Policy", contentSecurity)
		next.ServeHTTP(w, r)
	})
}

func (h *handler) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hash, err := h.passwordHash()
		switch {
		case err != nil:
			h.internal(w, err)
		case hash == "":
			writeErr(w, http.StatusServiceUnavailable, msgNoPassword)
		case !safeMethod(r.Method) && !auth.SameOrigin(r):
			writeErr(w, http.StatusForbidden, msgBadOrigin)
		case !(r.Method == http.MethodPost && r.URL.Path == "/api/login") && !h.loggedIn(r):
			writeErr(w, http.StatusUnauthorized, msgLoginNeeded)
		default:
			next.ServeHTTP(w, r)
		}
	})
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

func (h *handler) loggedIn(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	return err == nil && h.d.Sessions.Valid(c.Value, h.d.Now())
}

func (h *handler) passwordHash() (string, error) {
	var hash string
	_, err := h.d.Store.GetSetting(passwordKey, &hash)
	return hash, err
}

type passwordCheck int

const (
	passwordOK passwordCheck = iota
	passwordWrong
	passwordLocked
)

func (h *handler) checkAdminPassword(ip, pw string) (passwordCheck, error) {
	h.authMu.Lock()
	defer h.authMu.Unlock()
	now := h.d.Now()
	if h.d.Limiter.Locked(ip, now) {
		return passwordLocked, nil
	}
	hash, err := h.passwordHash()
	if err != nil {
		return passwordWrong, err
	}
	if !auth.CheckPassword(hash, pw) {
		h.d.Limiter.Fail(ip, now)
		return passwordWrong, nil
	}
	h.d.Limiter.Reset(ip)
	return passwordOK, nil
}

func (h *handler) login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	ip := clientIP(r)
	res, err := h.checkAdminPassword(ip, body.Password)
	switch {
	case err != nil:
		h.internal(w, err)
		return
	case res == passwordLocked:
		writeErr(w, http.StatusTooManyRequests, msgLocked)
		return
	case res == passwordWrong:
		h.audit("시스템", "로그인 실패 ("+ip+")")
		writeErr(w, http.StatusUnauthorized, "비밀번호가 틀렸어요.")
		return
	}
	setSessionCookie(w, h.d.Sessions.New(h.d.Now()), sessionMaxAge)
	h.audit("admin", "로그인 ("+ip+")")
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		h.d.Sessions.Delete(c.Value)
	}
	setSessionCookie(w, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

func setSessionCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (h *handler) audit(actor, msg string) {
	h.auditEvent(store.Event{Msg: msg, Actor: actor})
}

func (h *handler) auditEvent(ev store.Event) {
	ev.At, ev.Kind = h.d.Now(), "audit"
	if err := h.d.Store.AddEvent(ev); err != nil {
		log.Printf("web: save audit event: %v", err)
	}
}

func readJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(dst); err != nil {
		writeErr(w, http.StatusBadRequest, msgBadRequest)
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("web: write response: %v", err)
	}
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func (h *handler) internal(w http.ResponseWriter, err error) {
	log.Printf("web: %v", err)
	writeErr(w, http.StatusInternalServerError, msgInternal)
}
