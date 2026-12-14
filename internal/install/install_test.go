package install

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/2junhee07/Server_Management/internal/sshtest"
	"github.com/2junhee07/Server_Management/internal/sshx"
)

const (
	pw          = "s3cret-PW!"
	agentSize   = 1_234_567
	testVersion = "v1.2.3"
)

const (
	litCheck       = `uname -m; command -v systemctl >/dev/null && echo systemd=yes || echo systemd=no; id -u; [ -e /usr/local/bin/server-hub-agent ] && echo agent=yes || echo agent=no`
	litVersion     = `/usr/local/bin/server-hub-agent version`
	litStream      = `/usr/local/bin/server-hub-agent stream`
	litUpload      = `'t=$(mktemp /usr/local/bin/.server-hub-agent.XXXXXX) && cat > "$t" && [ "$(wc -c < "$t")" -eq 1234567 ] && chmod 755 "$t" && mv "$t" /usr/local/bin/server-hub-agent || { rm -f "$t"; exit 1; }'`
	litAddKey      = `'IFS= read -r K && umask 077 && mkdir -p /root/.ssh && touch /root/.ssh/authorized_keys && chmod 700 /root/.ssh && chmod 600 /root/.ssh/authorized_keys && f=/root/.ssh/authorized_keys && (grep -qxF "$K" "$f" || { [ ! -s "$f" ] || [ -z "$(tail -c1 "$f")" ] || echo >> "$f"; printf '\''%s\n'\'' "$K" >> "$f" && echo added; })'`
	litRemoveKey   = `'IFS= read -r K && f=/root/.ssh/authorized_keys && if [ -f "$f" ]; then t=$(mktemp /root/.ssh/.authorized_keys.XXXXXX) && { grep -vxF "$K" "$f" > "$t"; rc=$?; if [ $rc -le 1 ]; then mv -f "$t" "$f"; else rm -f "$t"; false; fi; }; fi'`
	litRemoveAgent = `'rm -f /usr/local/bin/server-hub-agent'`
)

type call struct {
	user, cmd string
	stdin     []byte
}

type fakeRemote struct {
	sudoN       bool
	sudoPW      string
	failUpload  bool
	probeNoExit bool

	mu    sync.Mutex
	agent []byte
	keys  []string
	calls []call
}

func (f *fakeRemote) handle(user, cmd string, stdin io.Reader, stdout, stderr io.Writer) int {
	if cmd == agentPath+" stream" {
		fmt.Fprintln(stdout, `{"type":"sysinfo","sys":{"os":"Ubuntu 24.04","hostname":"web1"}}`)
		fmt.Fprintln(stdout, `{"type":"sample","sample":{"ts":1}}`)
		io.Copy(io.Discard, stdin)
		return 0
	}
	raw, _ := io.ReadAll(stdin)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call{user, cmd, raw})

	upload := fmt.Sprintf(uploadScript, agentSize)
	quoted := map[string]string{}
	for _, s := range []string{"true", upload, addKeyScript, removeKeyScript, removeAgentScript} {
		quoted[shQuote(s)] = s
	}
	in, root, script := raw, user == "root", cmd
	switch {
	case strings.HasPrefix(cmd, asRoot):
		script = quoted[strings.TrimPrefix(cmd, asRoot)]
	case strings.HasPrefix(cmd, sudoNopass):
		if f.probeNoExit {
			stdin.(io.Closer).Close()
			return 0
		}
		if !f.sudoN {
			fmt.Fprintln(stderr, "sudo: a password is required")
			return 1
		}
		script, root = quoted[strings.TrimPrefix(cmd, sudoNopass)], true
	case strings.HasPrefix(cmd, sudoPass):
		line, rest, _ := bytes.Cut(in, []byte("\n"))
		if f.sudoPW == "" || string(line) != f.sudoPW {
			fmt.Fprintln(stderr, "Sorry, try again.")
			return 1
		}
		script, root, in = quoted[strings.TrimPrefix(cmd, sudoPass)], true, rest
	}
	firstLine := func() string { l, _, _ := strings.Cut(string(in), "\n"); return l }

	switch script {
	case checkScript:
		uid := "1000"
		if user == "root" {
			uid = "0"
		}
		agent := "agent=no"
		if f.agent != nil {
			agent = "agent=yes"
		}
		fmt.Fprintf(stdout, "x86_64\nsystemd=yes\n%s\n%s\n", uid, agent)
	case "true":
	case "uname -m":
		fmt.Fprintln(stdout, "x86_64")
	case agentPath + " version":
		if f.agent == nil {
			return 127
		}
		fmt.Fprintln(stdout, testVersion)
	case upload:
		if f.failUpload {
			stderr.Write(raw)
			return 1
		}
		if !root {
			return 1
		}
		f.agent = in
	case addKeyScript:
		if !root {
			return 1
		}
		if k := firstLine(); !slices.Contains(f.keys, k) {
			f.keys = append(f.keys, k)
			fmt.Fprintln(stdout, "added")
		}
	case removeKeyScript:
		if !root {
			return 1
		}
		k := firstLine()
		f.keys = slices.DeleteFunc(f.keys, func(l string) bool { return l == k })
	case removeAgentScript:
		if !root {
			return 1
		}
		f.agent = nil
	default:
		fmt.Fprintln(stderr, "unknown command")
		return 127
	}
	return 0
}

func (f *fakeRemote) snapshot() (agent []byte, keys []string, calls []call) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.agent, slices.Clone(f.keys), slices.Clone(f.calls)
}

func indexOf(calls []call, user, cmd string) int {
	return slices.IndexFunc(calls, func(c call) bool { return c.user == user && c.cmd == cmd })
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

func pemKey(t *testing.T) (ssh.Signer, []byte) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	blk, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s, pem.EncodeToMemory(blk)
}

func authorized(k ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
}

func fakeBin(arch string) []byte {
	b := make([]byte, agentSize)
	copy(b, "ELF "+arch)
	return b
}

type dialRec struct {
	user   string
	auth   sshx.Auth
	pinned string
}

type rig struct {
	f      *fakeRemote
	srv    *sshtest.Server
	in     *Installer
	host   string
	port   int
	dials  []dialRec
	events []Event

	rootDialErr error
}

func newRig(t *testing.T, f *fakeRemote, srv *sshtest.Server, rootRefused bool) *rig {
	t.Helper()
	hub := newSigner(t)
	r := &rig{f: f, srv: srv}
	r.in = &Installer{
		HubSigner:    hub,
		HubPubKey:    authorized(hub.PublicKey()) + " server-hub",
		Agent:        func(arch string) ([]byte, error) { return fakeBin(arch), nil },
		AgentVersion: testVersion,
		Dial: func(ctx context.Context, host string, port int, user string, a sshx.Auth, pinned string) (*sshx.Client, error) {
			r.dials = append(r.dials, dialRec{user, a, pinned})
			if user == "root" && r.rootDialErr != nil {
				return nil, r.rootDialErr
			}
			return sshx.Dial(ctx, host, port, user, a, pinned)
		},
	}
	if srv.Keys == nil {
		srv.Keys = map[string][]ssh.PublicKey{}
	}
	if !rootRefused {
		srv.Keys["root"] = append(srv.Keys["root"], hub.PublicKey())
	}
	srv.Handle = f.handle
	r.host, r.port = sshtest.Start(t, srv)
	return r
}

func (r *rig) install(ctx context.Context, req Request) (Result, error) {
	req.Host, req.Port = r.host, r.port
	return r.in.Install(ctx, req, func(e Event) { r.events = append(r.events, e) })
}

func (r *rig) last() Event { return r.events[len(r.events)-1] }

func TestInstallRootPassword(t *testing.T) {
	hs := newSigner(t)
	f := &fakeRemote{}
	r := newRig(t, f, &sshtest.Server{Passwords: map[string]string{"root": pw}, HostSigner: hs}, false)
	res, err := r.install(context.Background(), Request{Name: "web1", User: "root", Password: pw})
	if err != nil {
		t.Fatal(err)
	}
	fp := ssh.FingerprintSHA256(hs.PublicKey())
	want := []Event{
		{1, "run", ""}, {1, "ok", fmt.Sprintf("root@%s:%d, 호스트 키 %s 저장", r.host, r.port, fp)},
		{2, "run", ""}, {2, "ok", "x86_64, amd64, systemd 있음, root"},
		{3, "run", ""}, {3, "ok", "server-hub-agent v1.2.3 (1.2 MB)"},
		{4, "run", ""}, {4, "ok", "root의 authorized_keys에 hub 공개 키 추가"},
		{5, "run", ""}, {5, "ok", "첫 보고 받음, 비밀번호 버림"},
	}
	if !slices.Equal(r.events, want) {
		t.Fatalf("events:\n got %v\nwant %v", r.events, want)
	}
	if res.Arch != "amd64" || res.AgentVersion != testVersion || res.HostKey != authorized(hs.PublicKey()) ||
		res.Fingerprint != fp || res.Sys.OS != "Ubuntu 24.04" {
		t.Fatalf("result = %+v", res)
	}
	wantCmds := []string{litCheck, "sh -c " + litUpload, litVersion, "sh -c " + litAddKey, litStream}
	if got := r.srv.Cmds(); !slices.Equal(got, wantCmds) {
		t.Fatalf("cmds:\n got %q\nwant %q", got, wantCmds)
	}
	if len(r.dials) != 2 {
		t.Fatalf("dials = %d", len(r.dials))
	}
	d := r.dials[1]
	if d.user != "root" || d.auth.Signer != r.in.HubSigner || d.auth.Password != "" || d.auth.PrivateKey != nil || d.pinned != res.HostKey {
		t.Fatalf("step 5 dial = %+v", d)
	}
	agent, keys, _ := f.snapshot()
	if !bytes.Equal(agent, fakeBin("amd64")) || !slices.Equal(keys, []string{r.in.HubPubKey}) {
		t.Fatalf("remote: agent %d bytes, keys %q", len(agent), keys)
	}
}

func TestInstallSudoUser(t *testing.T) {
	f := &fakeRemote{sudoPW: pw}
	r := newRig(t, f, &sshtest.Server{Passwords: map[string]string{"ubuntu": pw}}, false)
	if _, err := r.install(context.Background(), Request{User: "ubuntu", Password: pw}); err != nil {
		t.Fatal(err)
	}
	if d := r.events[3].Detail; d != "x86_64, amd64, systemd 있음, sudo 됨" {
		t.Fatalf("step 2 detail = %q", d)
	}
	agent, _, calls := f.snapshot()
	wrapped := 0
	for _, c := range calls {
		if !strings.HasPrefix(c.cmd, "sudo") || c.cmd == sudoNopass+shQuote("true") {
			continue
		}
		wrapped++
		if !strings.HasPrefix(c.cmd, "sudo -k -S -p '' sh -c ") {
			t.Fatalf("wrapped cmd = %q", c.cmd)
		}
		if l, _, _ := bytes.Cut(c.stdin, []byte("\n")); string(l) != pw {
			t.Fatalf("stdin first line of %q = %q", c.cmd, l)
		}
	}
	if wrapped < 3 {
		t.Fatalf("wrapped = %d", wrapped)
	}
	if !bytes.Equal(agent, fakeBin("amd64")) {
		t.Fatal("agent file is not the binary")
	}
}

func TestInstallKeyNoSudoPassword(t *testing.T) {
	us, key := pemKey(t)
	f := &fakeRemote{sudoN: true}
	r := newRig(t, f, &sshtest.Server{Keys: map[string][]ssh.PublicKey{"deploy": {us.PublicKey()}}}, false)
	if _, err := r.install(context.Background(), Request{User: "deploy", PrivateKey: key}); err != nil {
		t.Fatal(err)
	}
	wantCmds := []string{litCheck, "sudo -n sh -c 'true'", "sudo -n sh -c " + litUpload, litVersion, "sudo -n sh -c " + litAddKey, litStream}
	if got := r.srv.Cmds(); !slices.Equal(got, wantCmds) {
		t.Fatalf("cmds:\n got %q\nwant %q", got, wantCmds)
	}
}

func TestInstallNopassSudoNoPasswordOnStdin(t *testing.T) {
	f := &fakeRemote{sudoN: true, sudoPW: pw}
	r := newRig(t, f, &sshtest.Server{Passwords: map[string]string{"ubuntu": pw}}, false)
	if _, err := r.install(context.Background(), Request{User: "ubuntu", Password: pw}); err != nil {
		t.Fatal(err)
	}
	agent, _, calls := f.snapshot()
	for _, c := range calls {
		if bytes.Contains(c.stdin, []byte(pw)) {
			t.Fatalf("password on stdin of %q", c.cmd)
		}
	}
	if !bytes.Equal(agent, fakeBin("amd64")) {
		t.Fatal("agent file is not the binary")
	}
}

func TestInstallNoSudo(t *testing.T) {
	f := &fakeRemote{}
	r := newRig(t, f, &sshtest.Server{Passwords: map[string]string{"ubuntu": pw}}, false)
	_, err := r.install(context.Background(), Request{User: "ubuntu", Password: pw})
	const msg = "sudo 권한이 있는 계정을 등록하세요."
	if err == nil || err.Error() != msg {
		t.Fatalf("err = %v", err)
	}
	if e := r.last(); e != (Event{2, "fail", msg}) {
		t.Fatalf("last event = %+v", e)
	}
	_, _, calls := f.snapshot()
	if indexOf(calls, "ubuntu", sudoPass+shQuote("true")) < 0 {
		t.Fatal("sudo -S probe not tried")
	}
	for _, c := range calls {
		if c.cmd != checkScript && strings.Contains(c.cmd, "server-hub-agent") {
			t.Fatalf("step 3 ran: %q", c.cmd)
		}
	}
}

func TestInstallRootLoginRefused(t *testing.T) {
	f := &fakeRemote{sudoPW: pw}
	r := newRig(t, f, &sshtest.Server{Passwords: map[string]string{"ubuntu": pw}}, true)
	_, err := r.install(context.Background(), Request{User: "ubuntu", Password: pw})
	const msg = "root 키 접속이 거부됐어요. /etc/ssh/sshd_config의 PermitRootLogin을 prohibit-password로 바꾸고 sshd를 재시작한 뒤 다시 시도하세요."
	if err == nil || err.Error() != msg {
		t.Fatalf("err = %v", err)
	}
	if e := r.last(); e != (Event{5, "fail", msg}) {
		t.Fatalf("last event = %+v", e)
	}
	sp := "sudo -k -S -p '' sh -c "
	wantCmds := []string{litCheck, "sudo -n sh -c 'true'", sp + "'true'", sp + litUpload, litVersion, sp + litAddKey,
		sp + litRemoveKey, sp + litRemoveAgent}
	if got := r.srv.Cmds(); !slices.Equal(got, wantCmds) {
		t.Fatalf("cmds:\n got %q\nwant %q", got, wantCmds)
	}
	agent, keys, calls := f.snapshot()
	for _, c := range calls[len(calls)-2:] {
		if c.user != "ubuntu" {
			t.Fatalf("rollback ran as %q, want the login user", c.user)
		}
	}
	if agent != nil || len(keys) != 0 {
		t.Fatalf("not rolled back: agent %d bytes, keys %q", len(agent), keys)
	}
}

func TestInstallCancelRollsBack(t *testing.T) {
	f := &fakeRemote{sudoPW: pw}
	r := newRig(t, f, &sshtest.Server{Passwords: map[string]string{"ubuntu": pw}}, false)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := r.in.Install(ctx, Request{Host: r.host, Port: r.port, User: "ubuntu", Password: pw}, func(e Event) {
		r.events = append(r.events, e)
		if e.Step == 4 && e.State == "ok" {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if e := r.last(); e != (Event{5, "fail", "취소됨"}) {
		t.Fatalf("last event = %+v", e)
	}
	agent, keys, calls := f.snapshot()
	if indexOf(calls, "ubuntu", sudoPass+shQuote(removeKeyScript)) < 0 || indexOf(calls, "ubuntu", sudoPass+shQuote(removeAgentScript)) < 0 {
		t.Fatal("rollback scripts not run")
	}
	if agent != nil || len(keys) != 0 {
		t.Fatalf("not rolled back: agent %d bytes, keys %q", len(agent), keys)
	}
}

func TestRollbackKeepsWhatExisted(t *testing.T) {
	cases := []struct {
		name     string
		f        *fakeRemote
		refused  bool
		cancelAt int
		step     int
	}{
		{"upload fails", &fakeRemote{sudoPW: pw, failUpload: true}, false, 0, 3},
		{"cancelled", &fakeRemote{sudoPW: pw}, false, 4, 5},
		{"root refused", &fakeRemote{sudoPW: pw}, true, 0, 5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, tc.f, &sshtest.Server{Passwords: map[string]string{"ubuntu": pw}}, tc.refused)
			tc.f.agent = []byte("running agent")
			tc.f.keys = []string{"ssh-ed25519 AAAAadmin admin", r.in.HubPubKey}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			_, err := r.in.Install(ctx, Request{Host: r.host, Port: r.port, User: "ubuntu", Password: pw}, func(e Event) {
				r.events = append(r.events, e)
				if e.Step == tc.cancelAt && e.State == "ok" {
					cancel()
				}
			})
			if e := r.last(); err == nil || e.Step != tc.step || e.State != "fail" {
				t.Fatalf("err = %v, last event = %+v", err, e)
			}
			agent, keys, calls := tc.f.snapshot()
			for _, c := range calls {
				if strings.HasSuffix(c.cmd, shQuote(removeKeyScript)) || strings.HasSuffix(c.cmd, shQuote(removeAgentScript)) {
					t.Fatalf("rollback ran %q", c.cmd)
				}
			}
			if agent == nil || !slices.Equal(keys, []string{"ssh-ed25519 AAAAadmin admin", r.in.HubPubKey}) {
				t.Fatalf("existing install damaged: agent %d bytes, keys %q", len(agent), keys)
			}
		})
	}
}

func TestInstallPinnedHostKey(t *testing.T) {
	hs := newSigner(t)
	f := &fakeRemote{}
	r := newRig(t, f, &sshtest.Server{Passwords: map[string]string{"root": pw}, HostSigner: hs}, false)
	_, err := r.install(context.Background(), Request{User: "root", Password: pw, HostKey: authorized(newSigner(t).PublicKey())})
	const msg = "호스트 키가 달라요. 중간에서 다른 서버가 응답했을 수 있어요."
	if err == nil || err.Error() != msg {
		t.Fatalf("err = %v", err)
	}
	if e := r.last(); e != (Event{1, "fail", msg}) {
		t.Fatalf("last event = %+v", e)
	}
	if got := r.srv.Cmds(); len(got) != 0 {
		t.Fatalf("cmds after mismatch: %q", got)
	}
	if _, err := r.install(context.Background(), Request{User: "root", Password: pw, HostKey: authorized(hs.PublicKey())}); err != nil {
		t.Fatal(err)
	}
	if d := r.dials[1]; d.pinned != authorized(hs.PublicKey()) {
		t.Fatalf("step 1 dial = %+v", d)
	}
}

func TestAddKeyIdempotent(t *testing.T) {
	f := &fakeRemote{}
	r := newRig(t, f, &sshtest.Server{Passwords: map[string]string{"root": pw}}, false)
	for range 2 {
		if _, err := r.install(context.Background(), Request{User: "root", Password: pw}); err != nil {
			t.Fatal(err)
		}
	}
	if _, keys, _ := f.snapshot(); !slices.Equal(keys, []string{r.in.HubPubKey}) {
		t.Fatalf("keys = %q", keys)
	}
}

func TestInstallNeverLogsSecret(t *testing.T) {
	const sudoPW = "sudo-S3CRET"
	us, key := pemKey(t)
	keyLine := strings.Split(string(key), "\n")[1]
	cases := []struct {
		name    string
		f       *fakeRemote
		srv     *sshtest.Server
		refused bool
		req     Request
		wantErr bool
	}{
		{"success", &fakeRemote{sudoPW: pw}, &sshtest.Server{Passwords: map[string]string{"ubuntu": pw}}, false,
			Request{User: "ubuntu", Password: pw}, false},
		{"wrong password", &fakeRemote{}, &sshtest.Server{Passwords: map[string]string{"ubuntu": "other"}}, false,
			Request{User: "ubuntu", Password: pw}, true},
		{"upload echoes stdin", &fakeRemote{sudoPW: pw, failUpload: true}, &sshtest.Server{Passwords: map[string]string{"ubuntu": pw}}, false,
			Request{User: "ubuntu", Password: pw}, true},
		{"key root refused", &fakeRemote{sudoPW: sudoPW}, &sshtest.Server{Keys: map[string][]ssh.PublicKey{"deploy": {us.PublicKey()}}}, true,
			Request{User: "deploy", PrivateKey: key, SudoPassword: sudoPW}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, tc.f, tc.srv, tc.refused)
			_, err := r.install(context.Background(), tc.req)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v", err)
			}
			texts := []string{}
			for _, e := range r.events {
				texts = append(texts, e.Detail)
			}
			if err != nil {
				texts = append(texts, err.Error())
			}
			for _, s := range texts {
				for _, secret := range []string{pw, sudoPW, string(key), keyLine} {
					if strings.Contains(s, secret) {
						t.Fatalf("secret in %q", s)
					}
				}
			}
			if tc.f.failUpload && !strings.Contains(err.Error(), "***") {
				t.Fatalf("echoed password not redacted: %q", err)
			}
		})
	}
}

func TestUploadAgentAndUninstall(t *testing.T) {
	f := &fakeRemote{keys: []string{"ssh-ed25519 AAAAother admin"}}
	r := newRig(t, f, &sshtest.Server{}, false)
	f.keys = append(f.keys, r.in.HubPubKey)
	rc, err := sshx.Dial(context.Background(), r.host, r.port, "root", sshx.Auth{Signer: r.in.HubSigner}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	arch, err := r.in.UploadAgent(context.Background(), rc)
	if err != nil || arch != "amd64" {
		t.Fatalf("UploadAgent = %q, %v", arch, err)
	}
	if agent, _, _ := f.snapshot(); !bytes.Equal(agent, fakeBin("amd64")) {
		t.Fatal("agent not uploaded")
	}
	if err := r.in.Uninstall(context.Background(), rc); err != nil {
		t.Fatal(err)
	}
	if agent, keys, _ := f.snapshot(); agent != nil || !slices.Equal(keys, []string{"ssh-ed25519 AAAAother admin"}) {
		t.Fatalf("after uninstall: agent %d bytes, keys %q", len(agent), keys)
	}
}

func TestShQuoteRoundTrip(t *testing.T) {
	for _, s := range []string{checkScript, uploadScript, addKeyScript, removeKeyScript, removeAgentScript, "it's"} {
		out, err := exec.Command("/bin/sh", "-c", "printf %s "+shQuote(s)).Output()
		if err != nil || string(out) != s {
			t.Fatalf("round trip of %q = %q, %v", s, out, err)
		}
	}
}

func TestInstallSudoProbeNoExit(t *testing.T) {
	f := &fakeRemote{sudoPW: pw, probeNoExit: true}
	r := newRig(t, f, &sshtest.Server{Passwords: map[string]string{"ubuntu": pw}}, false)
	_, err := r.install(context.Background(), Request{User: "ubuntu", Password: pw})
	if err == nil || !strings.HasPrefix(err.Error(), "서버 확인 실패: ") {
		t.Fatalf("err = %v", err)
	}
	if e := r.last(); e.Step != 2 || e.State != "fail" || e.Detail != err.Error() {
		t.Fatalf("last event = %+v", e)
	}
	_, _, calls := f.snapshot()
	for _, c := range calls {
		if bytes.Contains(c.stdin, []byte(pw)) {
			t.Fatalf("password on stdin of %q", c.cmd)
		}
	}
}

func TestInstallHostKeyChanged(t *testing.T) {
	f := &fakeRemote{sudoPW: pw}
	r := newRig(t, f, &sshtest.Server{Passwords: map[string]string{"ubuntu": pw}}, false)
	r.rootDialErr = sshx.ErrHostKeyMismatch
	_, err := r.install(context.Background(), Request{User: "ubuntu", Password: pw})
	const msg = "호스트 키가 달라요. 중간에서 다른 서버가 응답했을 수 있어요."
	if err == nil || err.Error() != msg {
		t.Fatalf("err = %v", err)
	}
	if e := r.last(); e != (Event{5, "fail", msg}) {
		t.Fatalf("last event = %+v", e)
	}
	if agent, keys, _ := f.snapshot(); agent != nil || len(keys) != 0 {
		t.Fatalf("not rolled back: agent %d bytes, keys %q", len(agent), keys)
	}
}

func TestScriptsRealShell(t *testing.T) {
	dir := t.TempDir()
	sshDir, binDir, fakeBinDir := filepath.Join(dir, "ssh"), filepath.Join(dir, "bin"), filepath.Join(dir, "fakebin")
	for _, d := range []string{binDir, fakeBinDir} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join(fakeBinDir, "grep"), []byte("#!/bin/sh\nexit 2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	keysFile := filepath.Join(sshDir, "authorized_keys")
	sh := func(script, stdin string, env ...string) (string, error) {
		script = strings.ReplaceAll(script, "/root/.ssh", sshDir)
		script = strings.ReplaceAll(script, "/usr/local/bin", binDir)
		cmd := exec.Command("/bin/sh", "-c", script)
		cmd.Stdin = strings.NewReader(stdin)
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.Output()
		return string(out), err
	}
	agentLine := func() string {
		out, err := sh(checkScript, "")
		if err != nil {
			t.Fatal("check:", err)
		}
		f := strings.Fields(out)
		return f[len(f)-1]
	}
	read := func() string {
		b, err := os.ReadFile(keysFile)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	write := func(s string) {
		if err := os.WriteFile(keysFile, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	noTemp := func(when string) {
		if m, _ := filepath.Glob(filepath.Join(sshDir, ".authorized_keys.*")); len(m) != 0 {
			t.Fatalf("%s left temp files %v", when, m)
		}
	}
	const hub, admin, other = "ssh-ed25519 AAAAhub server-hub", "ssh-ed25519 AAAAadmin admin@laptop", "ssh-rsa AAAAother x"

	for i, want := range []string{"added\n", ""} {
		out, err := sh(addKeyScript, hub+"\n")
		if err != nil || out != want {
			t.Fatalf("add %d: %q, %v", i, out, err)
		}
	}
	if got := read(); got != hub+"\n" {
		t.Fatalf("two adds: %q", got)
	}

	write(admin)
	if _, err := sh(addKeyScript, hub+"\n"); err != nil {
		t.Fatal("add:", err)
	}
	if got := read(); got != admin+"\n"+hub+"\n" {
		t.Fatalf("add after unterminated line: %q", got)
	}

	write(admin + "\n" + hub + "\n" + other + "\n")
	if _, err := sh(removeKeyScript, hub+"\n"); err != nil {
		t.Fatal("remove:", err)
	}
	if got := read(); got != admin+"\n"+other+"\n" {
		t.Fatalf("remove: %q", got)
	}
	noTemp("remove")

	write(admin + "\n" + hub + "\n")
	if _, err := sh(removeKeyScript, hub+"\n", "PATH="+fakeBinDir+":"+os.Getenv("PATH")); err == nil {
		t.Fatal("remove with failing grep: want non-zero exit")
	}
	if got := read(); got != admin+"\n"+hub+"\n" {
		t.Fatalf("remove with failing grep changed the file: %q", got)
	}
	noTemp("remove with failing grep")

	if err := os.Remove(keysFile); err != nil {
		t.Fatal(err)
	}
	if _, err := sh(removeKeyScript, hub+"\n"); err != nil {
		t.Fatal("remove on missing file:", err)
	}

	if got := agentLine(); got != "agent=no" {
		t.Fatalf("check before upload: %q", got)
	}
	if _, err := sh(fmt.Sprintf(uploadScript, 5), "1234"); err == nil {
		t.Fatal("upload with wrong size: want non-zero exit")
	}
	if ents, _ := os.ReadDir(binDir); len(ents) != 0 {
		t.Fatalf("upload with wrong size left %v", ents)
	}
	if _, err := sh(fmt.Sprintf(uploadScript, 4), "1234"); err != nil {
		t.Fatal("upload:", err)
	}
	if got := agentLine(); got != "agent=yes" {
		t.Fatalf("check after upload: %q", got)
	}
	ents, _ := os.ReadDir(binDir)
	b, _ := os.ReadFile(filepath.Join(binDir, "server-hub-agent"))
	if fi, err := os.Stat(filepath.Join(binDir, "server-hub-agent")); err != nil || fi.Mode().Perm() != 0o755 || string(b) != "1234" || len(ents) != 1 {
		t.Fatalf("upload: %v %q %v", fi, b, ents)
	}
}
