package procfs

import (
	"reflect"
	"syscall"
	"testing"
)

const root = "testdata"

func TestCPUPercent(t *testing.T) {
	got := CPUPercent(CPUTimes{Idle: 100, Total: 200}, CPUTimes{Idle: 150, Total: 400})
	if got != 75.0 {
		t.Fatalf("got %v, want 75", got)
	}
}

func TestReadMem(t *testing.T) {
	used, total, err := ReadMem(root)
	if err != nil {
		t.Fatal(err)
	}
	if total != 8024568*1024 || used != (8024568-5120344)*1024 {
		t.Fatalf("used=%d total=%d", used, total)
	}
}

func TestReadNetSkipsVirtual(t *testing.T) {
	rx, tx, err := ReadNet(root)
	if err != nil {
		t.Fatal(err)
	}
	if rx != 5000000 || tx != 3000000 {
		t.Fatalf("rx=%d tx=%d", rx, tx)
	}
}

func TestReadMountsFilters(t *testing.T) {
	ms, err := ReadMounts(root)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range ms {
		got = append(got, m.Path)
	}
	if want := []string{"/", "/mnt/data"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestUsageCountsReservedAsUsed(t *testing.T) {
	used, total := usage(syscall.Statfs_t{Bsize: 4096, Blocks: 100, Bfree: 10, Bavail: 5})
	if used != 90*4096 || total != 95*4096 {
		t.Fatalf("used=%d total=%d", used, total)
	}
}

func TestReadLoadUptime(t *testing.T) {
	l, err := ReadLoad(root)
	if err != nil || l != [3]float64{0.42, 0.35, 0.30} {
		t.Fatalf("load=%v err=%v", l, err)
	}
	u, err := ReadUptime(root)
	if err != nil || u != 3542400 {
		t.Fatalf("uptime=%d err=%v", u, err)
	}
}

func TestReadSysInfo(t *testing.T) {
	kernelRelease = func() string { return "6.1.0-28-amd64" }
	detectVirt = func() string { return "kvm" }
	s, err := ReadSysInfo(root)
	if err != nil {
		t.Fatal(err)
	}
	if s.OS != "Debian GNU/Linux 12 (bookworm)" || s.Cores != 4 ||
		s.CPUModel != "Intel(R) Xeon(R) CPU E5-2680 v4 @ 2.40GHz" ||
		s.Kernel != "6.1.0-28-amd64" || s.Virt != "kvm" || s.Hostname == "" {
		t.Fatalf("%+v", s)
	}
}

func TestPath(t *testing.T) {
	if got := Path("", "proc/stat"); got != "/proc/stat" {
		t.Error(got)
	}
	if got := Path("/x", "proc/stat"); got != "/x/proc/stat" {
		t.Error(got)
	}
}
