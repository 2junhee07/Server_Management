package web

import (
	"net"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	nameRe      = regexp.MustCompile(`^[A-Za-z0-9가-힣._-]{1,40}$`)
	userRe      = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	hostLabelRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
)

type serverFields struct {
	Name  string `json:"name"`
	Group string `json:"group"`
	Host  string `json:"host"`
	Port  int    `json:"port"`
	User  string `json:"user"`
}

type credentials struct {
	Password     string `json:"password"`
	PrivateKey   string `json:"private_key"`
	SudoPassword string `json:"sudo_password"`
}

func badField(label string) string { return label + " 형식이 맞지 않아요." }

func (f *serverFields) validate() string {
	f.Group = strings.TrimSpace(f.Group)
	if f.Group == "" {
		f.Group = "기본"
	}
	switch {
	case !nameRe.MatchString(f.Name):
		return badField("이름")
	case utf8.RuneCountInString(f.Group) > 40 || strings.ContainsFunc(f.Group, unicode.IsControl):
		return badField("그룹")
	case !validHost(f.Host):
		return badField("호스트")
	case f.Port < 1 || f.Port > 65535:
		return badField("포트")
	case !userRe.MatchString(f.User):
		return badField("사용자")
	}
	return ""
}

func validHost(h string) bool {
	if net.ParseIP(h) != nil {
		return true
	}
	if len(h) > 253 {
		return false
	}
	for _, label := range strings.Split(h, ".") {
		if !hostLabelRe.MatchString(label) {
			return false
		}
	}
	return true
}

func validateLogin(user string, c credentials) string {
	switch {
	case !userRe.MatchString(user):
		return badField("사용자")
	case c.Password == "" && c.PrivateKey == "":
		return "비밀번호나 개인 키를 입력하세요."
	case len(c.Password) > 1024 || len(c.SudoPassword) > 1024:
		return badField("비밀번호")
	case len(c.PrivateKey) > 16<<10:
		return badField("개인 키")
	}
	return ""
}
