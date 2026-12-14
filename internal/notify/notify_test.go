package notify

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/2junhee07/Server_Management/internal/rules"
)

func TestMessages(t *testing.T) {
	th := rules.Thresholds{OfflineMin: 5, DiskPct: 85, CPUPct: 90, MemPct: 90}
	cases := []struct {
		name    string
		c       rules.Cond
		entered bool
		v       float64
		want    string
	}{
		{"nas-01", rules.CondOffline, true, 0, "[server-hub] nas-01 응답 없음 (5분째)"},
		{"nas-01", rules.CondOffline, false, 0, "[server-hub] nas-01 다시 연결됨"},
		{"db-01", rules.CondDisk, true, 86.6, "[server-hub] db-01 디스크 87% (기준 85%)"},
		{"db-01", rules.CondDisk, false, 82.2, "[server-hub] db-01 디스크 82%로 내려감"},
		{"web-01", rules.CondCPU, true, 93, "[server-hub] web-01 CPU 93% 5분째 (기준 90%)"},
		{"web-01", rules.CondCPU, false, 41, "[server-hub] web-01 CPU 41%로 내려감"},
		{"web-01", rules.CondMem, true, 91, "[server-hub] web-01 메모리 91% 5분째 (기준 90%)"},
		{"web-01", rules.CondMem, false, 60, "[server-hub] web-01 메모리 60%로 내려감"},
	}
	for _, c := range cases {
		if got := Message(c.name, c.c, c.entered, c.v, th); got != c.want {
			t.Errorf("got %q want %q", got, c.want)
		}
	}
}

func TestSendTelegramDiscord(t *testing.T) {
	var tgPath, tgChat, tgText, dcCT, dcBody string
	tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		tgPath, tgChat, tgText = r.Method+" "+r.URL.Path, r.PostForm.Get("chat_id"), r.PostForm.Get("text")
	}))
	defer tg.Close()
	dc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		dcCT, dcBody = r.Header.Get("Content-Type"), string(b)
		w.WriteHeader(204)
	}))
	defer dc.Close()

	errs := Sender{TelegramBase: tg.URL}.Send(context.Background(),
		Config{TelegramToken: "tok", TelegramChat: "42", DiscordWebhook: dc.URL + "/hook"}, "안녕")
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	if tgPath != "POST /bottok/sendMessage" || tgChat != "42" || tgText != "안녕" {
		t.Errorf("telegram: %q %q %q", tgPath, tgChat, tgText)
	}
	if dcCT != "application/json" || dcBody != `{"content":"안녕"}` {
		t.Errorf("discord: %q %q", dcCT, dcBody)
	}
}

func TestSendSkipsEmpty(t *testing.T) {
	n := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { n++ }))
	defer s.Close()
	// token without chat must not send either
	errs := Sender{TelegramBase: s.URL}.Send(context.Background(), Config{TelegramToken: "t"}, "x")
	if len(errs) != 0 || n != 0 {
		t.Fatalf("errs=%v requests=%d", errs, n)
	}
}

func TestSendErrorsHideSecrets(t *testing.T) {
	// 500 status
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	// closes the connection without responding
	drop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _, _ := w.(http.Hijacker).Hijack()
		c.Close()
	}))
	defer bad.Close()
	defer drop.Close()
	for _, base := range []string{bad.URL, drop.URL} {
		errs := Sender{TelegramBase: base}.Send(context.Background(),
			Config{TelegramToken: "SECRET123", TelegramChat: "1", DiscordWebhook: base + "/api/webhooks/SECRETHOOK"}, "x")
		if len(errs) != 2 {
			t.Fatalf("want 2 errors, got %v", errs)
		}
		for _, e := range errs {
			if s := e.Error(); strings.Contains(s, "SECRET123") || strings.Contains(s, "SECRETHOOK") || strings.Contains(s, "/api/webhooks") {
				t.Errorf("secret leaked: %s", s)
			}
		}
		if !strings.HasPrefix(errs[0].Error(), "텔레그램 전송 실패: ") || !strings.HasPrefix(errs[1].Error(), "디스코드 전송 실패: ") {
			t.Errorf("bad prefixes: %v", errs)
		}
	}
}
