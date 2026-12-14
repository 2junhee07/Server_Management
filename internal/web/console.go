package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"

	"github.com/2junhee07/Server_Management/internal/auth"
	"github.com/2junhee07/Server_Management/internal/sshx"
)

const (
	msgConsoleIdle = "30분 동안 입력이 없어 닫았어요."
	msgSessionGone = "로그인이 만료됐어요."
)

type binaryFrames struct{ ws *websocket.Conn }

func (b binaryFrames) Write(p []byte) (int, error) {
	if err := b.ws.Write(context.Background(), websocket.MessageBinary, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func openShell(c *sshx.Client, out io.Writer) (*ssh.Session, io.WriteCloser, error) {
	sess, err := c.NewSession()
	if err != nil {
		return nil, nil, err
	}
	sess.Stdout, sess.Stderr = out, out
	stdin, err := sess.StdinPipe()
	if err == nil {
		err = sess.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 14400, ssh.TTY_OP_OSPEED: 14400})
	}
	if err == nil {
		err = sess.Shell()
	}
	if err != nil {
		sess.Close()
		return nil, nil, err
	}
	return sess, stdin, nil
}

func consoleInput(ws *websocket.Conn, sess *ssh.Session, stdin io.Writer, touch func()) {
	for {
		typ, data, err := ws.Read(context.Background())
		if err != nil {
			return
		}
		touch()
		if typ == websocket.MessageBinary {
			if _, err := stdin.Write(data); err != nil {
				return
			}
			continue
		}
		var m struct {
			Type       string `json:"type"`
			Cols, Rows int
		}
		if json.Unmarshal(data, &m) == nil && m.Type == "resize" {
			sess.WindowChange(min(max(m.Rows, 1), 1000), min(max(m.Cols, 1), 1000))
		}
	}
}

func (h *handler) console(w http.ResponseWriter, r *http.Request) {
	if !auth.SameOrigin(r) {
		writeErr(w, http.StatusForbidden, msgBadOrigin)
		return
	}
	s, ok := h.serverByID(w, r)
	if !ok {
		return
	}
	c, ok := h.rootClient(w, s.ID)
	if !ok {
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(64 << 10)
	sess, stdin, err := openShell(c, binaryFrames{ws})
	if err != nil {
		log.Printf("web: server %d: open console: %v", s.ID, err)
		ws.Close(websocket.StatusInternalError, "콘솔을 열지 못했어요.")
		return
	}
	start := h.d.Now()
	h.auditServer(s, "웹 콘솔 접속")

	idle, idleOver := context.WithCancel(context.Background())
	defer idleOver()
	timer := time.AfterFunc(h.d.ConsoleIdle, idleOver)
	defer timer.Stop()
	shellDone, inputDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(shellDone)
		sess.Wait()
	}()
	go func() {
		defer close(inputDone)
		consoleInput(ws, sess, stdin, func() { timer.Reset(h.d.ConsoleIdle) })
	}()

	check := time.NewTicker(h.d.SessionCheck)
	defer check.Stop()
	code, reason := websocket.StatusNormalClosure, ""
wait:
	for {
		select {
		case <-inputDone:
			break wait
		case <-shellDone:
			break wait
		case <-idle.Done():
			reason = msgConsoleIdle
			break wait
		case <-check.C:
			if !h.loggedIn(r) {
				code, reason = websocket.StatusPolicyViolation, msgSessionGone
				break wait
			}
		}
	}
	ws.Close(code, reason)
	sess.Close()
	<-inputDone
	<-shellDone
	minutes := int(math.Round(h.d.Now().Sub(start).Minutes()))
	h.auditServer(s, fmt.Sprintf("웹 콘솔 종료 (%d분)", minutes))
}
