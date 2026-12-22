package web

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"

	"github.com/2junhee07/Server_Management/internal/conn"
	"github.com/2junhee07/Server_Management/internal/install"
	"github.com/2junhee07/Server_Management/internal/proto"
	"github.com/2junhee07/Server_Management/internal/sshtest"
	"github.com/2junhee07/Server_Management/internal/sshx"
	"github.com/2junhee07/Server_Management/internal/store"
)

const (
	agentCmd     = "/usr/local/bin/server-hub-agent"
	agentVer     = "v1.2.3"
	sshPassword  = "ssh-PW-7f3a9-unique"
	sudoPassword = "sudo-PW-2c8e1-unique"
	removeAgent  = `sh -c 'rm -f /usr/local/bin/server-hub-agent'`
)

var pgID = strings.Repeat("ab12", 16)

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

func authorizedKey(k ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
}

func fakeHost(user, cmd string, stdin io.Reader, stdout, stderr io.Writer) int {
	if cmd == agentCmd+" stream" {
		fmt.Fprintln(stdout, `{"type":"sysinfo","sys":{"os":"Ubuntu 24.04","hostname":"web1"}}`)
		fmt.Fprintln(stdout, `{"type":"sample","sample":{"ts":1}}`)
		io.Copy(io.Discard, stdin)
		return 0
	}
	io.Copy(io.Discard, stdin)
	switch {
	case strings.HasPrefix(cmd, "uname -m;"):
		fmt.Fprint(stdout, "x86_64\nsystemd=yes\n0\nagent=no\n")
	case cmd == "uname -m":
		fmt.Fprintln(stdout, "x86_64")
	case cmd == agentCmd+" version":
		fmt.Fprintln(stdout, agentVer)
	case cmd == agentCmd+" inventory":
		fmt.Fprintf(stdout, `{"containers":[{"id":%q,"name":"pgbouncer","state":"running"}],"services":["nginx.service"],"ports":[],"procs":[]}`, pgID)
	case cmd == agentCmd+" docker stop "+pgID:
		fmt.Fprintf(stdout, `{"id":%q,"name":"pgbouncer","state":"exited","status":"Exited (0)"}`, pgID)
	case cmd == agentCmd+" docker rm "+pgID:
		fmt.Fprintf(stdout, `{"id":%q,"name":"","state":"removed","status":""}`, pgID)
	}
	return 0
}

type sshRig struct {
	hub, host ssh.Signer
	srv       *sshtest.Server
	addr      string
	port      int
	inst      *install.Installer
}

func (e *env) withSSH(srv *sshtest.Server, hubOnRoot bool) *sshRig {
	t := e.t
	r := &sshRig{hub: newSigner(t), host: newSigner(t), srv: srv}
	srv.HostSigner = r.host
	if srv.Handle == nil {
		srv.Handle = fakeHost
	}
	if hubOnRoot {
		srv.Keys = map[string][]ssh.PublicKey{"root": {r.hub.PublicKey()}}
	}
	r.addr, r.port = sshtest.Start(t, srv)
	r.inst = &install.Installer{
		HubSigner:    r.hub,
		HubPubKey:    authorizedKey(r.hub.PublicKey()) + " server-hub",
		Agent:        func(string) ([]byte, error) { return []byte("agent-binary"), nil },
		AgentVersion: agentVer,
		Dial:         sshx.Dial,
	}
	e.d.Installer = r.inst
	e.h = New(e.d)
	return r
}

func (e *env) connect(r *sshRig, name string) int64 {
	t := e.t
	id, err := e.st.CreateServer(store.Server{Name: name, Group: "prod", Host: r.addr, Port: r.port, User: "root", HostKey: authorizedKey(r.host.PublicKey())})
	if err != nil {
		t.Fatal(err)
	}
	m := conn.New(conn.Deps{Store: e.st, Signer: r.hub, Installer: r.inst, AgentVersion: agentVer, Dial: sshx.Dial, Now: e.d.Now})
	ctx, cancel := context.WithCancel(context.Background())
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		m.Wait()
	})
	e.d.Manager = m
	e.h = New(e.d)
	eventually(t, "manager connection", func() bool {
		_, err := m.Client(id)
		return err == nil
	})
	return id
}

func otherCmds(srv *sshtest.Server) []string {
	var out []string
	for _, c := range srv.Cmds() {
		if c != agentCmd+" version" && c != agentCmd+" stream" {
			out = append(out, c)
		}
	}
	return out
}

func (e *env) auditMsgs() []string {
	var out []string
	for _, ev := range e.events("audit") {
		out = append(out, ev.Msg)
	}
	return out
}

func (e *env) serverAudit(id int64, name, msg string) {
	e.t.Helper()
	for _, ev := range e.events("audit") {
		if ev.Msg == msg {
			if ev.ServerID != id || ev.ServerName != name || ev.Actor != "admin" || !ev.At.Equal(t0) {
				e.t.Fatalf("audit %+v", ev)
			}
			return
		}
	}
	e.t.Fatalf("no audit %q in %q", msg, e.auditMsgs())
}

type streamLine struct {
	Step               int
	State              string
	Detail             string
	Done               bool
	ServerID           int64  `json:"server_id"`
	HostKeyFingerprint string `json:"host_key_fingerprint"`
	Error              string
}

func streamLines(t *testing.T, w *httptest.ResponseRecorder) []streamLine {
	t.Helper()
	if ct := w.Header().Get("Content-Type"); ct != "application/x-ndjson" {
		t.Fatalf("content type %q, body %s", ct, w.Body)
	}
	var out []streamLine
	for _, l := range strings.Split(strings.TrimSpace(w.Body.String()), "\n") {
		var s streamLine
		if err := json.Unmarshal([]byte(l), &s); err != nil {
			t.Fatalf("line %q: %v", l, err)
		}
		out = append(out, s)
	}
	return out
}

func installBody(r *sshRig, name string) string {
	b, _ := json.Marshal(map[string]any{"name": name, "group": "", "host": r.addr, "port": r.port, "user": "root",
		"password": sshPassword, "sudo_password": sudoPassword})
	return string(b)
}

func (e *env) serverCount() int {
	e.t.Helper()
	list, err := e.st.ListServers()
	if err != nil {
		e.t.Fatal(err)
	}
	return len(list)
}

func TestPowerConfirmName(t *testing.T) {
	checkNoLeaks(t)
	e := newEnv(t, true)
	r := e.withSSH(&sshtest.Server{}, true)
	id := e.connect(r, "db-01")
	c, path := e.session(), "/api/servers/"+itoa(id)+"/power"
	const wrong = "이름이 달라요. db-01을 그대로 입력하세요."
	expect(t, e.do("POST", path, `{"action":"reboot","confirm_name":"DB-01"}`, c), 400, wrong)
	expect(t, e.do("POST", path, `{"action":"reboot","confirm_name":""}`, c), 400, wrong)
	expect(t, e.do("POST", path, `{"action":"poweroff","confirm_name":"db-02"}`, c), 400, wrong)
	expect(t, e.do("POST", path, `{"action":"halt","confirm_name":"db-01"}`, c), 400, "작업 형식이 맞지 않아요.")
	if got := otherCmds(r.srv); len(got) != 0 {
		t.Fatalf("remote commands after 400: %q", got)
	}
	if srv, _ := e.st.GetServer(id); srv.PoweredOff {
		t.Fatal("400 marked powered off")
	}
	w := e.do("POST", path, `{"action":"reboot","confirm_name":" db-01 "}`, c)
	expect(t, w, 200, "")
	if strings.TrimSpace(w.Body.String()) != `{"ok":true}` {
		t.Fatalf("body %s", w.Body)
	}
	expect(t, e.do("POST", path, `{"action":"poweroff","confirm_name":"db-01"}`, c), 200, "")
	if got := otherCmds(r.srv); !slices.Equal(got, []string{"systemctl reboot", "systemctl poweroff"}) {
		t.Fatalf("remote commands %q", got)
	}
	if srv, _ := e.st.GetServer(id); !srv.PoweredOff {
		t.Fatal("poweroff not marked")
	}
	e.serverAudit(id, "db-01", "재시작")
	e.serverAudit(id, "db-01", "종료")
}

func TestPoweroffFailureClearsMark(t *testing.T) {
	checkNoLeaks(t)
	e := newEnv(t, true)
	r := e.withSSH(&sshtest.Server{Handle: func(user, cmd string, stdin io.Reader, stdout, stderr io.Writer) int {
		if cmd == "systemctl poweroff" {
			fmt.Fprintln(stderr, "  Access denied  ")
			return 1
		}
		return fakeHost(user, cmd, stdin, stdout, stderr)
	}}, true)
	id := e.connect(r, "db-01")
	expect(t, e.do("POST", "/api/servers/"+itoa(id)+"/power", `{"action":"poweroff","confirm_name":"db-01"}`, e.session()), 502, "종료 명령 실패: Access denied")
	eventually(t, "powered off cleared by reconnect", func() bool {
		srv, err := e.st.GetServer(id)
		return err == nil && !srv.PoweredOff
	})
	if msgs := e.auditMsgs(); len(msgs) != 0 {
		t.Fatalf("audit %q", msgs)
	}
}

func TestDockerRejectsUnknownID(t *testing.T) {
	checkNoLeaks(t)
	e := newEnv(t, true)
	r := e.withSSH(&sshtest.Server{}, true)
	id := e.connect(r, "db-01")
	c, path := e.session(), "/api/servers/"+itoa(id)+"/docker"
	const unknown = "목록에 없는 컨테이너예요. 새로 고침 후 다시 해 주세요."
	expect(t, e.do("POST", path, `{"action":"stop","id":"`+pgID+`"}`, c), 400, unknown)
	expect(t, e.do("GET", "/api/servers/"+itoa(id)+"/inventory", "", c), 200, "")
	expect(t, e.do("POST", path, `{"action":"stop","id":"`+strings.Repeat("cd", 32)+`"}`, c), 400, unknown)
	expect(t, e.do("POST", path, `{"action":"stop","id":"abc;rm"}`, c), 400, unknown)
	expect(t, e.do("POST", path, `{"action":"kill","id":"`+pgID+`"}`, c), 400, "작업 형식이 맞지 않아요.")
	if got := otherCmds(r.srv); !slices.Equal(got, []string{agentCmd + " inventory"}) {
		t.Fatalf("remote commands %q", got)
	}
	if msgs := e.auditMsgs(); len(msgs) != 0 {
		t.Fatalf("audit %q", msgs)
	}
}

func TestDockerRunsAndAudits(t *testing.T) {
	checkNoLeaks(t)
	e := newEnv(t, true)
	r := e.withSSH(&sshtest.Server{}, true)
	id := e.connect(r, "db-01")
	c := e.session()
	w := e.do("GET", "/api/servers/"+itoa(id)+"/inventory", "", c)
	expect(t, w, 200, "")
	inv := decode[proto.Inventory](t, w)
	if len(inv.Containers) != 1 || inv.Containers[0].Name != "pgbouncer" || !slices.Equal(inv.Services, []string{"nginx.service"}) {
		t.Fatalf("inventory %s", w.Body)
	}
	w = e.do("POST", "/api/servers/"+itoa(id)+"/docker", `{"action":"stop","id":"`+pgID+`"}`, c)
	expect(t, w, 200, "")
	if ct := decode[proto.Container](t, w); ct.ID != pgID || ct.State != "exited" {
		t.Fatalf("container %s", w.Body)
	}
	want := []string{agentCmd + " inventory", agentCmd + " docker stop " + pgID}
	if got := otherCmds(r.srv); !slices.Equal(got, want) {
		t.Fatalf("remote commands %q", got)
	}
	e.serverAudit(id, "db-01", "pgbouncer 컨테이너 중지")
}

func TestDockerRemoveForgetsAndAudits(t *testing.T) {
	checkNoLeaks(t)
	e := newEnv(t, true)
	r := e.withSSH(&sshtest.Server{}, true)
	id := e.connect(r, "db-01")
	c, path := e.session(), "/api/servers/"+itoa(id)+"/docker"
	expect(t, e.do("GET", "/api/servers/"+itoa(id)+"/inventory", "", c), 200, "")
	w := e.do("POST", path, `{"action":"rm","id":"`+pgID+`"}`, c)
	expect(t, w, 200, "")
	if ct := decode[proto.Container](t, w); ct.ID != pgID || ct.State != "removed" {
		t.Fatalf("container %s", w.Body)
	}
	expect(t, e.do("POST", path, `{"action":"start","id":"`+pgID+`"}`, c), 400, msgUnknownDocker)
	want := []string{agentCmd + " inventory", agentCmd + " docker rm " + pgID}
	if got := otherCmds(r.srv); !slices.Equal(got, want) {
		t.Fatalf("remote commands %q", got)
	}
	e.serverAudit(id, "db-01", "pgbouncer 컨테이너 삭제")
}

func TestInstallNoRowOnFailure(t *testing.T) {
	t.Run("root refused", func(t *testing.T) {
		checkNoLeaks(t)
		e := newEnv(t, true)
		r := e.withSSH(&sshtest.Server{Passwords: map[string]string{"root": sshPassword}}, false)
		lines := streamLines(t, e.do("POST", "/api/servers", installBody(r, "web-01"), e.session()))
		last := lines[len(lines)-1]
		if last.Error != "root 키 접속이 거부됐어요. /etc/ssh/sshd_config의 PermitRootLogin을 prohibit-password로 바꾸고 sshd를 재시작한 뒤 다시 시도하세요." || last.Done {
			t.Fatalf("last line %+v", last)
		}
		if lines[len(lines)-2] != (streamLine{Step: 5, State: "fail", Detail: last.Error}) {
			t.Fatalf("lines %+v", lines)
		}
		if n := e.serverCount(); n != 0 {
			t.Fatalf("%d servers", n)
		}
	})
	t.Run("browser closed", func(t *testing.T) {
		checkNoLeaks(t)
		e := newEnv(t, true)
		r := e.withSSH(&sshtest.Server{Passwords: map[string]string{"root": sshPassword}}, true)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		w := cancelAtStep{httptest.NewRecorder(), cancel}
		e.h.ServeHTTP(w, e.request("POST", "/api/servers", installBody(r, "web-01"), e.session()).WithContext(ctx))
		lines := streamLines(t, w.ResponseRecorder)
		if last := lines[len(lines)-1]; !strings.HasPrefix(last.Error, "취소됨") {
			t.Fatalf("last line %+v", last)
		}
		if n := e.serverCount(); n != 0 {
			t.Fatalf("%d servers", n)
		}
		if cmds := r.srv.Cmds(); cmds[len(cmds)-1] != removeAgent {
			t.Fatalf("not rolled back: %q", cmds)
		}
	})
	t.Run("save fails", func(t *testing.T) {
		checkNoLeaks(t)
		e := newEnv(t, true)
		r := e.withSSH(&sshtest.Server{Passwords: map[string]string{"root": sshPassword}}, true)
		db, err := sql.Open("sqlite", e.dbPath)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(`CREATE TRIGGER block_servers BEFORE INSERT ON servers BEGIN SELECT RAISE(ABORT, 'blocked'); END`); err != nil {
			t.Fatal(err)
		}
		lines := streamLines(t, e.do("POST", "/api/servers", installBody(r, "web-01"), e.session()))
		if last := lines[len(lines)-1]; last != (streamLine{Error: "내부 오류예요."}) {
			t.Fatalf("last line %+v", last)
		}
		if n := e.serverCount(); n != 0 {
			t.Fatalf("%d servers", n)
		}
		cmds := r.srv.Cmds()
		if i := slices.Index(cmds, agentCmd+" stream"); i < 0 || !slices.Contains(cmds[i:], removeAgent) {
			t.Fatalf("not cleaned up: %q", cmds)
		}
	})
}

type cancelAtStep struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
}

func (c cancelAtStep) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte(`"step":4,"state":"ok"`)) {
		c.cancel()
	}
	return c.ResponseRecorder.Write(p)
}

func TestInstallStreamsSteps(t *testing.T) {
	checkNoLeaks(t)
	e := newEnv(t, true)
	r := e.withSSH(&sshtest.Server{Passwords: map[string]string{"root": sshPassword}}, true)
	lines := streamLines(t, e.do("POST", "/api/servers", installBody(r, "web-01"), e.session()))
	if len(lines) != 11 {
		t.Fatalf("lines %+v", lines)
	}
	for i, l := range lines[:10] {
		state := "run"
		if i%2 == 1 {
			state = "ok"
		}
		if l.Step != i/2+1 || l.State != state || l.Done || l.Error != "" {
			t.Fatalf("line %d %+v", i, l)
		}
	}
	fp := ssh.FingerprintSHA256(r.host.PublicKey())
	last := lines[10]
	if !last.Done || last.ServerID == 0 || last.HostKeyFingerprint != fp || last.Error != "" {
		t.Fatalf("last line %+v", last)
	}
	list, err := e.st.ListServers()
	if err != nil || len(list) != 1 {
		t.Fatalf("servers %+v %v", list, err)
	}
	s := list[0]
	if s.ID != last.ServerID || s.Name != "web-01" || s.Group != "기본" || s.Host != r.addr || s.Port != r.port || s.User != "root" ||
		s.HostKey != authorizedKey(r.host.PublicKey()) || s.AgentVersion != agentVer || !strings.Contains(s.SysInfoJSON, "Ubuntu 24.04") {
		t.Fatalf("server %+v", s)
	}
	e.serverAudit(s.ID, "web-01", "서버 등록")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		b, err := os.ReadFile(e.dbPath + suffix)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if bytes.Contains(b, []byte(sshPassword)) || bytes.Contains(b, []byte(sudoPassword)) {
			t.Fatalf("secret in hub.db%s", suffix)
		}
	}
}

func TestPatchHostKeyConfirm(t *testing.T) {
	checkNoLeaks(t)
	e := newEnv(t, true)
	r := e.withSSH(&sshtest.Server{}, true)
	id, err := e.st.CreateServer(store.Server{Name: "db-01", Group: "prod", Host: "10.0.0.5", Port: 22, User: "ubuntu", HostKey: "ssh-ed25519 AAAAold"})
	if err != nil {
		t.Fatal(err)
	}
	c, path := e.session(), "/api/servers/"+itoa(id)
	body := fmt.Sprintf(`{"name":"db-01","group":"prod","host":%q,"port":%d,"user":"ubuntu"`, r.addr, r.port)
	fp := ssh.FingerprintSHA256(r.host.PublicKey())
	for _, accept := range []string{"", `,"accept_host_key":"SHA256:wrong"`} {
		w := e.do("PATCH", path, body+accept+"}", c)
		expect(t, w, 409, "호스트 키를 확인해 주세요.")
		if got := decode[struct {
			FP string `json:"host_key_fingerprint"`
		}](t, w).FP; got != fp {
			t.Fatalf("fingerprint %q want %q", got, fp)
		}
	}
	if s, _ := e.st.GetServer(id); s.Host != "10.0.0.5" || s.HostKey != "ssh-ed25519 AAAAold" {
		t.Fatalf("409 changed the row: %+v", s)
	}
	w := e.do("PATCH", path, body+`,"accept_host_key":"`+fp+`"}`, c)
	expect(t, w, 200, "")
	if out := decode[serverOut](t, w); out.ID != id || out.Host != r.addr || out.Port != r.port || len(out.Minutes) != 60 {
		t.Fatalf("patch response %s", w.Body)
	}
	if s, _ := e.st.GetServer(id); s.HostKey != authorizedKey(r.host.PublicKey()) {
		t.Fatalf("host key %q", s.HostKey)
	}
	e.serverAudit(id, "db-01", "서버 정보 수정")
	w = e.do("PATCH", path, fmt.Sprintf(`{"name":"db-02","group":" ","host":%q,"port":%d,"user":"ubuntu"}`, r.addr, r.port), c)
	expect(t, w, 200, "")
	if s, _ := e.st.GetServer(id); s.Name != "db-02" || s.Group != "기본" {
		t.Fatalf("rename %+v", s)
	}
	unreachable := fmt.Sprintf(`{"name":"db-02","group":"prod","host":"127.0.0.1","port":%d,"user":"ubuntu"}`, closedPort(t))
	expect(t, e.do("PATCH", path, unreachable, c), 502, "연결 안 됨")
}

func closedPort(t *testing.T) int {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	return srv.Listener.Addr().(*net.TCPAddr).Port
}

func TestValidateInputs(t *testing.T) {
	e := newEnv(t, true)
	c := e.session()
	for _, s := range []store.Server{
		{Name: "db-01", Host: "Web.Example", Port: 22, User: "u"},
		{Name: strings.Repeat("가", 40), Host: "10.0.0.9", Port: 22, User: "u"},
	} {
		if _, err := e.st.CreateServer(s); err != nil {
			t.Fatal(err)
		}
	}
	post := func(change map[string]any) *httptest.ResponseRecorder {
		body := map[string]any{"name": "db-09", "group": "prod", "host": "10.0.0.5", "port": 22, "user": "ubuntu", "password": "pw"}
		for k, v := range change {
			body[k] = v
		}
		b, _ := json.Marshal(body)
		return e.do("POST", "/api/servers", string(b), c)
	}
	bad := []struct {
		field string
		value any
		msg   string
	}{
		{"name", strings.Repeat("a", 41), "이름 형식이 맞지 않아요."},
		{"name", "a b", "이름 형식이 맞지 않아요."},
		{"name", "", "이름 형식이 맞지 않아요."},
		{"group", "a\x01b", "그룹 형식이 맞지 않아요."},
		{"group", strings.Repeat("가", 41), "그룹 형식이 맞지 않아요."},
		{"port", 0, "포트 형식이 맞지 않아요."},
		{"port", 65536, "포트 형식이 맞지 않아요."},
		{"host", "-bad", "호스트 형식이 맞지 않아요."},
		{"host", "[::1]", "호스트 형식이 맞지 않아요."},
		{"host", "fe80::1%eth0", "호스트 형식이 맞지 않아요."},
		{"host", "a..b", "호스트 형식이 맞지 않아요."},
		{"host", "bad_label.com", "호스트 형식이 맞지 않아요."},
		{"host", strings.Repeat("a.", 126) + "ab", "호스트 형식이 맞지 않아요."},
		{"user", "Root", "사용자 형식이 맞지 않아요."},
		{"user", "1abc", "사용자 형식이 맞지 않아요."},
		{"password", "", "비밀번호나 개인 키를 입력하세요."},
		{"password", strings.Repeat("p", 1025), "비밀번호 형식이 맞지 않아요."},
		{"sudo_password", strings.Repeat("p", 1025), "비밀번호 형식이 맞지 않아요."},
		{"private_key", strings.Repeat("k", 16<<10+1), "개인 키 형식이 맞지 않아요."},
	}
	for _, b := range bad {
		expect(t, post(map[string]any{b.field: b.value}), 400, b.msg)
	}
	taken := []map[string]any{
		{"name": "db-01"},
		{"name": strings.Repeat("가", 40)},
		{"name": "db-01", "host": "::1"},
		{"name": "db-01", "host": "2001:db8::1"},
		{"name": "db-01", "host": strings.Repeat("a.", 125) + "abc"},
		{"name": "db-01", "group": "  ", "user": "_svc-1"},
		{"name": "db-01", "password": "", "private_key": "k"},
	}
	for _, change := range taken {
		expect(t, post(change), 409, "이미 있는 이름이에요.")
	}
	expect(t, post(map[string]any{"host": "web.example"}), 409, "이미 등록된 서버예요")
	id3, err := e.st.CreateServer(store.Server{Name: "db-03", Host: "10.0.0.3", Port: 22, User: "u"})
	if err != nil {
		t.Fatal(err)
	}
	patch := func(name, host string) *httptest.ResponseRecorder {
		return e.do("PATCH", "/api/servers/"+itoa(id3), fmt.Sprintf(`{"name":%q,"group":"g","host":%q,"port":22,"user":"u"}`, name, host), c)
	}
	expect(t, patch("a b", "10.0.0.3"), 400, "이름 형식이 맞지 않아요.")
	expect(t, patch("db-01", "10.0.0.3"), 409, "이미 있는 이름이에요.")
	expect(t, patch("db-03", "WEB.example"), 409, "이미 등록된 서버예요")
	expect(t, e.do("PATCH", "/api/servers/999", `{"name":"x","group":"g","host":"h","port":22,"user":"u"}`, c), 404, "서버를 찾을 수 없어요.")
	if n := e.serverCount(); n != 3 || len(e.events("audit")) != 0 {
		t.Fatalf("%d servers, audit %q", n, e.auditMsgs())
	}
}

func TestConsoleRejectsCrossOrigin(t *testing.T) {
	e := newEnv(t, true)
	id, err := e.st.CreateServer(store.Server{Name: "db-01", Host: "10.0.0.5", Port: 22, User: "u"})
	if err != nil {
		t.Fatal(err)
	}
	upgrade := func(origin string) *httptest.ResponseRecorder {
		r := e.request("GET", "/api/servers/"+itoa(id)+"/console", "", e.session())
		r.Header.Set("Connection", "Upgrade")
		r.Header.Set("Upgrade", "websocket")
		r.Header.Set("Sec-WebSocket-Version", "13")
		r.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
		r.Header.Set("Origin", origin)
		if origin == "" {
			r.Header.Del("Origin")
		}
		return e.send(r)
	}
	for _, origin := range []string{"https://evil.example", "http://example.com.evil", ""} {
		w := upgrade(origin)
		expect(t, w, 403, "잘못된 요청 출처예요.")
		if w.Header().Get("Upgrade") != "" || w.Header().Get("Sec-WebSocket-Accept") != "" {
			t.Fatalf("upgraded for origin %q: %v", origin, w.Header())
		}
	}
	expect(t, upgrade("http://example.com"), 409, "서버에 연결돼 있지 않아요")
	if msgs := e.auditMsgs(); len(msgs) != 0 {
		t.Fatalf("audit %q", msgs)
	}
}

func TestDeleteUnreachable(t *testing.T) {
	e := newEnv(t, true)
	id, err := e.st.CreateServer(store.Server{Name: "db-01", Host: "10.0.0.5", Port: 22, User: "u"})
	if err != nil {
		t.Fatal(err)
	}
	c, path := e.session(), "/api/servers/"+itoa(id)
	expect(t, e.do("POST", path+"/power", `{"action":"reboot","confirm_name":"db-01"}`, c), 409, "서버에 연결돼 있지 않아요")
	const wrong = "이름이 달라요. db-01을 그대로 입력하세요."
	expect(t, e.do("DELETE", path, "", c), 400, "요청 형식이 올바르지 않아요.")
	expect(t, e.do("DELETE", path, `{}`, c), 400, wrong)
	expect(t, e.do("DELETE", path, `{"confirm_name":"DB-01"}`, c), 400, wrong)
	if _, err := e.st.GetServer(id); err != nil || len(e.events("audit")) != 0 {
		t.Fatalf("400 deleted: %v, audit %q", err, e.auditMsgs())
	}
	w := e.do("DELETE", path, `{"confirm_name":" db-01 "}`, c)
	expect(t, w, 200, "")
	if strings.TrimSpace(w.Body.String()) != `{"cleaned":false,"shared":false}` {
		t.Fatalf("body %s", w.Body)
	}
	if _, err := e.st.GetServer(id); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("row still there: %v", err)
	}
	e.serverAudit(id, "db-01", "서버 삭제 (서버 정리 못 함)")
	expect(t, e.do("DELETE", path, `{"confirm_name":"db-01"}`, c), 404, "서버를 찾을 수 없어요.")
}

func TestDeleteCleansConnected(t *testing.T) {
	checkNoLeaks(t)
	e := newEnv(t, true)
	r := e.withSSH(&sshtest.Server{}, true)
	id := e.connect(r, "db-01")
	c := e.session()
	expect(t, e.do("GET", "/api/servers/"+itoa(id)+"/inventory", "", c), 200, "")
	w := e.do("DELETE", "/api/servers/"+itoa(id), `{"confirm_name":"db-01"}`, c)
	expect(t, w, 200, "")
	if strings.TrimSpace(w.Body.String()) != `{"cleaned":true,"shared":false}` {
		t.Fatalf("body %s", w.Body)
	}
	if got := otherCmds(r.srv); len(got) != 3 || got[2] != removeAgent {
		t.Fatalf("remote commands %q", got)
	}
	if _, err := e.st.GetServer(id); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("row still there: %v", err)
	}
	if len(e.d.Manager.Snapshot()) != 0 {
		t.Fatal("manager still tracks the server")
	}
	e.serverAudit(id, "db-01", "서버 삭제")
}

func TestDeleteKeepsSharedHostKey(t *testing.T) {
	checkNoLeaks(t)
	e := newEnv(t, true)
	r := e.withSSH(&sshtest.Server{}, true)
	twin, err := e.st.CreateServer(store.Server{Name: "db-01-ip", Host: "localhost", Port: r.port, User: "root", HostKey: authorizedKey(r.host.PublicKey())})
	if err != nil {
		t.Fatal(err)
	}
	id := e.connect(r, "db-01")
	w := e.do("DELETE", "/api/servers/"+itoa(id), `{"confirm_name":"db-01"}`, e.session())
	expect(t, w, 200, "")
	if strings.TrimSpace(w.Body.String()) != `{"cleaned":false,"shared":true}` {
		t.Fatalf("body %s", w.Body)
	}
	for _, c := range otherCmds(r.srv) {
		if strings.Contains(c, "authorized_keys") || c == removeAgent {
			t.Fatalf("cleaned a server another row uses: %q", c)
		}
	}
	if _, err := e.st.GetServer(twin); err != nil {
		t.Fatal(err)
	}
	e.serverAudit(id, "db-01", "서버 삭제 (같은 서버의 다른 등록이 있어 정리 안 함)")
}

func TestServerTest(t *testing.T) {
	checkNoLeaks(t)
	e := newEnv(t, true)
	r := e.withSSH(&sshtest.Server{}, true)
	good, err := e.st.CreateServer(store.Server{Name: "good", Host: r.addr, Port: r.port, User: "root", HostKey: authorizedKey(r.host.PublicKey())})
	if err != nil {
		t.Fatal(err)
	}
	other, err := e.st.CreateServer(store.Server{Name: "moved", Host: r.addr, Port: r.port, User: "root", HostKey: authorizedKey(newSigner(t).PublicKey())})
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		OK    bool
		MS    *int64
		Error string
	}
	c := e.session()
	w := e.do("POST", "/api/servers/"+itoa(good)+"/test", "", c)
	expect(t, w, 200, "")
	if res := decode[result](t, w); !res.OK || res.MS == nil || res.Error != "" {
		t.Fatalf("test %s", w.Body)
	}
	w = e.do("POST", "/api/servers/"+itoa(other)+"/test", "", c)
	expect(t, w, 200, "")
	if res := decode[result](t, w); res.OK || res.Error != "호스트 키가 달라요" {
		t.Fatalf("test %s", w.Body)
	}
	if got := otherCmds(r.srv); !slices.Equal(got, []string{"true"}) {
		t.Fatalf("remote commands %q", got)
	}
}

func TestReinstall(t *testing.T) {
	checkNoLeaks(t)
	e := newEnv(t, true)
	r := e.withSSH(&sshtest.Server{Passwords: map[string]string{"root": sshPassword}}, true)
	var sent []sshx.Auth
	r.inst.Dial = func(ctx context.Context, host string, port int, user string, a sshx.Auth, pinned string) (*sshx.Client, error) {
		sent = append(sent, a)
		return sshx.Dial(ctx, host, port, user, a, pinned)
	}
	id, err := e.st.CreateServer(store.Server{Name: "db-01", Group: "prod", Host: r.addr, Port: r.port, User: "ubuntu", HostKey: authorizedKey(newSigner(t).PublicKey())})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := e.st.GetServer(id)
	c, path := e.session(), "/api/servers/"+itoa(id)+"/reinstall"
	expect(t, e.do("POST", path, `{"user":"Root","password":"x"}`, c), 400, "사용자 형식이 맞지 않아요.")
	expect(t, e.do("POST", path, `{"user":"root"}`, c), 400, "비밀번호나 개인 키를 입력하세요.")
	body := `{"user":"root","password":"` + sshPassword + `"`
	fp := ssh.FingerprintSHA256(r.host.PublicKey())
	for _, accept := range []string{"", `,"accept_host_key":"SHA256:wrong"`} {
		w := e.do("POST", path, body+accept+"}", c)
		expect(t, w, 409, "호스트 키가 달라졌어요. 새 키가 맞는지 확인해 주세요.")
		if got := decode[struct {
			FP string `json:"host_key_fingerprint"`
		}](t, w).FP; got != fp {
			t.Fatalf("fingerprint %q want %q", got, fp)
		}
	}
	for _, a := range sent {
		if a.Password != "" || a.PrivateKey != nil || a.Signer != nil {
			t.Fatalf("credential sent to a changed host key: %+v", a)
		}
	}
	if got := r.srv.Cmds(); len(got) != 0 {
		t.Fatalf("remote commands after 409: %q", got)
	}
	if s, _ := e.st.GetServer(id); s != before || len(e.events("audit")) != 0 {
		t.Fatalf("409 changed the row: %+v", s)
	}
	lines := streamLines(t, e.do("POST", path, body+`,"accept_host_key":"`+fp+`"}`, c))
	if last := lines[len(lines)-1]; !last.Done || last.ServerID != id || last.HostKeyFingerprint != fp || len(lines) != 11 {
		t.Fatalf("lines %+v", lines)
	}
	s, err := e.st.GetServer(id)
	if err != nil || s.HostKey != authorizedKey(r.host.PublicKey()) || s.User != "root" || s.Name != "db-01" || s.Group != "prod" ||
		s.AgentVersion != agentVer || !strings.Contains(s.SysInfoJSON, "Ubuntu 24.04") {
		t.Fatalf("server %+v %v", s, err)
	}
	e.serverAudit(id, "db-01", "서버 재설치")
	lines = streamLines(t, e.do("POST", path, body+"}", c))
	if last := lines[len(lines)-1]; !last.Done || len(lines) != 11 {
		t.Fatalf("reinstall with the saved key: %+v", lines)
	}
	gone, err := e.st.CreateServer(store.Server{Name: "gone", Host: "127.0.0.1", Port: closedPort(t), User: "root", HostKey: s.HostKey})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, e.do("POST", "/api/servers/"+itoa(gone)+"/reinstall", body+"}", c), 502, "연결 안 됨")
}

func TestReinstallAgent(t *testing.T) {
	checkNoLeaks(t)
	e := newEnv(t, true)
	r := e.withSSH(&sshtest.Server{}, true)
	id := e.connect(r, "db-01")
	w := e.do("POST", "/api/servers/"+itoa(id)+"/reinstall-agent", "", e.session())
	expect(t, w, 200, "")
	if res := decode[struct {
		Arch    string
		Version string `json:"agent_version"`
	}](t, w); res.Arch != "amd64" || res.Version != agentVer {
		t.Fatalf("body %s", w.Body)
	}
	got := otherCmds(r.srv)
	if len(got) != 2 || got[0] != "uname -m" || !strings.HasPrefix(got[1], "sh -c 't=$(mktemp /usr/local/bin/.server-hub-agent.") {
		t.Fatalf("remote commands %q", got)
	}
	e.serverAudit(id, "db-01", "에이전트 재설치")
}

func echoShell(ch ssh.Channel) {
	buf := make([]byte, 1024)
	for {
		n, err := ch.Read(buf)
		if bytes.Contains(buf[:n], []byte("exit")) || err != nil {
			return
		}
		ch.Write(buf[:n])
	}
}

func (e *env) dialConsole(r *sshRig, name string) (*websocket.Conn, int64) {
	t := e.t
	id := e.connect(r, name)
	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/servers/"+itoa(id)+"/console", &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": {srv.URL}, "Cookie": {"sh_session=" + e.d.Sessions.New(t0)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.CloseNow() })
	return ws, id
}

func (e *env) consoleAudits(id int64) {
	e.t.Helper()
	eventually(e.t, "console end audit", func() bool { return len(e.events("audit")) == 2 })
	e.serverAudit(id, "db-01", "웹 콘솔 접속")
	e.serverAudit(id, "db-01", "웹 콘솔 종료 (0분)")
}

func TestConsoleSession(t *testing.T) {
	checkNoLeaks(t)
	e := newEnv(t, true)
	r := e.withSSH(&sshtest.Server{Shell: echoShell}, true)
	ws, id := e.dialConsole(r, "db-01")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, f := range []struct {
		typ  websocket.MessageType
		data string
	}{
		{websocket.MessageText, `{"type":"resize","cols":5000,"rows":0}`},
		{websocket.MessageText, `{"type":"resize","cols":100,"rows":30}`},
		{websocket.MessageText, `not json`},
		{websocket.MessageBinary, "hello"},
	} {
		if err := ws.Write(ctx, f.typ, []byte(f.data)); err != nil {
			t.Fatal(err)
		}
	}
	var got []byte
	for len(got) < len("hello") {
		typ, data, err := ws.Read(ctx)
		if err != nil || typ != websocket.MessageBinary {
			t.Fatalf("read %v %q %v", typ, data, err)
		}
		got = append(got, data...)
	}
	if string(got) != "hello" {
		t.Fatalf("echo %q", got)
	}
	want := []sshtest.Window{{Term: "xterm-256color", Cols: 80, Rows: 24}, {Cols: 1000, Rows: 1}, {Cols: 100, Rows: 30}}
	eventually(t, "window changes", func() bool { return slices.Equal(r.srv.Windows(), want) })
	if err := ws.Write(ctx, websocket.MessageBinary, []byte("exit")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ws.Read(ctx); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatalf("after shell exit: %v", err)
	}
	e.consoleAudits(id)
}

func TestPasswordChangeEndsOtherSessions(t *testing.T) {
	checkNoLeaks(t)
	e := newEnv(t, true)
	e.d.SessionCheck = 10 * time.Millisecond
	r := e.withSSH(&sshtest.Server{Shell: echoShell}, true)
	ws, id := e.dialConsole(r, "db-01")
	mine, other := e.session(), e.session()
	expect(t, e.do("PUT", "/api/admin/password", `{"current":"`+testPassword+`","new":"another long password"}`, mine), 204, "")
	expect(t, e.do("GET", "/api/servers", "", mine), 200, "")
	expect(t, e.do("GET", "/api/servers", "", other), 401, "로그인이 필요해요.")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, err := ws.Read(ctx)
	var ce websocket.CloseError
	if !errors.As(err, &ce) || ce.Code != websocket.StatusPolicyViolation || ce.Reason != "로그인이 만료됐어요." {
		t.Fatalf("console after password change: %v", err)
	}
	eventually(t, "console end audit", func() bool { return len(e.events("audit")) == 3 })
	e.serverAudit(id, "db-01", "웹 콘솔 종료 (0분)")
}

func TestConsoleIdleClose(t *testing.T) {
	checkNoLeaks(t)
	e := newEnv(t, true)
	e.d.ConsoleIdle = 50 * time.Millisecond
	r := e.withSSH(&sshtest.Server{Shell: echoShell}, true)
	ws, id := e.dialConsole(r, "db-01")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, err := ws.Read(ctx)
	var ce websocket.CloseError
	if !errors.As(err, &ce) || ce.Code != websocket.StatusNormalClosure || ce.Reason != "30분 동안 입력이 없어 닫았어요." {
		t.Fatalf("idle close: %v", err)
	}
	e.consoleAudits(id)
}
