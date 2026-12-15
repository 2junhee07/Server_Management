package procfs

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Energy struct{ UJ, MaxUJ uint64 }

func readUint(path string) (uint64, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
}

func readName(dir string) string {
	b, _ := os.ReadFile(filepath.Join(dir, "name"))
	return strings.TrimSpace(string(b))
}

func ReadRAPL(root string) map[string]Energy {
	dirs, _ := filepath.Glob(Path(root, "sys/class/powercap/intel-rapl:*"))
	out := map[string]Energy{}
	for _, d := range dirs {
		base := filepath.Base(d)
		if strings.Count(base, ":") != 1 || !strings.HasPrefix(readName(d), "package") {
			continue
		}
		uj, err := readUint(filepath.Join(d, "energy_uj"))
		if err != nil {
			continue
		}
		max, err := readUint(filepath.Join(d, "max_energy_range_uj"))
		if err != nil {
			continue
		}
		out[base] = Energy{uj, max}
	}
	return out
}

func RAPLWatts(prev, cur map[string]Energy, dt time.Duration) (float64, bool) {
	if dt <= 0 || len(cur) == 0 || len(prev) != len(cur) {
		return 0, false
	}
	var uj uint64
	for k, c := range cur {
		p, ok := prev[k]
		if !ok {
			return 0, false
		}
		if c.UJ >= p.UJ {
			uj += c.UJ - p.UJ
		} else {
			uj += c.MaxUJ - p.UJ + c.UJ
		}
	}
	return float64(uj) / 1e6 / dt.Seconds(), true
}

var readMSR = msrAt

func msrAt(path string, reg int64) (uint64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	var b [8]byte
	if _, err := f.ReadAt(b[:], reg); err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(b[:]), nil
}

func cpuVendor(root string) string {
	b, _ := os.ReadFile(Path(root, "proc/cpuinfo"))
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(k) == "vendor_id" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func ReadMSREnergy(root string) map[string]Energy {
	unitReg, pkgReg := int64(0x606), int64(0x611)
	switch cpuVendor(root) {
	case "GenuineIntel":
	case "AuthenticAMD", "HygonGenuine":
		unitReg, pkgReg = 0xC0010299, 0xC001029B
	default:
		return nil
	}
	out := map[string]Energy{}
	cpus, _ := filepath.Glob(Path(root, "sys/devices/system/cpu/cpu[0-9]*"))
	for _, c := range cpus {
		pkg, err := os.ReadFile(filepath.Join(c, "topology/physical_package_id"))
		if err != nil {
			continue
		}
		id := "msr:" + strings.TrimSpace(string(pkg))
		if _, ok := out[id]; ok {
			continue
		}
		dev := Path(root, "dev/cpu/"+strings.TrimPrefix(filepath.Base(c), "cpu")+"/msr")
		unit, err := readMSR(dev, unitReg)
		if err != nil {
			continue
		}
		raw, err := readMSR(dev, pkgReg)
		if err != nil {
			continue
		}
		uj := 1e6 / float64(uint64(1)<<(unit>>8&0x1f))
		out[id] = Energy{UJ: uint64(float64(raw&0xffffffff) * uj), MaxUJ: uint64(float64(uint64(1)<<32) * uj)}
	}
	return out
}

func ReadPowerMeter(root string) (float64, bool) {
	dirs, _ := filepath.Glob(Path(root, "sys/class/hwmon/hwmon*"))
	var w float64
	found := false
	for _, d := range dirs {
		if readName(d) != "power_meter" {
			continue
		}
		uw, err := readUint(filepath.Join(d, "power1_average"))
		if err != nil || uw == 0 {
			continue
		}
		w += float64(uw) / 1e6
		found = true
	}
	return w, found
}
