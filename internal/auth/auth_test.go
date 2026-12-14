package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHashMinLength(t *testing.T) {
	if _, err := HashPassword("short"); err == nil || err.Error() != "비밀번호는 10자 이상이어야 해요." {
		t.Fatalf("short err = %v", err)
	}
	if _, err := HashPassword(strings.Repeat("a", 73)); err == nil || err.Error() != "비밀번호는 72바이트 이하여야 해요." {
		t.Fatalf("long err = %v", err)
	}
	hash, err := HashPassword("0123456789")
	if err != nil {
		t.Fatal(err)
	}
	if !CheckPassword(hash, "0123456789") {
		t.Fatal("correct password rejected")
	}
	if CheckPassword(hash, "0123456780") {
		t.Fatal("wrong password accepted")
	}
	if CheckPassword("not-a-hash", "0123456789") {
		t.Fatal("malformed hash accepted")
	}
}

func TestLimiterLocksAfter5(t *testing.T) {
	l := NewLimiter(5, 15*time.Minute)
	now := time.Now()
	for i := 0; i < 4; i++ {
		l.Fail("1.2.3.4", now)
	}
	if l.Locked("1.2.3.4", now) {
		t.Fatal("locked after 4 fails")
	}
	l.Fail("1.2.3.4", now)
	if !l.Locked("1.2.3.4", now) {
		t.Fatal("not locked after 5 fails")
	}
	if l.Locked("5.6.7.8", now) {
		t.Fatal("other ip locked")
	}
	later := now.Add(15*time.Minute + time.Second)
	if l.Locked("1.2.3.4", later) {
		t.Fatal("still locked after lock duration")
	}
	l.Fail("1.2.3.4", later)
	if l.Locked("1.2.3.4", later) {
		t.Fatal("count was not reset after lock expiry")
	}
}

func TestLimiterResetOnSuccess(t *testing.T) {
	l := NewLimiter(5, 15*time.Minute)
	now := time.Now()
	for i := 0; i < 4; i++ {
		l.Fail("1.2.3.4", now)
	}
	l.Reset("1.2.3.4")
	l.Fail("1.2.3.4", now)
	if l.Locked("1.2.3.4", now) {
		t.Fatal("locked after reset")
	}
}

func TestSessionsExpire(t *testing.T) {
	s := NewSessions(7 * 24 * time.Hour)
	now := time.Now()
	tok := s.New(now)
	if len(tok) != 64 {
		t.Fatalf("token length = %d", len(tok))
	}
	if !s.Valid(tok, now) {
		t.Fatal("fresh token invalid")
	}
	if s.Valid("nope", now) {
		t.Fatal("unknown token valid")
	}
	if s.Valid(tok, now.Add(7*24*time.Hour+time.Second)) {
		t.Fatal("expired token valid")
	}
	tok2 := s.New(now)
	s.Delete(tok2)
	if s.Valid(tok2, now) {
		t.Fatal("deleted token valid")
	}
}

func TestSameOrigin(t *testing.T) {
	cases := []struct {
		origin, host string
		want         bool
	}{
		{"https://hub:8443", "hub:8443", true},
		{"https://other:8443", "hub:8443", false},
		{"", "hub:8443", false},
		{"null", "hub:8443", false},
		{"https://hub:8443.evil.com", "hub:8443", false},
		{"ftp://hub:8443", "hub:8443", false},
		{"://bad", "hub:8443", false},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.Host = c.host
		if c.origin != "" {
			r.Header.Set("Origin", c.origin)
		}
		if got := SameOrigin(r); got != c.want {
			t.Errorf("origin %q host %q = %v, want %v", c.origin, c.host, got, c.want)
		}
	}
}
