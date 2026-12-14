package web

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/2junhee07/Server_Management/internal/conn"
	"github.com/2junhee07/Server_Management/internal/install"
	"github.com/2junhee07/Server_Management/internal/sshx"
	"github.com/2junhee07/Server_Management/internal/store"
)

const (
	msgNameTaken  = "이미 있는 이름이에요."
	msgDupServer  = "이미 등록된 서버예요"
	msgConfirmKey = "호스트 키를 확인해 주세요."
	msgKeyChanged = "호스트 키가 달라졌어요. 새 키가 맞는지 확인해 주세요."
)

func (h *handler) conflict(id int64, f serverFields) (string, error) {
	list, err := h.d.Store.ListServers()
	if err != nil {
		return "", err
	}
	for _, s := range list {
		switch {
		case s.ID == id:
		case strings.EqualFold(s.Host, f.Host) && s.Port == f.Port:
			return msgDupServer, nil
		case s.Name == f.Name:
			return msgNameTaken, nil
		}
	}
	return "", nil
}

func (h *handler) checkUnique(w http.ResponseWriter, id int64, f serverFields) bool {
	msg, err := h.conflict(id, f)
	switch {
	case err != nil:
		h.internal(w, err)
	case msg != "":
		writeErr(w, http.StatusConflict, msg)
	}
	return err == nil && msg == ""
}

func (h *handler) auditServer(s store.Server, msg string) {
	h.auditEvent(store.Event{ServerID: s.ID, ServerName: s.Name, Msg: msg, Actor: "admin"})
}

func (h *handler) rootClient(w http.ResponseWriter, id int64) (*sshx.Client, bool) {
	c, err := h.d.Manager.Client(id)
	if err != nil {
		writeErr(w, http.StatusConflict, conn.ErrNotConnected.Error())
		return nil, false
	}
	return c, true
}

func (h *handler) dialRoot(ctx context.Context, host string, port int, pinned string) (*sshx.Client, error) {
	return h.d.Installer.Dial(ctx, host, port, "root", sshx.Auth{Signer: h.d.Installer.HubSigner}, pinned)
}

func installRequest(f serverFields, c credentials) install.Request {
	return install.Request{Name: f.Name, Group: f.Group, Host: f.Host, Port: f.Port, User: f.User,
		Password: c.Password, PrivateKey: []byte(c.PrivateKey), SudoPassword: c.SudoPassword}
}

func errLine(msg string) map[string]string { return map[string]string{"error": msg} }

func doneLine(id int64, res install.Result) map[string]any {
	return map[string]any{"done": true, "server_id": id, "host_key_fingerprint": res.Fingerprint}
}

func (h *handler) streamInstall(w http.ResponseWriter, r *http.Request, req install.Request, save func(install.Result) any) {
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	send := func(v any) {
		if enc.Encode(v) == nil {
			rc.Flush()
		}
	}
	res, err := h.d.Installer.Install(r.Context(), req, func(e install.Event) { send(e) })
	if err != nil {
		send(errLine(err.Error()))
		return
	}
	send(save(res))
}

func (h *handler) saveAgentInfo(id int64, res install.Result) {
	sys, _ := json.Marshal(res.Sys)
	if err := h.d.Store.SetAgentInfo(id, res.AgentVersion, string(sys)); err != nil {
		log.Printf("web: server %d: save agent info: %v", id, err)
	}
}

func (h *handler) sharesHostKey(srv store.Server) (bool, error) {
	list, err := h.d.Store.ListServers()
	if err != nil {
		return false, err
	}
	return srv.HostKey != "" && slices.ContainsFunc(list, func(o store.Server) bool { return o.ID != srv.ID && o.HostKey == srv.HostKey }), nil
}

func (h *handler) undoInstall(ctx context.Context, srv store.Server) {
	if shared, _ := h.sharesHostKey(srv); shared {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	c, err := h.dialRoot(ctx, srv.Host, srv.Port, srv.HostKey)
	if err == nil {
		err = h.d.Installer.Uninstall(ctx, c)
		c.Close()
	}
	if err != nil {
		log.Printf("web: undo install on %s: %v", srv.Name, err)
	}
}

func (h *handler) createServer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		serverFields
		credentials
	}
	if !readJSON(w, r, &body) {
		return
	}
	f := body.serverFields
	if msg := f.validate(); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	if msg := validateLogin(f.User, body.credentials); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	if !h.checkUnique(w, 0, f) {
		return
	}
	h.streamInstall(w, r, installRequest(f, body.credentials), func(res install.Result) any {
		srv := store.Server{Name: f.Name, Group: f.Group, Host: f.Host, Port: f.Port, User: f.User, HostKey: res.HostKey}
		msg, err := h.conflict(0, f)
		if err == nil && msg == "" {
			srv.ID, err = h.d.Store.CreateServer(srv)
		}
		switch {
		case msg == msgDupServer:
			return errLine(msg)
		case msg != "" || errors.Is(err, store.ErrNameTaken):
			h.undoInstall(r.Context(), srv)
			return errLine(msgNameTaken)
		case err != nil:
			log.Printf("web: save new server %s: %v", f.Name, err)
			h.undoInstall(r.Context(), srv)
			return errLine(msgInternal)
		}
		h.saveAgentInfo(srv.ID, res)
		h.d.Manager.Add(srv)
		h.auditServer(srv, "서버 등록")
		return doneLine(srv.ID, res)
	})
}

func (h *handler) reinstall(w http.ResponseWriter, r *http.Request) {
	s, ok := h.serverByID(w, r)
	if !ok {
		return
	}
	var body struct {
		User          string `json:"user"`
		AcceptHostKey string `json:"accept_host_key"`
		credentials
	}
	if !readJSON(w, r, &body) {
		return
	}
	if msg := validateLogin(body.User, body.credentials); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	req := installRequest(serverFields{Name: s.Name, Group: s.Group, Host: s.Host, Port: s.Port, User: body.User}, body.credentials)
	req.HostKey = s.HostKey
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	c, err := h.d.Installer.Dial(ctx, s.Host, s.Port, body.User, sshx.Auth{}, s.HostKey)
	cancel()
	if err == nil {
		c.Close()
	}
	var changed *sshx.HostKeyMismatchError
	switch {
	case errors.As(err, &changed):
		if body.AcceptHostKey != changed.Fingerprint {
			writeJSON(w, http.StatusConflict, map[string]string{"error": msgKeyChanged, "host_key_fingerprint": changed.Fingerprint})
			return
		}
		req.HostKey = changed.HostKey
	case err != nil && !errors.Is(err, sshx.ErrAuth):
		writeErr(w, http.StatusBadGateway, conn.DialErrText(err))
		return
	}
	h.streamInstall(w, r, req, func(res install.Result) any {
		s.HostKey, s.User = res.HostKey, body.User
		if err := h.d.Store.UpdateServer(s); err != nil {
			log.Printf("web: server %d: save reinstall: %v", s.ID, err)
			return errLine(msgInternal)
		}
		h.saveAgentInfo(s.ID, res)
		h.d.Manager.Reconnect(s)
		h.auditServer(s, "서버 재설치")
		return doneLine(s.ID, res)
	})
}

func (h *handler) updateServer(w http.ResponseWriter, r *http.Request) {
	s, ok := h.serverByID(w, r)
	if !ok {
		return
	}
	var body struct {
		serverFields
		AcceptHostKey string `json:"accept_host_key"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	f := body.serverFields
	if msg := f.validate(); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	if !h.checkUnique(w, s.ID, f) {
		return
	}
	next := s
	next.Name, next.Group, next.Host, next.Port, next.User = f.Name, f.Group, f.Host, f.Port, f.User
	if f.Host != s.Host || f.Port != s.Port {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		c, err := h.dialRoot(ctx, f.Host, f.Port, "")
		cancel()
		if err != nil {
			writeErr(w, http.StatusBadGateway, conn.DialErrText(err))
			return
		}
		c.Close()
		if body.AcceptHostKey != c.Fingerprint {
			writeJSON(w, http.StatusConflict, map[string]string{"error": msgConfirmKey, "host_key_fingerprint": c.Fingerprint})
			return
		}
		next.HostKey = c.HostKey
		if !h.checkUnique(w, s.ID, f) {
			return
		}
	}
	err := h.d.Store.UpdateServer(next)
	switch {
	case errors.Is(err, store.ErrNameTaken):
		writeErr(w, http.StatusConflict, msgNameTaken)
		return
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, msgNoServer)
		return
	case err != nil:
		h.internal(w, err)
		return
	}
	h.d.Manager.Update(next)
	h.auditServer(next, "서버 정보 수정")
	h.server(w, r)
}

func (h *handler) testServer(w http.ResponseWriter, r *http.Request) {
	s, ok := h.serverByID(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	start := time.Now()
	c, err := h.dialRoot(ctx, s.Host, s.Port, s.HostKey)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": conn.DialErrText(err)})
		return
	}
	defer c.Close()
	if _, err := c.Run(ctx, "true", nil); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ms": time.Since(start).Milliseconds()})
}

func (h *handler) reinstallAgent(w http.ResponseWriter, r *http.Request) {
	s, ok := h.serverByID(w, r)
	if !ok {
		return
	}
	c, ok := h.rootClient(w, s.ID)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	arch, err := h.d.Installer.UploadAgent(ctx, c)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "에이전트 올리기 실패: "+runErrText(err))
		return
	}
	h.d.Manager.Reconnect(s)
	h.auditServer(s, "에이전트 재설치")
	writeJSON(w, http.StatusOK, map[string]string{"arch": arch, "agent_version": h.d.Installer.AgentVersion})
}

func (h *handler) deleteServer(w http.ResponseWriter, r *http.Request) {
	s, ok := h.serverByID(w, r)
	if !ok {
		return
	}
	var body struct {
		ConfirmName string `json:"confirm_name"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.ConfirmName) != s.Name {
		writeErr(w, http.StatusBadRequest, wrongName(s.Name))
		return
	}
	shared, err := h.sharesHostKey(s)
	if err != nil {
		h.internal(w, err)
		return
	}
	cleaned := false
	if c, err := h.d.Manager.Client(s.ID); err == nil && !shared {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		cleaned = h.d.Installer.Uninstall(ctx, c) == nil
		cancel()
	}
	h.d.Manager.Remove(s.ID)
	if err := h.d.Store.DeleteServer(s.ID); err != nil {
		h.internal(w, err)
		return
	}
	h.forgetContainers(s.ID)
	msg := "서버 삭제"
	switch {
	case shared:
		msg = "서버 삭제 (같은 서버의 다른 등록이 있어 정리 안 함)"
	case !cleaned:
		msg = "서버 삭제 (서버 정리 못 함)"
	}
	h.auditServer(s, msg)
	writeJSON(w, http.StatusOK, map[string]bool{"cleaned": cleaned, "shared": shared})
}
