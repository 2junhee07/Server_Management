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
	"os/exec"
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

type call struct {
	user, cmd string
	stdin     []byte
}

// fakeRemote stands in for the server: it answers the fixed scripts and keeps the agent file and
// root's authorized_keys in memory.
type fakeRemote struct {
	sudoN      bool   // `sudo -n` works (NOPASSWD)
	sudoPW     string // password `sudo -S` accepts; "" = user has no sudo
	failUpload bool   // upload echoes its stdin to stderr and exits 1

	mu    sync.Mutex
	agent []byte
	keys  []string
	calls []call
}

func (f *fakeRemote) handle(user, cmd string, stdin io.Reader, stdout, stderr io.Writer) int {
	if cmd == agentPath+" stream" {
		fmt.Fprintln(stdout, `{"type":"sysinfo","sys":{"os":"Ubuntu 24.04","hostname":"web1"}}`)
		fmt.Fprintln(stdout, `{"type":"sample","sample":{"ts":1}}`)
		io.Copy(io.Discard, stdin) // like the agent: stream until the hub closes stdin
		return 0
	}
	raw, _ := io.ReadAll(stdin)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call{user, cmd, raw})

	quoted := map[string]string{}
	for _, s := range []string{"true", uploadScript, addKeyScript, removeKeyScript, removeAgentScript} {
		quoted[shQuote(s)] = s
	}
	in, root, script := raw, user == "root", cmd
	switch {
	case strings.HasPrefix(cmd, asRoot):
		script = quoted[strings.TrimPrefix(cmd, asRoot)]
	case strings.HasPrefix(cmd, sudoNopass):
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
		fmt.Fprintf(stdout, "x86_64\nsystemd=yes\n%s\n", uid)
	case "true":
	case "uname -m":
		fmt.Fprintln(stdout, "x86_64")
	case agentPath + " version":
		if f.agent == nil {
			return 127
		}
		fmt.Fprintln(stdout, testVersion)
	case uploadScript:
		if f.failUpload {
			stderr.Write(raw) // e.g. `sh: 1: <stdin line>: not found`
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
}

// newRig starts a fake server. Root accepts the hub key unless rootRefused.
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
	for _, c := range r.srv.Cmds() {
		if strings.Contains(c, "sudo") {
			t.Fatalf("root install used sudo: %q", c)
		}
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
	if wrapped < 3 { // probe, upload, add key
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
	_, _, calls := f.snapshot()
	for _, c := range calls {
		if strings.HasPrefix(c.cmd, "sudo") && !strings.HasPrefix(c.cmd, "sudo -n sh -c ") {
			t.Fatalf("wrapped cmd = %q", c.cmd)
		}
	}
	for _, s := range []string{uploadScript, addKeyScript} {
		if indexOf(calls, "deploy", sudoNopass+shQuote(s)) < 0 {
			t.Fatalf("no sudo -n call for %q", s)
		}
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
		if strings.Contains(c.cmd, "server-hub-agent") {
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
	agent, keys, calls := f.snapshot()
	rk := indexOf(calls, "ubuntu", sudoPass+shQuote(removeKeyScript))
	ra := indexOf(calls, "ubuntu", sudoPass+shQuote(removeAgentScript))
	if rk < 0 || ra < rk {
		t.Fatalf("rollback order: remove key %d, remove agent %d", rk, ra)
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
