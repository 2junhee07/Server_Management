package proto

type SysInfo struct {
	OS       string `json:"os"`
	Kernel   string `json:"kernel"`
	Hostname string `json:"hostname"`
	CPUModel string `json:"cpu_model"`
	Cores    int    `json:"cores"`
	Virt     string `json:"virt"`
}

type Disk struct {
	Mount string `json:"mount"`
	Used  uint64 `json:"used"`
	Total uint64 `json:"total"`
}

type Sample struct {
	TS       int64      `json:"ts"`
	CPUPct   float64    `json:"cpu_pct"`
	MemUsed  uint64     `json:"mem_used"`
	MemTotal uint64     `json:"mem_total"`
	Disks    []Disk     `json:"disks"`
	NetRx    uint64     `json:"net_rx"`
	NetTx    uint64     `json:"net_tx"`
	Load     [3]float64 `json:"load"`
	UptimeS  uint64     `json:"uptime_s"`
	PowerW   *float64   `json:"power_w,omitempty"`
	PowerSrc string     `json:"power_src,omitempty"`
}

type Line struct {
	Type   string   `json:"type"`
	Sys    *SysInfo `json:"sys,omitempty"`
	Sample *Sample  `json:"sample,omitempty"`
}

type Container struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Image  string `json:"image"`
	State  string `json:"state"`
	Status string `json:"status"`
	Ports  string `json:"ports"`
}

type Port struct {
	Proto   string `json:"proto"`
	Addr    string `json:"addr"`
	Port    int    `json:"port"`
	Process string `json:"process"`
}

type Proc struct {
	PID    int     `json:"pid"`
	Name   string  `json:"name"`
	CPUPct float64 `json:"cpu_pct"`
	RSS    uint64  `json:"rss"`
}

type Inventory struct {
	Containers    []Container `json:"containers"`
	ContainersErr string      `json:"containers_err"`
	Services      []string    `json:"services"`
	ServicesErr   string      `json:"services_err"`
	Ports         []Port      `json:"ports"`
	PortsErr      string      `json:"ports_err"`
	Procs         []Proc      `json:"procs"`
	ProcsErr      string      `json:"procs_err"`
}
