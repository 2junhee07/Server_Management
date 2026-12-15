package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestPowerScope(t *testing.T) {
	cases := []struct {
		virt      string
		host, gpu bool
	}{
		{"none", true, true},
		{"", true, true},
		{"kvm", false, true},
		{"lxc", false, false},
		{"docker", false, false},
	}
	for _, c := range cases {
		if h, g := powerScope(c.virt); h != c.host || g != c.gpu {
			t.Errorf("%q: host=%v gpu=%v", c.virt, h, g)
		}
	}
}

func TestParseGPUWatts(t *testing.T) {
	if w, ok := ParseGPUWatts([]byte("45.20\n120.30\n")); !ok || w != 165.5 {
		t.Fatalf("w=%v ok=%v", w, ok)
	}
	if _, ok := ParseGPUWatts([]byte("[N/A]\n")); ok {
		t.Fatal("N/A must not report")
	}
}

func setEnergy(t *testing.T, root, uj string) {
	t.Helper()
	d := filepath.Join(root, "sys/class/powercap/intel-rapl:0")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"name": "package-0", "energy_uj": uj, "max_energy_range_uj": "1000000000"} {
		if err := os.WriteFile(filepath.Join(d, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPowerReadCPUAndGPU(t *testing.T) {
	root := t.TempDir()
	calls := 0
	p := power{root: root, exec: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		calls++
		return []byte("100\n"), nil
	}}
	t0 := time.Unix(1000, 0)
	setEnergy(t, root, "0")
	if w, src := p.read("none", t0); w == nil || *w != 100 || src != "gpu" {
		t.Fatalf("first read w=%v src=%q", w, src)
	}
	setEnergy(t, root, "60000000")
	w, src := p.read("none", t0.Add(2*time.Second))
	if w == nil || *w != 130 || src != "cpu+gpu" {
		t.Fatalf("w=%v src=%q", w, src)
	}
	if calls != 1 {
		t.Fatalf("nvidia-smi ran %d times, want 1 within %v", calls, gpuEvery)
	}
}

func TestPowerReadContainerSkips(t *testing.T) {
	root := t.TempDir()
	setEnergy(t, root, "0")
	p := power{root: root, exec: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		t.Fatal("must not run nvidia-smi in a container")
		return nil, nil
	}}
	if w, src := p.read("lxc", time.Unix(1000, 0)); w != nil || src != "" {
		t.Fatalf("w=%v src=%q", w, src)
	}
}

func TestPowerReadNoGPUStopsTrying(t *testing.T) {
	calls := 0
	p := power{root: t.TempDir(), exec: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		calls++
		return nil, &exec.Error{Name: name, Err: exec.ErrNotFound}
	}}
	t0 := time.Unix(1000, 0)
	for i := range 3 {
		if w, _ := p.read("none", t0.Add(time.Duration(i)*time.Minute)); w != nil {
			t.Fatalf("w=%v", *w)
		}
	}
	if calls != 1 {
		t.Fatalf("calls=%d", calls)
	}
}
