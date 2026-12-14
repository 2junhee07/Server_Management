package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/2junhee07/Server_Management/internal/proto"
)

type fakeSource struct{}

func (fakeSource) SysInfo() (proto.SysInfo, error) { return proto.SysInfo{Hostname: "h"}, nil }
func (fakeSource) Sample() (proto.Sample, error)   { return proto.Sample{TS: 1}, nil }

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

type failWriter struct{ err error }

func (f failWriter) Write([]byte) (int, error) { return 0, f.err }

func TestStreamWritesSysinfoThenSamples(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Millisecond)
	defer cancel()
	var buf syncBuf
	if err := Stream(ctx, &buf, fakeSource{}, 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(buf.b.String()), "\n")
	if len(lines) < 3 {
		t.Fatalf("want >= 3 lines, got %d", len(lines))
	}
	for i, l := range lines {
		var ln proto.Line
		if err := json.Unmarshal([]byte(l), &ln); err != nil {
			t.Fatal(err)
		}
		want := "sample"
		if i == 0 {
			want = "sysinfo"
		}
		if ln.Type != want {
			t.Fatalf("line %d type = %q, want %q", i, ln.Type, want)
		}
	}
}

func TestStreamStopsOnWriteError(t *testing.T) {
	want := errors.New("boom")
	err := Stream(context.Background(), failWriter{want}, fakeSource{}, 10*time.Millisecond)
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}

func TestProcSourceCPUDelta(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("procfs/testdata")); err != nil {
		t.Fatal(err)
	}
	stat := filepath.Join(root, "proc/stat")
	write := func(s string) {
		if err := os.WriteFile(stat, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	src := NewProcSource(root)

	write("cpu 100 0 0 100 0 0 0 0\n")
	s1, err := src.Sample()
	if err != nil {
		t.Fatal(err)
	}
	if s1.CPUPct != 0 {
		t.Fatalf("first CPUPct = %v, want 0", s1.CPUPct)
	}
	if s1.Disks == nil {
		t.Fatal("Disks must be non-nil")
	}

	write("cpu 150 0 0 150 0 0 0 0\n") // dt=100, idle=50
	s2, err := src.Sample()
	if err != nil {
		t.Fatal(err)
	}
	if s2.CPUPct != 50 {
		t.Fatalf("CPUPct = %v, want 50", s2.CPUPct)
	}
}

type noSysSource struct{ fakeSource }

func (noSysSource) SysInfo() (proto.SysInfo, error) { return proto.SysInfo{}, errors.New("no cpuinfo") }

func TestStreamContinuesWhenSysInfoFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Millisecond)
	defer cancel()
	var buf syncBuf
	if err := Stream(ctx, &buf, noSysSource{}, 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(buf.b.String()), "\n")
	if len(lines) < 2 || !strings.Contains(lines[0], `"type":"sysinfo"`) || !strings.Contains(lines[1], `"type":"sample"`) {
		t.Fatalf("unexpected output: %q", lines)
	}
}
