// Package agent produces the JSON line stream the hub reads over SSH.
package agent

import (
	"context"
	"encoding/json"
	"io"
	"time"

	"github.com/2junhee07/Server_Management/internal/agent/procfs"
	"github.com/2junhee07/Server_Management/internal/proto"
)

type Source interface {
	SysInfo() (proto.SysInfo, error)
	Sample() (proto.Sample, error)
}

type procSource struct {
	root    string
	prevCPU procfs.CPUTimes
	hasPrev bool
}

// NewProcSource reads from /proc under root ("" = real system).
// Not safe for concurrent use.
func NewProcSource(root string) Source { return &procSource{root: root} }

func (p *procSource) SysInfo() (proto.SysInfo, error) { return procfs.ReadSysInfo(p.root) }

func (p *procSource) Sample() (proto.Sample, error) {
	s := proto.Sample{TS: time.Now().Unix(), Disks: []proto.Disk{}}
	cpu, err := procfs.ReadCPU(p.root)
	if err != nil {
		return s, err
	}
	if p.hasPrev {
		s.CPUPct = procfs.CPUPercent(p.prevCPU, cpu)
	}
	p.prevCPU, p.hasPrev = cpu, true

	if s.MemUsed, s.MemTotal, err = procfs.ReadMem(p.root); err != nil {
		return s, err
	}
	if s.NetRx, s.NetTx, err = procfs.ReadNet(p.root); err != nil {
		return s, err
	}
	if s.Load, err = procfs.ReadLoad(p.root); err != nil {
		return s, err
	}
	if s.UptimeS, err = procfs.ReadUptime(p.root); err != nil {
		return s, err
	}
	mounts, err := procfs.ReadMounts(p.root)
	if err != nil {
		return s, err
	}
	for _, m := range mounts {
		used, total, err := procfs.DiskUsage(p.root + m.Path)
		if err != nil || total == 0 {
			continue
		}
		s.Disks = append(s.Disks, proto.Disk{Mount: m.Path, Used: used, Total: total})
	}
	return s, nil
}

// Stream writes a sysinfo line, then a sample line every interval until ctx
// is done (returns nil) or a write fails (returns that error).
func Stream(ctx context.Context, w io.Writer, src Source, every time.Duration) error {
	enc := json.NewEncoder(w)
	// Best-effort: a partial/zero SysInfo must not stop sample monitoring.
	sys, _ := src.SysInfo()
	if err := enc.Encode(proto.Line{Type: "sysinfo", Sys: &sys}); err != nil {
		return err
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			s, err := src.Sample()
			if err != nil {
				continue
			}
			if err := enc.Encode(proto.Line{Type: "sample", Sample: &s}); err != nil {
				return err
			}
		}
	}
}
