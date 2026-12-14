// Package notify sends alert text to Telegram and Discord.
// Errors never contain the bot token or webhook URL (both are secrets).
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/2junhee07/Server_Management/internal/rules"
)

type Config struct{ TelegramToken, TelegramChat, DiscordWebhook string }

type Sender struct {
	HTTP         *http.Client
	TelegramBase string // empty = https://api.telegram.org
}

// Send posts text to each configured channel; returns errors in order telegram, discord.
func (s Sender) Send(ctx context.Context, cfg Config, text string) []error {
	var errs []error
	if cfg.TelegramToken != "" && cfg.TelegramChat != "" {
		base := s.TelegramBase
		if base == "" {
			base = "https://api.telegram.org"
		}
		form := url.Values{"chat_id": {cfg.TelegramChat}, "text": {text}}
		if err := s.post(ctx, base+"/bot"+cfg.TelegramToken+"/sendMessage",
			"application/x-www-form-urlencoded", strings.NewReader(form.Encode())); err != nil {
			errs = append(errs, fmt.Errorf("텔레그램 전송 실패: %w", err))
		}
	}
	if cfg.DiscordWebhook != "" {
		body, _ := json.Marshal(map[string]string{"content": text})
		if err := s.post(ctx, cfg.DiscordWebhook, "application/json", bytes.NewReader(body)); err != nil {
			errs = append(errs, fmt.Errorf("디스코드 전송 실패: %w", err))
		}
	}
	return errs
}

// post returns an error that never includes the URL.
func (s Sender) post(ctx context.Context, u, ctype string, body io.Reader) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, body)
	if err != nil {
		return unwrapURL(err)
	}
	req.Header.Set("Content-Type", ctype)
	c := s.HTTP
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return unwrapURL(err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return errors.New("HTTP " + resp.Status)
	}
	return nil
}

func unwrapURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func Message(name string, c rules.Cond, entered bool, value float64, th rules.Thresholds) string {
	p := "[server-hub] " + name
	v := int(math.Round(value))
	if c == rules.CondOffline {
		if entered {
			return fmt.Sprintf("%s 응답 없음 (%d분째)", p, th.OfflineMin)
		}
		return p + " 다시 연결됨"
	}
	label, limit := "", 0.0
	switch c {
	case rules.CondDisk:
		label, limit = "디스크", th.DiskPct
	case rules.CondCPU:
		label, limit = "CPU", th.CPUPct
	case rules.CondMem:
		label, limit = "메모리", th.MemPct
	}
	if !entered {
		return fmt.Sprintf("%s %s %d%%로 내려감", p, label, v)
	}
	if c == rules.CondDisk {
		return fmt.Sprintf("%s %s %d%% (기준 %d%%)", p, label, v, int(math.Round(limit)))
	}
	return fmt.Sprintf("%s %s %d%% 5분째 (기준 %d%%)", p, label, v, int(math.Round(limit)))
}
