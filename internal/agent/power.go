package agent

import (
	"context"
	"errors"
	"math"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/2junhee07/Server_Management/internal/agent/procfs"
)

const gpuEvery = 10 * time.Second

var containerVirt = []string{"lxc", "lxc-libvirt", "docker", "podman", "openvz", "systemd-nspawn", "rkt", "wsl", "proot", "pouch"}

func powerScope(virt string) (host, gpu bool) {
	if slices.Contains(containerVirt, virt) {
		return false, false
	}
	return virt == "" || virt == "none", true
}

func ParseGPUWatts(out []byte) (float64, bool) {
	var w float64
	found := false
	for _, l := range strings.Split(string(out), "\n") {
		v, err := strconv.ParseFloat(strings.TrimSpace(l), 64)
		if err != nil {
			continue
		}
		w += v
		found = true
	}
	return w, found
}

type power struct {
	root   string
	exec   Exec
	prev   map[string]procfs.Energy
	prevAt time.Time
	gpuAt  time.Time
	gpuW   float64
	gpuOK  bool
}

func (p *power) gpu(now time.Time) (float64, bool) {
	if p.exec == nil {
		return 0, false
	}
	if !p.gpuAt.IsZero() && now.Sub(p.gpuAt) < gpuEvery {
		return p.gpuW, p.gpuOK
	}
	p.gpuAt = now
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := p.exec(ctx, "nvidia-smi", "--query-gpu=power.draw", "--format=csv,noheader,nounits")
	if errors.Is(err, exec.ErrNotFound) {
		p.exec = nil
	}
	p.gpuW, p.gpuOK = 0, false
	if err == nil {
		p.gpuW, p.gpuOK = ParseGPUWatts(out)
	}
	return p.gpuW, p.gpuOK
}

func (p *power) read(virt string, now time.Time) (*float64, string) {
	host, gpu := powerScope(virt)
	var w float64
	var parts []string
	if host {
		if sw, ok := procfs.ReadPowerMeter(p.root); ok {
			sw = math.Round(sw*10) / 10
			return &sw, "system"
		}
		e := procfs.ReadRAPL(p.root)
		if len(e) == 0 {
			e = procfs.ReadMSREnergy(p.root)
		}
		if cw, ok := procfs.RAPLWatts(p.prev, e, now.Sub(p.prevAt)); ok {
			w += cw
			parts = append(parts, "cpu")
		}
		p.prev, p.prevAt = e, now
	}
	if gpu {
		if gw, ok := p.gpu(now); ok {
			w += gw
			parts = append(parts, "gpu")
		}
	}
	if len(parts) == 0 {
		return nil, ""
	}
	w = math.Round(w*10) / 10
	return &w, strings.Join(parts, "+")
}
