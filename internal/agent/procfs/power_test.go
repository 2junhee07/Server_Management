package procfs

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReadRAPLPackagesOnly(t *testing.T) {
	r := t.TempDir()
	writeTree(t, r, map[string]string{
		"sys/class/powercap/intel-rapl:0/name":                  "package-0\n",
		"sys/class/powercap/intel-rapl:0/energy_uj":             "1000\n",
		"sys/class/powercap/intel-rapl:0/max_energy_range_uj":   "262143328850\n",
		"sys/class/powercap/intel-rapl:0:0/name":                "core\n",
		"sys/class/powercap/intel-rapl:0:0/energy_uj":           "500\n",
		"sys/class/powercap/intel-rapl:0:0/max_energy_range_uj": "262143328850\n",
		"sys/class/powercap/intel-rapl:1/name":                  "psys\n",
		"sys/class/powercap/intel-rapl:1/energy_uj":             "9999\n",
		"sys/class/powercap/intel-rapl:1/max_energy_range_uj":   "262143328850\n",
	})
	got := ReadRAPL(r)
	if len(got) != 1 || got["intel-rapl:0"] != (Energy{1000, 262143328850}) {
		t.Fatalf("got %+v", got)
	}
}

func TestRAPLWatts(t *testing.T) {
	prev := map[string]Energy{"a": {1_000_000, 10_000_000}, "b": {9_000_000, 10_000_000}}
	cur := map[string]Energy{"a": {5_000_000, 10_000_000}, "b": {3_000_000, 10_000_000}}
	w, ok := RAPLWatts(prev, cur, 2*time.Second)
	if !ok || w != 4 {
		t.Fatalf("w=%v ok=%v, want 4", w, ok)
	}
}

func TestRAPLWattsNeedsPrev(t *testing.T) {
	cur := map[string]Energy{"a": {5, 10}}
	if _, ok := RAPLWatts(nil, cur, time.Second); ok {
		t.Fatal("first read must not report")
	}
	if _, ok := RAPLWatts(cur, map[string]Energy{}, time.Second); ok {
		t.Fatal("empty read must not report")
	}
}

func TestReadPowerMeter(t *testing.T) {
	r := t.TempDir()
	writeTree(t, r, map[string]string{
		"sys/class/hwmon/hwmon0/name":           "coretemp\n",
		"sys/class/hwmon/hwmon1/name":           "power_meter\n",
		"sys/class/hwmon/hwmon1/power1_average": "212500000\n",
	})
	w, ok := ReadPowerMeter(r)
	if !ok || w != 212.5 {
		t.Fatalf("w=%v ok=%v", w, ok)
	}
	if _, ok := ReadPowerMeter(t.TempDir()); ok {
		t.Fatal("no hwmon must report nothing")
	}
}
