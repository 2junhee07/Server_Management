package sshx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

var (
	ErrAuth            = errors.New("ssh 인증 실패")
	ErrHostKeyMismatch = errors.New("호스트 키가 저장된 값과 달라요")
)

type Auth struct {
	Password   string
	PrivateKey []byte
	Signer     ssh.Signer
}

type Client struct {
	*ssh.Client
	HostKey     string
	Fingerprint string
}

type RunError struct {
	Code   int
	Stderr string
}

func (e *RunError) Error() string { return fmt.Sprintf("exit %d: %s", e.Code, e.Stderr) }

type HostKeyMismatchError struct {
	HostKey     string
	Fingerprint string
}

func (e *HostKeyMismatchError) Error() string { return ErrHostKeyMismatch.Error() }

func (e *HostKeyMismatchError) Unwrap() error { return ErrHostKeyMismatch }

func Fingerprint(authorizedKey string) string {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(authorizedKey))
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(k)
}

func methods(a Auth) ([]ssh.AuthMethod, error) {
	var m []ssh.AuthMethod
	var signers []ssh.Signer
	if a.Signer != nil {
		signers = append(signers, a.Signer)
	}
	if len(a.PrivateKey) > 0 {
		s, err := ssh.ParsePrivateKey(a.PrivateKey)
		var pe *ssh.PassphraseMissingError
		if errors.As(err, &pe) {
			return nil, errors.New("개인 키에 암호가 걸려 있어요. 암호 없는 키를 쓰세요.")
		}
		if err != nil {
			return nil, errors.New("개인 키를 읽을 수 없어요")
		}
		signers = append(signers, s)
	}
	if len(signers) > 0 {
		m = append(m, ssh.PublicKeys(signers...))
	}
	if a.Password != "" {
		pw := a.Password
		m = append(m, ssh.Password(pw),
			ssh.KeyboardInteractive(func(_, _ string, qs []string, _ []bool) ([]string, error) {
				ans := make([]string, len(qs))
				for i := range ans {
					ans[i] = pw
				}
				return ans, nil
			}))
	}
	return m, nil
}

func Dial(ctx context.Context, host string, port int, user string, a Auth, pinned string) (*Client, error) {
	am, err := methods(a)
	if err != nil {
		return nil, err
	}
	var hostKey, fp string
	mismatch := false
	cfg := &ssh.ClientConfig{
		User: user,
		Auth: am,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			hostKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
			fp = ssh.FingerprintSHA256(key)
			if pinned != "" && pinned != hostKey {
				mismatch = true
				return ErrHostKeyMismatch
			}
			return nil
		},
	}
	cfg.HostKeyAlgorithms = []string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384,
		ssh.KeyAlgoECDSA521, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	if pinned != "" {
		pk, _, _, _, perr := ssh.ParseAuthorizedKey([]byte(pinned))
		if perr != nil {
			return nil, ErrHostKeyMismatch
		}
		first := []string{pk.Type()}
		if pk.Type() == ssh.KeyAlgoRSA {
			first = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
		}
		rest := slices.DeleteFunc(cfg.HostKeyAlgorithms, func(a string) bool { return slices.Contains(first, a) })
		cfg.HostKeyAlgorithms = append(first, rest...)
	}
	nc, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	nc.SetDeadline(time.Now().Add(10 * time.Second))
	stop := context.AfterFunc(ctx, func() { nc.Close() })
	sc, chans, reqs, err := ssh.NewClientConn(nc, net.JoinHostPort(host, strconv.Itoa(port)), cfg)
	if !stop() && err == nil {
		sc.Close()
		err = ctx.Err()
	}
	if err != nil {
		nc.Close()
		var algErr *ssh.AlgorithmNegotiationError
		switch {
		case mismatch:
			return nil, &HostKeyMismatchError{HostKey: hostKey, Fingerprint: fp}
		case pinned != "" && errors.As(err, &algErr) && algErr.What == "host key":
			return nil, ErrHostKeyMismatch
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case strings.Contains(err.Error(), "unable to authenticate"):
			return nil, fmt.Errorf("%w: %v", ErrAuth, err)
		}
		return nil, err
	}
	nc.SetDeadline(time.Time{})
	return &Client{Client: ssh.NewClient(sc, chans, reqs), HostKey: hostKey, Fingerprint: fp}, nil
}

func (c *Client) Run(ctx context.Context, cmd string, stdin []byte) ([]byte, error) {
	var out, errb bytes.Buffer
	var s *ssh.Session
	var mu sync.Mutex
	done := make(chan error, 1)
	go func() {
		sess, err := c.NewSession()
		if err != nil {
			done <- err
			return
		}
		mu.Lock()
		s = sess
		cancelled := ctx.Err() != nil
		mu.Unlock()
		if cancelled {
			sess.Close()
			done <- ctx.Err()
			return
		}
		sess.Stdout, sess.Stderr = &out, &errb
		if stdin != nil {
			sess.Stdin = bytes.NewReader(stdin)
		}
		done <- sess.Run(cmd)
		sess.Close()
	}()
	select {
	case <-ctx.Done():
		mu.Lock()
		if s != nil {
			s.Close()
		}
		mu.Unlock()
		return nil, ctx.Err()
	case err := <-done:
		var ee *ssh.ExitError
		if errors.As(err, &ee) {
			return nil, &RunError{Code: ee.ExitStatus(), Stderr: strings.TrimSpace(errb.String())}
		}
		if err != nil {
			return nil, err
		}
		return out.Bytes(), nil
	}
}
