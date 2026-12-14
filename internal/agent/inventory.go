package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/2junhee07/Server_Management/internal/agent/procfs"
	"github.com/2junhee07/Server_Management/internal/proto"
)

// Exec runs a command without a shell and returns its stdout.
type Exec func(ctx context.Context, name string, args ...string) ([]byte, error)

// RunExec is the real Exec. Errors carry the trimmed stderr.
func RunExec(ctx context.Context, name string, args ...string) ([]byte, error) {
	out, err := exec.CommandContext(ctx, name, args...).Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if msg := strings.TrimSpace(string(ee.Stderr)); msg != "" {
			err = fmt.Errorf("%w: %s", err, msg)
		}
	}
	return out, err
}

func ParseDockerPS(out []byte) ([]proto.Container, error) {
	cs := []proto.Container{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var r struct{ ID, Names, Image, State, Status, Ports string }
		if err := json.Unmarshal(line, &r); err != nil {
			return nil, fmt.Errorf("docker ps: %w", err)
		}
		cs = append(cs, proto.Container{ID: r.ID, Name: r.Names, Image: r.Image, State: r.State, Status: r.Status, Ports: r.Ports})
	}
	return cs, sc.Err()
}

func ParseServices(out []byte) []string {
	names := []string{}
	for _, l := range strings.Split(string(out), "\n") {
		if f := strings.Fields(l); len(f) > 0 {
			names = append(names, f[0])
		}
	}
	return names
}

var ssProc = regexp.MustCompile(`users:\(\("([^"]*)"`)

// ParseSS parses `ss -tulnpH`: Netid State Recv-Q Send-Q Local Peer [Process].
func ParseSS(out []byte) []proto.Port {
	ports := []proto.Port{}
	for _, l := range strings.Split(string(out), "\n") {
		f := strings.Fields(l)
		if len(f) < 5 {
			continue
		}
		i := strings.LastIndex(f[4], ":")
		if i < 0 {
			continue
		}
		n, err := strconv.Atoi(f[4][i+1:])
		if err != nil {
			continue
		}
		addr := strings.Trim(f[4][:i], "[]")
		if j := strings.Index(f[4][:i], "]%"); j >= 0 { // [fe80::1]%eth0:546
			addr = strings.Trim(f[4][:j], "[]")
		} else if j := strings.IndexByte(addr, '%'); j >= 0 { // fe80::1%eth0:546
			addr = addr[:j]
		}
		p := proto.Port{Proto: f[0], Addr: addr, Port: n}
		if m := ssProc.FindStringSubmatch(l); m != nil {
			p.Process = m[1]
		}
		ports = append(ports, p)
	}
	return ports
}

type procTimes struct {
	name  string
	ticks uint64
}

// readTicks returns utime+stime per pid. comm may contain spaces and
// parentheses, so fields are counted after the last ')'.
func readTicks(root string) map[int]procTimes {
	m := map[int]procTimes{}
	paths, _ := filepath.Glob(procfs.Path(root, "proc/[0-9]*/stat"))
	for _, p := range paths {
		pid, err := strconv.Atoi(filepath.Base(filepath.Dir(p)))
		b, rerr := os.ReadFile(p)
		if err != nil || rerr != nil {
			continue
		}
		s := string(b)
		o, c := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
		if o < 0 || c < o {
			continue
		}
		rest := strings.Fields(s[c+1:])
		if len(rest) < 13 {
			continue
		}
		u, e1 := strconv.ParseUint(rest[11], 10, 64)
		st, e2 := strconv.ParseUint(rest[12], 10, 64)
		if e1 != nil || e2 != nil {
			continue
		}
		m[pid] = procTimes{name: s[o+1 : c], ticks: u + st}
	}
	return m
}

func readRSS(root string, pid int) uint64 {
	b, err := os.ReadFile(procfs.Path(root, "proc/"+strconv.Itoa(pid)+"/statm"))
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) < 2 {
		return 0
	}
	n, _ := strconv.ParseUint(f[1], 10, 64)
	return n * uint64(os.Getpagesize())
}

// TopProcs samples twice, gap apart, and returns the 10 busiest processes.
// ponytail: CLK_TCK fixed at 100 (true on all mainstream Linux).
func TopProcs(root string, gap time.Duration, sleep func(time.Duration)) ([]proto.Proc, error) {
	first := readTicks(root)
	if len(first) == 0 {
		return nil, errors.New("no processes readable under /proc")
	}
	sleep(gap)
	second := readTicks(root)
	procs := []proto.Proc{}
	for pid, t := range second {
		var cpu float64
		if p, ok := first[pid]; ok && t.ticks >= p.ticks {
			cpu = float64(t.ticks-p.ticks) / (100 * gap.Seconds()) * 100
		}
		procs = append(procs, proto.Proc{PID: pid, Name: t.name, CPUPct: cpu, RSS: readRSS(root, pid)})
	}
	sort.Slice(procs, func(i, j int) bool {
		if procs[i].CPUPct != procs[j].CPUPct {
			return procs[i].CPUPct > procs[j].CPUPct
		}
		if procs[i].RSS != procs[j].RSS {
			return procs[i].RSS > procs[j].RSS
		}
		return procs[i].PID < procs[j].PID
	})
	if len(procs) > 10 {
		procs = procs[:10]
	}
	return procs, nil
}

// failText: "<tool> 없음" when the binary is missing, else the first error line.
func failText(tool string, err error) string {
	if errors.Is(err, exec.ErrNotFound) {
		return tool + " 없음"
	}
	return strings.TrimSpace(strings.SplitN(strings.TrimSpace(err.Error()), "\n", 2)[0])
}

const psArgs = "{{json .}}"

// Collect gathers everything; a failing item sets its *Err and the rest continue.
func Collect(ctx context.Context, root string, ex Exec) proto.Inventory {
	inv := proto.Inventory{Containers: []proto.Container{}, Services: []string{}, Ports: []proto.Port{}, Procs: []proto.Proc{}}

	if out, err := ex(ctx, "docker", "ps", "-a", "--no-trunc", "--format", psArgs); err != nil {
		inv.ContainersErr = failText("docker", err)
	} else if cs, err := ParseDockerPS(out); err != nil {
		inv.ContainersErr = failText("docker", err)
	} else {
		inv.Containers = cs
	}

	if out, err := ex(ctx, "systemctl", "list-units", "--type=service", "--state=running", "--no-legend", "--plain"); err != nil {
		inv.ServicesErr = failText("systemctl", err)
	} else {
		inv.Services = ParseServices(out)
	}

	if out, err := ex(ctx, "ss", "-tulnpH"); err != nil {
		inv.PortsErr = failText("ss", err)
	} else {
		inv.Ports = ParseSS(out)
	}

	if ps, err := TopProcs(root, time.Second, time.Sleep); err != nil {
		inv.ProcsErr = failText("proc", err)
	} else {
		inv.Procs = ps
	}
	return inv
}

var containerID = regexp.MustCompile(`^[0-9a-f]{12,64}$`)

func ValidContainerID(id string) bool { return containerID.MatchString(id) }

// DockerAction runs start|stop|restart on a container id and returns its new state.
func DockerAction(ctx context.Context, ex Exec, action, id string) (proto.Container, error) {
	switch action {
	case "start", "stop", "restart":
	default:
		return proto.Container{}, fmt.Errorf("invalid action %q", action)
	}
	if !ValidContainerID(id) {
		return proto.Container{}, fmt.Errorf("invalid container id %q", id)
	}
	if _, err := ex(ctx, "docker", action, id); err != nil {
		return proto.Container{}, err
	}
	out, err := ex(ctx, "docker", "ps", "-a", "--no-trunc", "--filter", "id="+id, "--format", psArgs)
	if err != nil {
		return proto.Container{}, err
	}
	cs, err := ParseDockerPS(out)
	if err != nil {
		return proto.Container{}, err
	}
	if len(cs) == 0 {
		return proto.Container{}, fmt.Errorf("container %s not found after %s", id, action)
	}
	return cs[0], nil
}
