package auth

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

const bcryptCost = 12

func HashPassword(pw string) (string, error) {
	if utf8.RuneCountInString(pw) < 10 {
		return "", errors.New("비밀번호는 10자 이상이어야 해요.")
	}
	if len(pw) > 72 {
		return "", errors.New("비밀번호는 72바이트 이하여야 해요.")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcryptCost)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}

func CheckPassword(hash, pw string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}

type attempt struct {
	count       int
	lastFail    time.Time
	lockedUntil time.Time
}

type Limiter struct {
	mu       sync.Mutex
	max      int
	lock     time.Duration
	attempts map[string]*attempt
}

func NewLimiter(max int, lock time.Duration) *Limiter {
	return &Limiter{max: max, lock: lock, attempts: map[string]*attempt{}}
}

func (l *Limiter) Locked(ip string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	a, ok := l.attempts[ip]
	if !ok || a.lockedUntil.IsZero() {
		return false
	}
	if now.Before(a.lockedUntil) {
		return true
	}
	delete(l.attempts, ip)
	return false
}

func (l *Limiter) Fail(ip string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, a := range l.attempts {
		if k != ip && !now.Before(a.lockedUntil) && now.Sub(a.lastFail) > l.lock {
			delete(l.attempts, k)
		}
	}
	a, ok := l.attempts[ip]
	if ok && !a.lockedUntil.IsZero() && !now.Before(a.lockedUntil) {
		delete(l.attempts, ip)
		ok = false
	}
	if !ok {
		a = &attempt{}
		l.attempts[ip] = a
	}
	a.count++
	a.lastFail = now
	if a.count >= l.max {
		a.lockedUntil = now.Add(l.lock)
	}
}

func (l *Limiter) Reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, ip)
}

type Sessions struct {
	mu      sync.Mutex
	ttl     time.Duration
	expires map[string]time.Time
}

func NewSessions(ttl time.Duration) *Sessions {
	return &Sessions{ttl: ttl, expires: map[string]time.Time{}}
}

func (s *Sessions) New(now time.Time) string {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	tok := hex.EncodeToString(buf)
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, exp := range s.expires {
		if !now.Before(exp) {
			delete(s.expires, k)
		}
	}
	s.expires[tok] = now.Add(s.ttl)
	return tok
}

func (s *Sessions) Valid(tok string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	exp, ok := s.expires[tok]
	return ok && now.Before(exp)
}

func (s *Sessions) Delete(tok string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.expires, tok)
}

func (s *Sessions) DeleteExcept(keep string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.expires {
		if k != keep {
			delete(s.expires, k)
		}
	}
}

func SameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" || origin == "null" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}
