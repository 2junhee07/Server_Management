package sshtest

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"io"
	"net"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
)

type Handler func(user, cmd string, stdin io.Reader, stdout, stderr io.Writer) int

type Server struct {
	Passwords  map[string]string
	Keys       map[string][]ssh.PublicKey
	Handle     Handler
	HostSigner ssh.Signer

	KeyboardInteractiveOnly bool

	ExtraHostSigners []ssh.Signer

	Shell func(ch ssh.Channel)

	mu      sync.Mutex
	cmds    []string
	windows []Window
}

type Window struct {
	Term       string
	Cols, Rows int
}

func (s *Server) Windows() []Window {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Window(nil), s.windows...)
}

func (s *Server) addWindow(w Window) {
	s.mu.Lock()
	s.windows = append(s.windows, w)
	s.mu.Unlock()
}

func (s *Server) Cmds() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.cmds...)
}

func (s *Server) passwordOK(user, pw string) bool {
	want, ok := s.Passwords[user]
	return ok && subtle.ConstantTimeCompare([]byte(want), []byte(pw)) == 1
}

func Start(t *testing.T, s *Server) (host string, port int) {
	t.Helper()
	if s.HostSigner == nil {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		if s.HostSigner, err = ssh.NewSignerFromKey(priv); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &ssh.ServerConfig{
		KeyboardInteractiveCallback: func(c ssh.ConnMetadata, ch ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			answers, err := ch(c.User(), "", []string{"Password: "}, []bool{false})
			if err != nil {
				return nil, err
			}
			if len(answers) == 1 && s.passwordOK(c.User(), answers[0]) {
				return nil, nil
			}
			return nil, io.ErrUnexpectedEOF
		},
		PublicKeyCallback: func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			for _, k := range s.Keys[c.User()] {
				if subtle.ConstantTimeCompare(k.Marshal(), key.Marshal()) == 1 {
					return nil, nil
				}
			}
			return nil, io.ErrUnexpectedEOF
		},
	}
	if !s.KeyboardInteractiveOnly {
		cfg.PasswordCallback = func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if s.passwordOK(c.User(), string(pw)) {
				return nil, nil
			}
			return nil, io.ErrUnexpectedEOF
		}
	}
	cfg.AddHostKey(s.HostSigner)
	for _, hs := range s.ExtraHostSigners {
		cfg.AddHostKey(hs)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var cmu sync.Mutex
	conns := map[net.Conn]struct{}{}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			cmu.Lock()
			conns[nc] = struct{}{}
			cmu.Unlock()
			wg.Add(1)
			go func() {
				defer wg.Done()
				s.serve(nc, cfg)
			}()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		cmu.Lock()
		for c := range conns {
			c.Close()
		}
		cmu.Unlock()
		wg.Wait()
	})
	a := ln.Addr().(*net.TCPAddr)
	return "127.0.0.1", a.Port
}

func (s *Server) serve(nc net.Conn, cfg *ssh.ServerConfig) {
	defer nc.Close()
	sc, chans, reqs, err := ssh.NewServerConn(nc, cfg)
	if err != nil {
		return
	}
	defer sc.Close()
	go ssh.DiscardRequests(reqs)
	var wg sync.WaitGroup
	defer wg.Wait()
	for nch := range chans {
		if nch.ChannelType() != "session" {
			nch.Reject(ssh.UnknownChannelType, "session only")
			continue
		}
		ch, creqs, err := nch.Accept()
		if err != nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.session(sc.User(), ch, creqs)
		}()
	}
}

func (s *Server) session(user string, ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer ch.Close()
	for r := range reqs {
		switch {
		case r.Type == "pty-req" && s.Shell != nil:
			var p struct {
				Term             string
				Cols, Rows, W, H uint32
				Modes            string
			}
			ok := ssh.Unmarshal(r.Payload, &p) == nil
			if ok {
				s.addWindow(Window{p.Term, int(p.Cols), int(p.Rows)})
			}
			r.Reply(ok, nil)
			continue
		case r.Type == "shell" && s.Shell != nil:
			r.Reply(true, nil)
			s.shell(ch, reqs)
			return
		case r.Type != "exec":
			r.Reply(false, nil)
			continue
		}
		var p struct{ Cmd string }
		if ssh.Unmarshal(r.Payload, &p) != nil {
			r.Reply(false, nil)
			continue
		}
		s.mu.Lock()
		s.cmds = append(s.cmds, p.Cmd)
		s.mu.Unlock()
		r.Reply(true, nil)
		code := 0
		if s.Handle != nil {
			code = s.Handle(user, p.Cmd, ch, ch, ch.Stderr())
		}
		ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(code)}))
		return
	}
}

func (s *Server) shell(ch ssh.Channel, reqs <-chan *ssh.Request) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Shell(ch)
		ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
		ch.Close()
	}()
	for r := range reqs {
		var p struct{ Cols, Rows, W, H uint32 }
		ok := r.Type == "window-change" && ssh.Unmarshal(r.Payload, &p) == nil
		if ok {
			s.addWindow(Window{Cols: int(p.Cols), Rows: int(p.Rows)})
		}
		r.Reply(ok, nil)
	}
	<-done
}
