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
	SudoPassword      string
	HostKey           string
}

type Event struct {
	Step   int    `json:"step"`
	State  string `json:"state"`
	Detail string `json:"detail"`
}

type Result struct {
	HostKey, Fingerprint, Arch, AgentVersion string
	Sys                                      proto.SysInfo
}

type Installer struct {
	HubSigner    ssh.Signer
	HubPubKey    string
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

type privRunner struct {
	c      *sshx.Client
	prefix string
	pwLine []byte
}

func (p privRunner) run(ctx context.Context, script string, stdin []byte) ([]byte, error) {
	if p.pwLine != nil {
		stdin = append(append([]byte(nil), p.pwLine...), stdin...)
	}
	return p.c.Run(ctx, p.prefix+shQuote(script), stdin)
}

func (in *Installer) Install(ctx context.Context, req Request, emit func(Event)) (Result, error) {
	var (
		step               int
		p                  privRunner
		hadAgent, addedKey bool
	)
	hide := func(s string) string { return redact(s, req.Password, req.SudoPassword) }
	begin := func(n int) { step = n; emit(Event{Step: n, State: "run"}) }
	ok := func(d string) { emit(Event{Step: step, State: "ok", Detail: d}) }
	fail := func(d string) (Result, error) {
		cerr := ctx.Err()
		if cerr != nil {
			d = msgCancelled
		}
		if step >= 3 {
			in.rollback(ctx, p, addedKey, !hadAgent)
		}
		emit(Event{Step: step, State: "fail", Detail: d})
		if cerr != nil {
			return Result{}, fmt.Errorf("%s: %w", d, cerr)
		}
		return Result{}, errors.New(d)
	}

	begin(1)
	uc, err := in.Dial(ctx, req.Host, req.Port, req.User, sshx.Auth{Password: req.Password, PrivateKey: req.PrivateKey}, req.HostKey)
	switch {
	case errors.Is(err, sshx.ErrHostKeyMismatch):
		return fail(msgHostKeyDiffs)
	case errors.Is(err, sshx.ErrAuth):
		return fail(msgAuthRefused)
	case err != nil && strings.HasPrefix(err.Error(), "개인 키에 암호"):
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
	f := strings.Fields(string(out))
	if len(f) != 4 {
		return fail("서버 확인 결과를 읽을 수 없어요")
	}
	hadAgent = f[3] == "agent=yes"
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
		p, who = privRunner{c: uc, prefix: sudoNopass}, "sudo 됨"
		if _, err := p.run(ctx, "true", nil); err != nil {
			if !errors.As(err, new(*sshx.RunError)) {
				return fail("서버 확인 실패: " + hide(err.Error()))
			}
			sudoPW := req.Password
			if len(req.PrivateKey) > 0 {
				sudoPW = req.SudoPassword
			}
			if sudoPW == "" {
				return fail(msgNoSudo)
			}
			p = privRunner{c: uc, prefix: sudoPass, pwLine: []byte(sudoPW + "\n")}
			if _, err := p.run(ctx, "true", nil); err != nil {
				return fail(msgNoSudo)
			}
		}
	}
	ok(fmt.Sprintf("%s, %s, systemd 있음, %s", f[0], arch, who))

	begin(3)
	bin, err := in.Agent(arch)
	if err == nil {
		_, err = p.run(ctx, fmt.Sprintf(uploadScript, len(bin)), bin)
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
	keyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	out, err = p.run(keyCtx, addKeyScript, []byte(in.HubPubKey+"\n"))
	cancel()
	addedKey = err == nil && strings.TrimSpace(string(out)) == "added"
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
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
		err = ctx.Err()
	}
	if err != nil {
		return fail("첫 보고를 받지 못했어요: " + hide(err.Error()))
	}
	ok("첫 보고 받음, 비밀번호 버림")
	return Result{HostKey: uc.HostKey, Fingerprint: uc.Fingerprint, Arch: arch, AgentVersion: in.AgentVersion, Sys: sys}, nil
}

func (in *Installer) rollback(ctx context.Context, p privRunner, removeKey, removeAgent bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()

	if removeKey {
		p.run(ctx, removeKeyScript, []byte(in.HubPubKey+"\n"))
	}
	if removeAgent {
		p.run(ctx, removeAgentScript, nil)
	}
}

func firstReport(ctx context.Context, c *sshx.Client) (proto.SysInfo, error) {
	var sys proto.SysInfo
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { c.Close() })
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
	defer stdin.Close()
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
	if _, err := (privRunner{c: root, prefix: asRoot}).run(ctx, fmt.Sprintf(uploadScript, len(bin)), bin); err != nil {
		return "", err
	}
	return arch, nil
}

func (in *Installer) Uninstall(ctx context.Context, root *sshx.Client) error {
	p := privRunner{c: root, prefix: asRoot}
	_, err := p.run(ctx, removeKeyScript, []byte(in.HubPubKey+"\n"))
	if _, err2 := p.run(ctx, removeAgentScript, nil); err == nil {
		err = err2
	}
	return err
}
