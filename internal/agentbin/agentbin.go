// Package agentbin embeds the cross-compiled agent binaries (built by `make agents`).
package agentbin

import (
	"embed"
	"fmt"
	"io/fs"
)

//go:embed all:bin
var embedded embed.FS

// ArchFromUname maps `uname -m` output to a GOARCH.
func ArchFromUname(m string) (string, error) {
	switch m {
	case "x86_64":
		return "amd64", nil
	case "aarch64", "arm64":
		return "arm64", nil
	}
	return "", fmt.Errorf("지원하지 않는 아키텍처예요: %s (amd64, arm64만 돼요)", m)
}

// Version returns bin/VERSION, or "" when missing.
func Version() string { return version(embedded) }

// Binary returns the agent binary for arch (amd64 or arm64).
func Binary(arch string) ([]byte, error) { return binary(embedded, arch) }

func version(fsys fs.FS) string {
	b, err := fs.ReadFile(fsys, "bin/VERSION")
	if err != nil {
		return ""
	}
	return string(b)
}

func binary(fsys fs.FS, arch string) ([]byte, error) {
	if arch != "amd64" && arch != "arm64" {
		return nil, fmt.Errorf("지원하지 않는 아키텍처예요: %s (amd64, arm64만 돼요)", arch)
	}
	b, err := fs.ReadFile(fsys, "bin/server-hub-agent-linux-"+arch)
	if err != nil {
		return nil, fmt.Errorf("에이전트 바이너리가 없어요 (make agents 먼저): %w", err)
	}
	return b, nil
}
