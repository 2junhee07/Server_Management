package sshx

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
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

func TestDialPinnedMismatch(t *testing.T) {
	host, port := sshtest.Start(t, &sshtest.Server{Passwords: map[string]string{"root": "pw"}})
	_, err := Dial(context.Background(), host, port, "root", Auth{Password: "pw"}, authorized(newSigner(t)))
	if !errors.Is(err, ErrHostKeyMismatch) {
		t.Fatalf("err = %v", err)
	}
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
	defer close(release) // runs before the server cleanup, so the handler can exit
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
