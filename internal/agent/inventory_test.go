package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"text/template"
	"time"

	"github.com/2junhee07/Server_Management/internal/proto"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseDockerPS(t *testing.T) {
	cs, err := ParseDockerPS(fixture(t, "docker_ps.txt"))
	if err != nil || len(cs) != 3 {
		t.Fatalf("err=%v cs=%v", err, cs)
	}
	for i, w := range [][2]string{{"pgbouncer", "running"}, {"pg-exporter", "running"}, {"pgadmin", "exited"}} {
		if cs[i].Name != w[0] || cs[i].State != w[1] || len(cs[i].ID) != 64 {
			t.Errorf("cs[%d]=%+v", i, cs[i])
		}
	}
}

func TestParseSS(t *testing.T) {
	ps := ParseSS(fixture(t, "ss.txt"))
	if len(ps) != 6 {
		t.Fatalf("%+v", ps)
	}
	if ps[2].Proto != "tcp" || ps[2].Addr != "0.0.0.0" || ps[2].Port != 22 || ps[2].Process != "sshd" {
		t.Errorf("%+v", ps[2])
	}
	if ps[3].Addr != "::" || ps[3].Port != 5432 || ps[3].Process != "postgres" {
		t.Errorf("%+v", ps[3])
	}
	if ps[1].Proto != "udp" || ps[1].Addr != "*" || ps[1].Port != 68 || ps[1].Process != "" {
		t.Errorf("%+v", ps[1])
	}
}

func TestParseSSScope(t *testing.T) {
	for _, i := range []int{4, 5} {
		if p := ParseSS(fixture(t, "ss.txt"))[i]; p.Addr != "fe80::1" || p.Port != 546 {
			t.Errorf("%d: %+v", i, p)
		}
	}
}

func TestParseServices(t *testing.T) {
	got := ParseServices(fixture(t, "systemctl.txt"))
	if want := []string{"cron.service", "docker.service", "ssh.service"}; !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
}

func TestTopProcs(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("testdata/procroot")); err != nil {
		t.Fatal(err)
	}
	sleep := func(time.Duration) {
		os.WriteFile(filepath.Join(root, "proc/812/stat"),
			[]byte("812 (sshd) S 1 812 812 0 -1 4194560 0 0 0 0 130 70 0 0 20 0 1 0 1 0 0\n"), 0o644)
	}
	ps, err := TopProcs(root, time.Second, sleep)
	if err != nil || len(ps) != 3 {
		t.Fatalf("err=%v ps=%+v", err, ps)
	}
	if ps[0].PID != 812 || ps[0].CPUPct != 50.0 {
		t.Errorf("top=%+v", ps[0])
	}
	if ps[1].PID != 2201 || ps[1].Name != "my (odd) app" || ps[2].PID != 1 {
		t.Errorf("order=%+v", ps)
	}
	if ps[1].RSS != 30*uint64(os.Getpagesize()) {
		t.Errorf("rss=%d", ps[1].RSS)
	}
}

func TestCollectDockerMissing(t *testing.T) {
	ex := func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "docker" {
			return nil, exec.ErrNotFound
		}
		return nil, nil
	}
	inv := Collect(context.Background(), t.TempDir(), ex)
	if inv.ContainersErr != "docker 없음" || inv.Containers == nil || len(inv.Containers) != 0 {
		t.Errorf("%+v", inv)
	}
	if inv.Services == nil || inv.Ports == nil || inv.Procs == nil {
		t.Errorf("nil slice: %+v", inv)
	}
}

func TestValidContainerID(t *testing.T) {
	for id, want := range map[string]bool{
		"0123456789ab": true, strings.Repeat("a1", 32): true,
		"abc": false, "pgbouncer": false, "deadbeef0000;rm": false, "0123456789AB": false,
	} {
		if ValidContainerID(id) != want {
			t.Errorf("%q want %v", id, want)
		}
	}
}

func TestDockerActionArgs(t *testing.T) {
	id := strings.Repeat("a", 64)
	var calls [][]string
	ex := func(ctx context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{name}, args...))
		if args[0] == "ps" {
			return fixture(t, "docker_ps.txt"), nil
		}
		return nil, nil
	}
	c, err := DockerAction(context.Background(), ex, "stop", id)
	if err != nil || c.Name != "pgbouncer" {
		t.Fatalf("err=%v c=%+v", err, c)
	}
	want := [][]string{{"docker", "stop", id}, {"docker", "ps", "-a", "--no-trunc", "--filter", "id=" + id, "--format", psArgs}}
	if !reflect.DeepEqual(calls, want) {
		t.Errorf("%v", calls)
	}
	calls = nil
	c, err = DockerAction(context.Background(), ex, "rm", id)
	if err != nil || c != (proto.Container{ID: id, State: "removed"}) {
		t.Fatalf("rm err=%v c=%+v", err, c)
	}
	if want := [][]string{{"docker", "rm", id}}; !reflect.DeepEqual(calls, want) {
		t.Errorf("rm %v", calls)
	}
	calls = nil
	if _, err := DockerAction(context.Background(), ex, "kill", id); err == nil {
		t.Error("bad action accepted")
	}
	if _, err := DockerAction(context.Background(), ex, "stop", "x;y"); err == nil {
		t.Error("bad id accepted")
	}
	if len(calls) != 0 {
		t.Errorf("exec called: %v", calls)
	}
}

func TestPSArgsSkipsSize(t *testing.T) {
	if strings.Contains(psArgs, "Size") || strings.Contains(psArgs, "{{json .}}") {
		t.Fatalf("psArgs makes docker compute container sizes: %s", psArgs)
	}
	tpl := template.Must(template.New("").Funcs(template.FuncMap{"json": func(v any) (string, error) {
		b, err := json.Marshal(v)
		return string(b), err
	}}).Parse(psArgs))
	var buf bytes.Buffer
	row := struct{ ID, Names, Image, State, Status, Ports string }{"0123456789ab", `we"ird`, "nginx:1.27", "running", "Up 2 days", "0.0.0.0:80->80/tcp"}
	if err := tpl.Execute(&buf, row); err != nil {
		t.Fatal(err)
	}
	cs, err := ParseDockerPS(buf.Bytes())
	if err != nil || len(cs) != 1 || cs[0].Name != `we"ird` || cs[0].Ports != row.Ports || cs[0].ID != row.ID {
		t.Fatalf("cs=%+v err=%v", cs, err)
	}
}
