package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/2junhee07/Server_Management/internal/agent"
	"github.com/2junhee07/Server_Management/internal/proto"
	"github.com/2junhee07/Server_Management/internal/sshx"
)

const (
	agentPath        = "/usr/local/bin/server-hub-agent"
	msgBadAction     = "작업 형식이 맞지 않아요."
	msgUnknownDocker = "목록에 없는 컨테이너예요. 새로 고침 후 다시 해 주세요."
)

var (
	dockerWords = map[string]string{"start": "시작", "stop": "중지", "restart": "재시작", "rm": "삭제"}
	powerWords  = map[string]string{"reboot": "재시작", "poweroff": "종료"}
)

func runErrText(err error) string {
	var re *sshx.RunError
	if !errors.As(err, &re) {
		return err.Error()
	}
	s := []rune(strings.TrimSpace(re.Stderr))
	return string(s[:min(len(s), 200)])
}

func (h *handler) forgetContainers(id int64) {
	h.containersMu.Lock()
	delete(h.containers, id)
	h.containersMu.Unlock()
}

func (h *handler) inventory(w http.ResponseWriter, r *http.Request) {
	s, ok := h.serverByID(w, r)
	if !ok {
		return
	}
	c, ok := h.rootClient(w, s.ID)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	out, err := c.Run(ctx, agentPath+" inventory", nil)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "인벤토리 조회 실패: "+runErrText(err))
		return
	}
	var inv proto.Inventory
	if err := json.Unmarshal(out, &inv); err != nil {
		writeErr(w, http.StatusBadGateway, "인벤토리 조회 실패: 응답을 읽을 수 없어요.")
		return
	}
	names := make(map[string]string, len(inv.Containers))
	for _, ct := range inv.Containers {
		names[ct.ID] = ct.Name
	}
	h.containersMu.Lock()
	h.containers[s.ID] = names
	h.containersMu.Unlock()
	writeJSON(w, http.StatusOK, inv)
}

func (h *handler) docker(w http.ResponseWriter, r *http.Request) {
	s, ok := h.serverByID(w, r)
	if !ok {
		return
	}
	var body struct {
		Action string `json:"action"`
		ID     string `json:"id"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	word, ok := dockerWords[body.Action]
	if !ok {
		writeErr(w, http.StatusBadRequest, msgBadAction)
		return
	}
	h.containersMu.Lock()
	name, known := h.containers[s.ID][body.ID]
	h.containersMu.Unlock()
	if !agent.ValidContainerID(body.ID) || !known {
		writeErr(w, http.StatusBadRequest, msgUnknownDocker)
		return
	}
	c, ok := h.rootClient(w, s.ID)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	out, err := c.Run(ctx, agentPath+" docker "+body.Action+" "+body.ID, nil)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "컨테이너 작업 실패: "+runErrText(err))
		return
	}
	var ct proto.Container
	if err := json.Unmarshal(out, &ct); err != nil {
		writeErr(w, http.StatusBadGateway, "컨테이너 작업 실패: 응답을 읽을 수 없어요.")
		return
	}
	h.containersMu.Lock()
	if names := h.containers[s.ID]; names != nil {
		if body.Action == "rm" {
			delete(names, body.ID)
		} else {
			names[body.ID] = ct.Name
			name = ct.Name
		}
	}
	h.containersMu.Unlock()
	h.auditServer(s, name+" 컨테이너 "+word)
	writeJSON(w, http.StatusOK, ct)
}

func wrongName(name string) string {
	return "이름이 달라요. " + name + "을 그대로 입력하세요."
}

func (h *handler) power(w http.ResponseWriter, r *http.Request) {
	s, ok := h.serverByID(w, r)
	if !ok {
		return
	}
	var body struct {
		Action      string `json:"action"`
		ConfirmName string `json:"confirm_name"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	word, ok := powerWords[body.Action]
	if !ok {
		writeErr(w, http.StatusBadRequest, msgBadAction)
		return
	}
	if strings.TrimSpace(body.ConfirmName) != s.Name {
		writeErr(w, http.StatusBadRequest, wrongName(s.Name))
		return
	}
	c, ok := h.rootClient(w, s.ID)
	if !ok {
		return
	}
	poweroff := body.Action == "poweroff"
	if poweroff {
		if err := h.d.Manager.MarkPoweredOff(s.ID); err != nil {
			h.internal(w, err)
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	_, err := c.Run(ctx, "systemctl "+body.Action, nil)
	if errors.As(err, new(*sshx.RunError)) {
		if poweroff {
			h.d.Manager.Reconnect(s)
		}
		writeErr(w, http.StatusBadGateway, word+" 명령 실패: "+runErrText(err))
		return
	}
	h.auditServer(s, word)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
