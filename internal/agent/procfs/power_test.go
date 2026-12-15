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

func TestReadMSREnergy(t *testing.T) {
	for _, tc := range []struct {
		vendor          string
		unitReg, pkgReg int64
	}{
		{"AuthenticAMD", 0xC0010299, 0xC001029B},
		{"HygonGenuine", 0xC0010299, 0xC001029B},
		{"GenuineIntel", 0x606, 0x611},
	} {
		root := t.TempDir()
		writeTree(t, root, map[string]string{
			"proc/cpuinfo": "processor\t: 0\nvendor_id\t: " + tc.vendor + "\nmodel name\t: x\n",
			"sys/devices/system/cpu/cpu0/topology/physical_package_id": "0\n",
			"sys/devices/system/cpu/cpu1/topology/physical_package_id": "0\n",
			"sys/devices/system/cpu/cpu2/topology/physical_package_id": "1\n",
		})
		var reads []string
		readMSR = func(path string, reg int64) (uint64, error) {
			rel, _ := filepath.Rel(root, path)
			reads = append(reads, rel)
			switch reg {
			case tc.unitReg:
				return 0x000A1003, nil
			case tc.pkgReg:
				return 0xFFFFFFFF_00010000, nil
			}
			return 0, os.ErrInvalid
		}
		got := ReadMSREnergy(root)
		want := Energy{UJ: 1_000_000, MaxUJ: 65_536_000_000}
		if len(got) != 2 || got["msr:0"] != want || got["msr:1"] != want {
			t.Errorf("%s: %+v", tc.vendor, got)
		}
		for _, r := range reads {
			if r != "dev/cpu/0/msr" && r != "dev/cpu/2/msr" {
				t.Errorf("%s: read %s, want one cpu per package", tc.vendor, r)
			}
		}
	}
	readMSR = msrAt
}

func TestReadMSREnergySkips(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"proc/cpuinfo": "vendor_id\t: CentaurHauls\n",
		"sys/devices/system/cpu/cpu0/topology/physical_package_id": "0\n",
	})
	if got := ReadMSREnergy(root); len(got) != 0 {
		t.Errorf("unknown vendor: %+v", got)
	}
	writeTree(t, root, map[string]string{"proc/cpuinfo": "vendor_id\t: AuthenticAMD\n"})
	if got := ReadMSREnergy(root); len(got) != 0 {
		t.Errorf("no msr device: %+v", got)
	}
}
