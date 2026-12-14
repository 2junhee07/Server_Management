// Package install registers a server: SSH in with the admin's credentials, upload the agent,
// add the hub key to root's authorized_keys and confirm root key login. The password lives
// only in memory for the length of Install.
package install

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/2junhee07/Server_Management/internal/agentbin"
	"github.com/2junhee07/Server_Management/internal/proto"
	"github.com/2junhee07/Server_Management/internal/sshx"
)

type Request struct {
	Name, Group, Host string
	Port              int
	User, Password    string
	PrivateKey        []byte
	SudoPassword      string // key auth only; password auth uses Password
}

// Event steps: 1 "SSH 접속", 2 "서버 확인", 3 "에이전트 설치", 4 "hub 키 등록", 5 "root로 키 접속".
type Event struct {
	Step   int    `json:"step"`
	State  string `json:"state"` // "run" | "ok" | "fail"
	Detail string `json:"detail"`
}

type Result struct {
	HostKey, Fingerprint, Arch, AgentVersion string
	Sys                                      proto.SysInfo
}

type Installer struct {
	HubSigner    ssh.Signer
	HubPubKey    string // "ssh-ed25519 AAAA... server-hub"
	Agent        func(arch string) ([]byte, error)
	AgentVersion string
	Dial         func(ctx context.Context, host string, port int, user string, a sshx.Auth, pinned string) (*sshx.Client, error)
}

const (
	msgAuthRefused  = "비밀번호 로그인이 거부됐어요. 이 계정에 비밀번호 로그인이 허용돼 있는지 확인하세요 (root는 Debian 기본값에서 막혀 있어요)."
	msgNoSudo       = "sudo 권한이 있는 계정을 등록하세요."
	msgNoSystemd    = "systemd가 없는 서버는 지원하지 않아요."
	msgRootRefused  = "root 키 접속이 거부됐어요. /etc/ssh/sshd_config의 PermitRootLogin을 prohibit-password로 바꾸고 sshd를 재시작한 뒤 다시 시도하세요."
	msgHostKeyDiffs = "호스트 키가 달라요. 중간에서 다른 서버가 응답했을 수 있어요."
	msgCancelled    = "취소됨"
)

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// redact hides secrets in remote output (stderr may echo stdin) and caps it at 200 chars.
func redact(s string, secrets ...string) string {
	for _, x := range secrets {
		if x != "" {
			s = strings.ReplaceAll(s, x, "***")
		}
	}
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200])
	}
	return s
}

// privRunner runs a fixed script as root: directly, via NOPASSWD sudo, or via sudo with the
// password as the first stdin line.
type privRunner struct {
	c      *sshx.Client
	prefix string // asRoot, sudoNopass or sudoPass
	pwLine []byte // "password\n", sudoPass only
}

func (p privRunner) run(ctx context.Context, script string, stdin []byte) error {
	if p.pwLine != nil {
		stdin = append(append([]byte(nil), p.pwLine...), stdin...)
	}
	_, err := p.c.Run(ctx, p.prefix+shQuote(script), stdin)
	return err
}

// Install runs the 5 steps, emitting run then ok|fail for each. On a failure (or cancel) after
// step 3 began it removes what it put on the server.
func (in *Installer) Install(ctx context.Context, req Request, emit func(Event)) (Result, error) {
	var (
		step int
		p    privRunner
	)
	hide := func(s string) string { return redact(s, req.Password, req.SudoPassword) }
	begin := func(n int) { step = n; emit(Event{Step: n, State: "run"}) }
	ok := func(d string) { emit(Event{Step: step, State: "ok", Detail: d}) }
	fail := func(d string) (Result, error) {
		cerr := ctx.Err()
		if cerr != nil {
			d = msgCancelled
		}
		if step >= 3 { // before emit: a blocked emit can't skip it, a retry can't race it
			in.rollback(ctx, p, step >= 4)
		}
		emit(Event{Step: step, State: "fail", Detail: d})
		if cerr != nil {
			return Result{}, fmt.Errorf("%s: %w", d, cerr)
		}
		return Result{}, errors.New(d)
	}

	begin(1)
	uc, err := in.Dial(ctx, req.Host, req.Port, req.User, sshx.Auth{Password: req.Password, PrivateKey: req.PrivateKey}, "")
	switch {
	case errors.Is(err, sshx.ErrAuth):
		return fail(msgAuthRefused)
	case err != nil && strings.HasPrefix(err.Error(), "개인 키에 암호"): // sshx passphrase-key error, shown as is
		return fail(err.Error())
	case err != nil:
		return fail("SSH 접속 실패: " + hide(err.Error()))
	}
	defer uc.Close()
	ok(fmt.Sprintf("%s@%s:%d, 호스트 키 %s 저장", req.User, req.Host, req.Port, uc.Fingerprint))

	begin(2)
	out, err := uc.Run(ctx, checkScript, nil)
	if err != nil {
		return fail("서버 확인 실패: " + hide(err.Error()))
	}
	f := strings.Fields(string(out)) // uname -m, systemd=yes|no, id -u
	if len(f) != 3 {
		return fail("서버 확인 결과를 읽을 수 없어요")
	}
	if f[1] != "systemd=yes" {
		return fail(msgNoSystemd)
	}
	arch, err := agentbin.ArchFromUname(f[0])
	if err != nil {
		return fail(err.Error())
	}
	who := "root"
	p = privRunner{c: uc, prefix: asRoot}
	if f[2] != "0" {
		// NOPASSWD first: `sudo -S` that never prompts would hand the password line to the script's stdin.
		// Only a real non-zero exit means "sudo wants a password"; anything else is not a reason to send it.
		p, who = privRunner{c: uc, prefix: sudoNopass}, "sudo 됨"
		if err := p.run(ctx, "true", nil); err != nil {
			if !errors.As(err, new(*sshx.RunError)) {
				return fail("서버 확인 실패: " + hide(err.Error()))
			}
			sudoPW := req.Password
			if len(req.PrivateKey) > 0 {
				sudoPW = req.SudoPassword
			}
			p = privRunner{c: uc, prefix: sudoPass, pwLine: []byte(sudoPW + "\n")}
			if sudoPW == "" || p.run(ctx, "true", nil) != nil {
				return fail(msgNoSudo)
			}
		}
	}
	ok(fmt.Sprintf("%s, %s, systemd 있음, %s", f[0], arch, who))

	begin(3)
	bin, err := in.Agent(arch)
	if err == nil {
		err = p.run(ctx, fmt.Sprintf(uploadScript, len(bin)), bin)
	}
	if err == nil {
		out, err = uc.Run(ctx, agentPath+" version", nil)
	}
	if err != nil {
		return fail("에이전트 설치 실패: " + hide(err.Error()))
	}
	if got := strings.TrimSpace(string(out)); got != in.AgentVersion {
		return fail("에이전트 버전이 달라요: " + hide(got))
	}
	ok(fmt.Sprintf("server-hub-agent %s (%.1f MB)", in.AgentVersion, float64(len(bin))/1e6))

	begin(4)
	if err := p.run(ctx, addKeyScript, []byte(in.HubPubKey+"\n")); err != nil {
		return fail("hub 키 등록 실패: " + hide(err.Error()))
	}
	ok("root의 authorized_keys에 hub 공개 키 추가")

	begin(5)
	rc, err := in.Dial(ctx, req.Host, req.Port, "root", sshx.Auth{Signer: in.HubSigner}, uc.HostKey)
	switch {
	case errors.Is(err, sshx.ErrAuth):
		return fail(msgRootRefused)
	case errors.Is(err, sshx.ErrHostKeyMismatch):
		return fail(msgHostKeyDiffs)
	case err != nil:
		return fail("root 접속 실패: " + hide(err.Error()))
	}
	sys, err := firstReport(ctx, rc)
	rc.Close()
	if err == nil {
		err = ctx.Err() // cancelled after the read: still fail and roll back
	}
	if err != nil {
		return fail("첫 보고를 받지 못했어요: " + hide(err.Error()))
	}
	ok("첫 보고 받음, 비밀번호 버림")
	return Result{HostKey: uc.HostKey, Fingerprint: uc.Fingerprint, Arch: arch, AgentVersion: in.AgentVersion, Sys: sys}, nil
}

// rollback removes the hub key line (if step 4 began) and then the agent, over the login
// user's connection. It runs even when ctx is already cancelled.
func (in *Installer) rollback(ctx context.Context, p privRunner, removeKey bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	// ponytail: rollback errors are ignored; a failed cleanup leaves the agent or key line on the server until removed by hand.
	if removeKey {
		p.run(ctx, removeKeyScript, []byte(in.HubPubKey+"\n"))
	}
	p.run(ctx, removeAgentScript, nil)
}

// firstReport runs `server-hub-agent stream` as root and waits up to 10s for the first sample line.
func firstReport(ctx context.Context, c *sshx.Client) (proto.SysInfo, error) {
	var sys proto.SysInfo
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { c.Close() }) // unblocks NewSession and reads on a hung server
	defer stop()
	s, err := c.NewSession()
	if err != nil {
		return sys, err
	}
	defer s.Close()
	stdin, err := s.StdinPipe()
	if err != nil {
		return sys, err
	}
	defer stdin.Close() // the agent streams until stdin closes
	stdout, err := s.StdoutPipe()
	if err != nil {
		return sys, err
	}
	if err := s.Start(agentPath + " stream"); err != nil {
		return sys, err
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var l proto.Line
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		if l.Type == "sysinfo" && l.Sys != nil {
			sys = *l.Sys
		}
		if l.Type == "sample" {
			return sys, nil
		}
	}
	if ctx.Err() != nil {
		return sys, ctx.Err()
	}
	if err := sc.Err(); err != nil {
		return sys, err
	}
	return sys, errors.New("에이전트가 보고 없이 끝났어요")
}

// UploadAgent checks `uname -m` over the root connection and uploads the matching agent.
func (in *Installer) UploadAgent(ctx context.Context, root *sshx.Client) (string, error) {
	out, err := root.Run(ctx, "uname -m", nil)
	if err != nil {
		return "", err
	}
	arch, err := agentbin.ArchFromUname(strings.TrimSpace(string(out)))
	if err != nil {
		return "", err
	}
	bin, err := in.Agent(arch)
	if err != nil {
		return "", err
	}
	if err := (privRunner{c: root, prefix: asRoot}).run(ctx, fmt.Sprintf(uploadScript, len(bin)), bin); err != nil {
		return "", err
	}
	return arch, nil
}

// Uninstall removes the hub key line and the agent over the root connection.
func (in *Installer) Uninstall(ctx context.Context, root *sshx.Client) error {
	p := privRunner{c: root, prefix: asRoot}
	err := p.run(ctx, removeKeyScript, []byte(in.HubPubKey+"\n"))
	if err2 := p.run(ctx, removeAgentScript, nil); err == nil {
		err = err2
	}
	return err
}
