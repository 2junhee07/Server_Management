// Package procfs parses /proc (and a few /etc files) under a root prefix.
package procfs

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/2junhee07/Server_Management/internal/proto"
)

type CPUTimes struct{ Idle, Total uint64 }

type Mount struct{ Device, Path, FSType string }

// Hooks replaced in tests.
var (
	// Same value as syscall.Uname's release, without the per-OS Utsname types.
	kernelRelease = func() string {
		b, _ := os.ReadFile("/proc/sys/kernel/osrelease")
		return strings.TrimSpace(string(b))
	}
	detectVirt = func() string {
		out, err := exec.Command("systemd-detect-virt").Output()
		if err != nil { // exits non-zero with "none" on bare metal
			return ""
		}
		return strings.TrimSpace(string(out))
	}
)

// Path joins root and rel; an empty root means the real filesystem root.
func Path(root, rel string) string {
	if root == "" {
		root = "/"
	}
	return filepath.Join(root, rel)
}

func readFile(root, rel string) (string, error) {
	b, err := os.ReadFile(Path(root, rel))
	return string(b), err
}

func ReadCPU(root string) (CPUTimes, error) {
	s, err := readFile(root, "proc/stat")
	if err != nil {
		return CPUTimes{}, err
	}
	line, _, _ := strings.Cut(s, "\n")
	f := strings.Fields(line)
	if len(f) < 5 || f[0] != "cpu" {
		return CPUTimes{}, fmt.Errorf("procfs: bad /proc/stat cpu line")
	}
	var t CPUTimes
	// user nice system idle iowait irq softirq steal; guest* are already in user/nice.
	for i := 1; i < len(f) && i <= 8; i++ {
		v, err := strconv.ParseUint(f[i], 10, 64)
		if err != nil {
			return CPUTimes{}, err
		}
		t.Total += v
		if i == 4 || i == 5 {
			t.Idle += v
		}
	}
	return t, nil
}

func CPUPercent(prev, cur CPUTimes) float64 {
	if cur.Total <= prev.Total || cur.Idle < prev.Idle {
		return 0
	}
	dt := float64(cur.Total - prev.Total)
	di := float64(cur.Idle - prev.Idle)
	return (dt - di) / dt * 100
}

func ReadMem(root string) (used, total uint64, err error) {
	s, err := readFile(root, "proc/meminfo")
	if err != nil {
		return 0, 0, err
	}
	var avail uint64
	var gotT, gotA bool
	for _, l := range strings.Split(s, "\n") {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		v, _ := strconv.ParseUint(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			total, gotT = v*1024, true
		case "MemAvailable:":
			avail, gotA = v*1024, true
		}
	}
	if !gotT || !gotA || avail > total {
		return 0, 0, fmt.Errorf("procfs: bad /proc/meminfo")
	}
	return total - avail, total, nil
}

var virtualNet = []string{"lo", "veth", "docker", "br-", "virbr", "vmbr", "tap", "fwbr", "fwpr", "fwln"}

func ReadNet(root string) (rx, tx uint64, err error) {
	s, err := readFile(root, "proc/net/dev")
	if err != nil {
		return 0, 0, err
	}
nextLine:
	for _, l := range strings.Split(s, "\n") {
		name, rest, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		for _, p := range virtualNet {
			if name == p || (p != "lo" && strings.HasPrefix(name, p)) {
				continue nextLine
			}
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		r, e1 := strconv.ParseUint(f[0], 10, 64)
		t, e2 := strconv.ParseUint(f[8], 10, 64)
		if e1 != nil || e2 != nil {
			continue
		}
		rx += r
		tx += t
	}
	return rx, tx, nil
}

func ReadLoad(root string) ([3]float64, error) {
	var l [3]float64
	s, err := readFile(root, "proc/loadavg")
	if err != nil {
		return l, err
	}
	f := strings.Fields(s)
	if len(f) < 3 {
		return l, fmt.Errorf("procfs: bad /proc/loadavg")
	}
	for i := range l {
		if l[i], err = strconv.ParseFloat(f[i], 64); err != nil {
			return l, err
		}
	}
	return l, nil
}

func ReadUptime(root string) (uint64, error) {
	s, err := readFile(root, "proc/uptime")
	if err != nil {
		return 0, err
	}
	f := strings.Fields(s)
	if len(f) < 1 {
		return 0, fmt.Errorf("procfs: bad /proc/uptime")
	}
	v, err := strconv.ParseFloat(f[0], 64)
	return uint64(v), err
}

var skipFS = map[string]bool{}

func init() {
	for _, n := range strings.Fields("proc sysfs tmpfs devtmpfs devpts cgroup cgroup2 overlay squashfs nsfs tracefs debugfs securityfs pstore bpf autofs mqueue hugetlbfs fusectl configfs ramfs efivarfs binfmt_misc rpc_pipefs fuse.lxcfs") {
		skipFS[n] = true
	}
}

func ReadMounts(root string) ([]Mount, error) {
	f, err := os.Open(Path(root, "proc/self/mounts"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Mount
	seen := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		p := strings.Fields(sc.Text())
		if len(p) < 3 || skipFS[p[2]] || seen[p[0]] {
			continue
		}
		seen[p[0]] = true
		out = append(out, Mount{Device: p[0], Path: unescapeMount(p[1]), FSType: p[2]})
	}
	return out, sc.Err()
}

// unescapeMount decodes the octal escapes (\040 etc.) the kernel uses in mount paths.
func unescapeMount(s string) string {
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(s)
}

func DiskUsage(path string) (used, total uint64, err error) {
	var st syscall.Statfs_t
	if err = syscall.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	bs := uint64(st.Bsize) // field types differ between linux and darwin
	return (uint64(st.Blocks) - uint64(st.Bfree)) * bs, uint64(st.Blocks) * bs, nil
}

func ReadSysInfo(root string) (proto.SysInfo, error) {
	s := proto.SysInfo{Kernel: kernelRelease(), Virt: detectVirt()}
	s.Hostname, _ = os.Hostname()
	if osr, err := readFile(root, "etc/os-release"); err == nil {
		for _, l := range strings.Split(osr, "\n") {
			if v, ok := strings.CutPrefix(l, "PRETTY_NAME="); ok {
				s.OS = strings.Trim(v, `"`)
			}
		}
	}
	ci, err := readFile(root, "proc/cpuinfo")
	if err != nil {
		return s, err
	}
	for _, l := range strings.Split(ci, "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "processor":
			s.Cores++
		case "model name":
			if s.CPUModel == "" {
				s.CPUModel = strings.TrimSpace(v)
			}
		}
	}
	return s, nil
}
