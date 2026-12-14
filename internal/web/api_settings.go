package web

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"

	"github.com/2junhee07/Server_Management/internal/auth"
	"github.com/2junhee07/Server_Management/internal/notify"
	"github.com/2junhee07/Server_Management/internal/rules"
)

const notifyKey = "notify"

var (
	telegramTokenRe = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)
	telegramChatRe  = regexp.MustCompile(`^(-?[0-9]+|@[A-Za-z0-9_]{5,})$`)
)

type notifyView struct {
	TelegramChat      string `json:"telegram_chat"`
	TelegramTokenSet  bool   `json:"telegram_token_set"`
	DiscordWebhookSet bool   `json:"discord_webhook_set"`
}

type settingsJSON struct {
	Thresholds rules.Thresholds `json:"thresholds"`
	Notify     notifyView       `json:"notify"`
}

type notifyPatch struct {
	TelegramToken  json.RawMessage `json:"telegram_token"`
	TelegramChat   json.RawMessage `json:"telegram_chat"`
	DiscordWebhook json.RawMessage `json:"discord_webhook"`
}

func (h *handler) notifyConfig() (notify.Config, error) {
	var cfg notify.Config
	_, err := h.d.Store.GetSetting(notifyKey, &cfg)
	return cfg, err
}

func (h *handler) writeSettings(w http.ResponseWriter, cfg notify.Config) {
	writeJSON(w, http.StatusOK, settingsJSON{
		Thresholds: h.d.Manager.Thresholds(),
		Notify:     notifyView{cfg.TelegramChat, cfg.TelegramToken != "", cfg.DiscordWebhook != ""},
	})
}

func (h *handler) getSettings(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.notifyConfig()
	if err != nil {
		h.internal(w, err)
		return
	}
	h.writeSettings(w, cfg)
}

func validThresholds(th rules.Thresholds) bool {
	pct := func(v float64) bool { return v >= 1 && v <= 100 }
	return th.OfflineMin >= 1 && th.OfflineMin <= 1440 && pct(th.DiskPct) && pct(th.CPUPct) && pct(th.MemPct)
}

func validWebhook(s string) bool {
	return strings.HasPrefix(s, "https://discord.com/api/webhooks/") || strings.HasPrefix(s, "https://discordapp.com/api/webhooks/")
}

func patchField(raw json.RawMessage, dst *string, valid func(string) bool) bool {
	switch {
	case len(raw) == 0:
		return true
	case string(raw) == "null":
		*dst = ""
		return true
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return false
	}
	if s == "" {
		return true
	}
	if !valid(s) {
		return false
	}
	*dst = s
	return true
}

func (h *handler) putSettings(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.notifyConfig()
	if err != nil {
		h.internal(w, err)
		return
	}
	oldTh := h.d.Manager.Thresholds()
	th := oldTh
	body := struct {
		Thresholds *rules.Thresholds `json:"thresholds"`
		Notify     *notifyPatch      `json:"notify"`
	}{Thresholds: &th}
	if !readJSON(w, r, &body) {
		return
	}
	if th != oldTh && !validThresholds(th) {
		writeErr(w, http.StatusBadRequest, "기준값이 올바르지 않아요.")
		return
	}
	next := cfg
	if p := body.Notify; p != nil {
		switch {
		case !patchField(p.TelegramToken, &next.TelegramToken, telegramTokenRe.MatchString):
			writeErr(w, http.StatusBadRequest, "텔레그램 봇 토큰 형식이 올바르지 않아요.")
			return
		case !patchField(p.TelegramChat, &next.TelegramChat, telegramChatRe.MatchString):
			writeErr(w, http.StatusBadRequest, "텔레그램 채팅 ID 형식이 올바르지 않아요.")
			return
		case !patchField(p.DiscordWebhook, &next.DiscordWebhook, validWebhook):
			writeErr(w, http.StatusBadRequest, "디스코드 웹훅 주소가 올바르지 않아요.")
			return
		}
	}
	var changed []string
	if th != oldTh {
		if err := h.d.Manager.SetThresholds(th); err != nil {
			h.internal(w, err)
			return
		}
		changed = append(changed, "기준값")
	}
	if next != cfg {
		if err := h.d.Store.SetSetting(notifyKey, next); err != nil {
			h.internal(w, err)
			return
		}
		changed = append(changed, "알림")
	}
	if len(changed) > 0 {
		h.audit("admin", "설정 변경: "+strings.Join(changed, ", "))
	}
	h.writeSettings(w, next)
}

func (h *handler) testNotify(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Channel string `json:"channel"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	cfg, err := h.notifyConfig()
	if err != nil {
		h.internal(w, err)
		return
	}
	var one notify.Config
	configured := false
	switch body.Channel {
	case "telegram":
		one = notify.Config{TelegramToken: cfg.TelegramToken, TelegramChat: cfg.TelegramChat}
		configured = cfg.TelegramToken != "" && cfg.TelegramChat != ""
	case "discord":
		one = notify.Config{DiscordWebhook: cfg.DiscordWebhook}
		configured = cfg.DiscordWebhook != ""
	}
	if !configured {
		writeErr(w, http.StatusBadRequest, "설정되지 않은 채널이에요.")
		return
	}
	if errs := h.d.Sender.Send(r.Context(), one, "server-hub 테스트 알림이에요."); len(errs) > 0 {
		writeErr(w, http.StatusBadGateway, errs[0].Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *handler) changePassword(w http.ResponseWriter, r *http.Request) {
	ip, now := clientIP(r), h.d.Now()
	if h.d.Limiter.Locked(ip, now) {
		writeErr(w, http.StatusTooManyRequests, msgLocked)
		return
	}
	var body struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	hash, err := h.passwordHash()
	if err != nil {
		h.internal(w, err)
		return
	}
	if !auth.CheckPassword(hash, body.Current) {
		h.d.Limiter.Fail(ip, now)
		writeErr(w, http.StatusForbidden, "현재 비밀번호가 틀렸어요.")
		return
	}
	next, err := auth.HashPassword(body.New)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.d.Store.SetSetting(passwordKey, next); err != nil {
		h.internal(w, err)
		return
	}
	h.audit("admin", "관리자 비밀번호 변경")
	w.WriteHeader(http.StatusNoContent)
}
