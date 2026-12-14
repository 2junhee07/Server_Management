package sshx

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/2junhee07/Server_Management/internal/sshtest"
)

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

func authorized(s ssh.Signer) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(s.PublicKey())))
}

func echo(user, cmd string, stdin io.Reader, stdout, stderr io.Writer) int {
	io.Copy(stdout, stdin)
	return 0
}

func TestDialPasswordTOFU(t *testing.T) {
	hs := newSigner(t)
	host, port := sshtest.Start(t, &sshtest.Server{Passwords: map[string]string{"root": "pw"}, HostSigner: hs, Handle: echo})
	c, err := Dial(context.Background(), host, port, "root", Auth{Password: "pw"}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.HostKey != authorized(hs) {
		t.Fatalf("HostKey = %q", c.HostKey)
	}
	if !strings.HasPrefix(c.Fingerprint, "SHA256:") || c.Fingerprint != Fingerprint(c.HostKey) {
		t.Fatalf("Fingerprint = %q", c.Fingerprint)
	}
}

func presented(t *testing.T, err error, hs ssh.Signer) {
	t.Helper()
	var hk *HostKeyMismatchError
	if !errors.Is(err, ErrHostKeyMismatch) || !errors.As(err, &hk) {
		t.Fatalf("err = %v", err)
	}
	if hk.HostKey != authorized(hs) || hk.Fingerprint != ssh.FingerprintSHA256(hs.PublicKey()) {
		t.Fatalf("presented %+v", hk)
	}
}

func TestDialPinnedMismatch(t *testing.T) {
	hs := newSigner(t)
	host, port := sshtest.Start(t, &sshtest.Server{Passwords: map[string]string{"root": "pw"}, HostSigner: hs})
	_, err := Dial(context.Background(), host, port, "root", Auth{Password: "pw"}, authorized(newSigner(t)))
	presented(t, err, hs)
}

func TestDialPinnedMatch(t *testing.T) {
	hs := newSigner(t)
	host, port := sshtest.Start(t, &sshtest.Server{Passwords: map[string]string{"root": "pw"}, HostSigner: hs})
	c, err := Dial(context.Background(), host, port, "root", Auth{Password: "pw"}, authorized(hs))
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
}

func TestDialWrongPassword(t *testing.T) {
	host, port := sshtest.Start(t, &sshtest.Server{Passwords: map[string]string{"root": "pw"}})
	_, err := Dial(context.Background(), host, port, "root", Auth{Password: "bad-secret"}, "")
	if !errors.Is(err, ErrAuth) {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "bad-secret") {
		t.Fatal("error leaks password")
	}
}

func TestDialSigner(t *testing.T) {
	cs := newSigner(t)
	host, port := sshtest.Start(t, &sshtest.Server{Keys: map[string][]ssh.PublicKey{"root": {cs.PublicKey()}}})
	c, err := Dial(context.Background(), host, port, "root", Auth{Signer: cs}, "")
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
}

func TestDialKeyboardInteractive(t *testing.T) {
	host, port := sshtest.Start(t, &sshtest.Server{Passwords: map[string]string{"root": "pw"}, KeyboardInteractiveOnly: true})
	c, err := Dial(context.Background(), host, port, "root", Auth{Password: "pw"}, "")
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
}

func TestRunStdinAndExit(t *testing.T) {
	h := func(user, cmd string, stdin io.Reader, stdout, stderr io.Writer) int {
		if cmd == "fail" {
			io.WriteString(stderr, "nope\n")
			return 3
		}
		io.Copy(stdout, stdin)
		return 0
	}
	srv := &sshtest.Server{Passwords: map[string]string{"root": "pw"}, Handle: h}
	host, port := sshtest.Start(t, srv)
	c, err := Dial(context.Background(), host, port, "root", Auth{Password: "pw"}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	out, err := c.Run(context.Background(), "cat", []byte("hello"))
	if err != nil || string(out) != "hello" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	_, err = c.Run(context.Background(), "fail", nil)
	var re *RunError
	if !errors.As(err, &re) || re.Code != 3 || re.Stderr != "nope" {
		t.Fatalf("err = %v", err)
	}
	if got := srv.Cmds(); len(got) != 2 || got[0] != "cat" || got[1] != "fail" {
		t.Fatalf("Cmds = %v", got)
	}
}

func TestRunContextCancel(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	h := func(user, cmd string, stdin io.Reader, stdout, stderr io.Writer) int {
		<-release
		return 0
	}
	host, port := sshtest.Start(t, &sshtest.Server{Passwords: map[string]string{"root": "pw"}, Handle: h})
	c, err := Dial(context.Background(), host, port, "root", Auth{Password: "pw"}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	done := make(chan error, 1)
	go func() { _, err := c.Run(ctx, "block", []byte("x")); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return")
	}
}

func newECDSASigner(t *testing.T) ssh.Signer {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestDialPinsED25519First(t *testing.T) {
	ed, ec := newSigner(t), newECDSASigner(t)
	host, port := sshtest.Start(t, &sshtest.Server{Passwords: map[string]string{"root": "pw"}, HostSigner: ec, ExtraHostSigners: []ssh.Signer{ed}})
	c, err := Dial(context.Background(), host, port, "root", Auth{Password: "pw"}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.HostKey != authorized(ed) {
		t.Fatalf("pinned %q, want ed25519", c.HostKey)
	}
}

func TestDialPinnedNonPreferredKey(t *testing.T) {
	ed, ec := newSigner(t), newECDSASigner(t)
	host, port := sshtest.Start(t, &sshtest.Server{Passwords: map[string]string{"root": "pw"}, HostSigner: ed, ExtraHostSigners: []ssh.Signer{ec}})
	c, err := Dial(context.Background(), host, port, "root", Auth{Password: "pw"}, authorized(ec))
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
}

func TestDialPrivateKeyBytes(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	blk, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	sp, _ := ssh.NewPublicKey(pub)
	host, port := sshtest.Start(t, &sshtest.Server{Keys: map[string][]ssh.PublicKey{"root": {sp}}})
	c, err := Dial(context.Background(), host, port, "root", Auth{PrivateKey: pem.EncodeToMemory(blk)}, "")
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
}

func TestDialPassphraseKey(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	blk, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = Dial(context.Background(), "127.0.0.1", 1, "root", Auth{PrivateKey: pem.EncodeToMemory(blk)}, "")
	if err == nil || err.Error() != "개인 키에 암호가 걸려 있어요. 암호 없는 키를 쓰세요." {
		t.Fatalf("err = %v", err)
	}
}

func TestDialCtxDuringHandshake(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			defer c.Close()
			io.Copy(io.Discard, c)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = Dial(ctx, "127.0.0.1", ln.Addr().(*net.TCPAddr).Port, "root", Auth{Password: "pw"}, "")
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 2*time.Second {
		t.Fatalf("err=%v after %v", err, time.Since(start))
	}
}

func TestDialPinnedKeyTypeAbsent(t *testing.T) {
	ec := newECDSASigner(t)
	host, port := sshtest.Start(t, &sshtest.Server{Passwords: map[string]string{"root": "pw"}, HostSigner: ec})
	_, err := Dial(context.Background(), host, port, "root", Auth{Password: "pw"}, authorized(newSigner(t)))
	presented(t, err, ec)
}

func TestDialNoAuthChecksPin(t *testing.T) {
	hs := newSigner(t)
	host, port := sshtest.Start(t, &sshtest.Server{Passwords: map[string]string{"root": "pw"}, HostSigner: hs})
	if _, err := Dial(context.Background(), host, port, "root", Auth{}, authorized(hs)); !errors.Is(err, ErrAuth) {
		t.Fatalf("matching pin: err = %v", err)
	}
	_, err := Dial(context.Background(), host, port, "root", Auth{}, authorized(newSigner(t)))
	presented(t, err, hs)
}
