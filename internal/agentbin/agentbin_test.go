package agentbin

import (
	"testing"
	"testing/fstest"
)

func TestArchFromUname(t *testing.T) {
	for in, want := range map[string]string{"x86_64": "amd64", "aarch64": "arm64", "arm64": "arm64"} {
		got, err := ArchFromUname(in)
		if err != nil || got != want {
			t.Errorf("ArchFromUname(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	_, err := ArchFromUname("armv7l")
	if err == nil || err.Error() != "지원하지 않는 아키텍처예요: armv7l (amd64, arm64만 돼요)" {
		t.Errorf("armv7l error = %v", err)
	}
}

func TestBinaryMissing(t *testing.T) {
	fsys := fstest.MapFS{}
	if _, err := binary(fsys, "amd64"); err == nil {
		t.Error("binary on empty FS: want error")
	}
	if v := version(fsys); v != "" {
		t.Errorf("version = %q, want empty", v)
	}
}

func TestBinaryPresent(t *testing.T) {
	fsys := fstest.MapFS{
		"bin/server-hub-agent-linux-amd64": {Data: []byte("ELF")},
		"bin/VERSION":                      {Data: []byte("v1")},
	}
	b, err := binary(fsys, "amd64")
	if err != nil || string(b) != "ELF" {
		t.Errorf("binary = %q, %v", b, err)
	}
	if v := version(fsys); v != "v1" {
		t.Errorf("version = %q", v)
	}
	if _, err := Binary("riscv"); err == nil {
		t.Error("Binary(riscv): want error")
	}
}

func TestVersionTrimmed(t *testing.T) {
	fsys := fstest.MapFS{"bin/VERSION": {Data: []byte("v1\n")}}
	if v := version(fsys); v != "v1" {
		t.Errorf("version = %q", v)
	}
}
