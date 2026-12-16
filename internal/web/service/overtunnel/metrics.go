package overtunnel

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	metricsProbeTimeout = 8 * time.Second
	probeBeginMarker    = "__OVM_BEGIN__"
	probeEndMarker      = "__OVM_END__"
)

// MetricsResponse is the live monitoring snapshot of the Iran server.
type MetricsResponse struct {
	Available bool            `json:"available"`
	Reason    string          `json:"reason,omitempty"`
	SampledAt int64           `json:"sampledAt"`
	Since     int64           `json:"since,omitempty"`
	Iran      IranStatus      `json:"iran"`
	Host      HostMetrics     `json:"host"`
	Tunnels   []TunnelMetrics `json:"tunnels"`
}

// IranStatus reports the monitoring connection to the Iran server.
type IranStatus struct {
	Configured bool   `json:"configured"`
	Reachable  bool   `json:"reachable"`
	IP         string `json:"ip,omitempty"`
	SSHPort    int    `json:"sshPort,omitempty"`
	SSHUser    string `json:"sshUser,omitempty"`
	Error      string `json:"error,omitempty"`
}

// HostMetrics describes the Iran server resources shared by all tunnels.
type HostMetrics struct {
	CPUPercent      float64 `json:"cpuPercent"`
	PeakCPUPercent  float64 `json:"peakCpuPercent"`
	CPUCores        int     `json:"cpuCores"`
	Load1           float64 `json:"load1"`
	Load5           float64 `json:"load5"`
	Load15          float64 `json:"load15"`
	MemTotal        int64   `json:"memTotal"`
	MemUsed         int64   `json:"memUsed"`
	MemPercent      float64 `json:"memPercent"`
	PeakMemPercent  float64 `json:"peakMemPercent"`
	DiskTotal       int64   `json:"diskTotal"`
	DiskUsed        int64   `json:"diskUsed"`
	DiskPercent     float64 `json:"diskPercent"`
	PeakDiskPercent float64 `json:"peakDiskPercent"`
	RxSpeed         int64   `json:"rxSpeed"`
	TxSpeed         int64   `json:"txSpeed"`
	PeakRxSpeed     int64   `json:"peakRxSpeed"`
	PeakTxSpeed     int64   `json:"peakTxSpeed"`
	RxTotal         int64   `json:"rxTotal"`
	TxTotal         int64   `json:"txTotal"`
	Interface       string  `json:"interface,omitempty"`
	UptimeSeconds   int64   `json:"uptimeSeconds"`
}

// TunnelMetrics describes one Iran tunnel's live rates, persisted totals/peaks and resources.
type TunnelMetrics struct {
	ID                string  `json:"id"`
	Name              string  `json:"name,omitempty"`
	Role              string  `json:"role,omitempty"`
	Transport         string  `json:"transport,omitempty"`
	Port              string  `json:"port,omitempty"`
	Ports             string  `json:"ports,omitempty"`
	State             string  `json:"state,omitempty"`
	Active            bool    `json:"active"`
	HasRaw            bool    `json:"hasRaw"`
	RawState          string  `json:"rawState,omitempty"`
	RawActive         bool    `json:"rawActive"`
	MainPID           int     `json:"mainPid"`
	UptimeSeconds     int64   `json:"uptimeSeconds"`
	Restarts          int     `json:"restarts"`
	Tasks             int     `json:"tasks"`
	DownloadSpeed     int64   `json:"downloadSpeed"`
	UploadSpeed       int64   `json:"uploadSpeed"`
	PeakDownloadSpeed int64   `json:"peakDownloadSpeed"`
	PeakUploadSpeed   int64   `json:"peakUploadSpeed"`
	TrafficIn         int64   `json:"trafficIn"`
	TrafficOut        int64   `json:"trafficOut"`
	TrafficTotal      int64   `json:"trafficTotal"`
	TrafficAvailable  bool    `json:"trafficAvailable"`
	CPUPercent        float64 `json:"cpuPercent"`
	PeakCPUPercent    float64 `json:"peakCpuPercent"`
	MemoryBytes       int64   `json:"memoryBytes"`
	PeakMemoryBytes   int64   `json:"peakMemoryBytes"`
	DiskBytes         int64   `json:"diskBytes"`
	PeakDiskBytes     int64   `json:"peakDiskBytes"`
}

type hostLedger struct {
	PeakCPUPercent  float64 `json:"peakCpuPercent"`
	PeakMemPercent  float64 `json:"peakMemPercent"`
	PeakDiskPercent float64 `json:"peakDiskPercent"`
	PeakRxSpeed     int64   `json:"peakRxSpeed"`
	PeakTxSpeed     int64   `json:"peakTxSpeed"`
}

type tunnelLedger struct {
	TotalIn           int64   `json:"totalIn"`
	TotalOut          int64   `json:"totalOut"`
	LastCounterIn     int64   `json:"lastCounterIn"`
	LastCounterOut    int64   `json:"lastCounterOut"`
	HasCounter        bool    `json:"hasCounter"`
	PeakDownloadSpeed int64   `json:"peakDownloadSpeed"`
	PeakUploadSpeed   int64   `json:"peakUploadSpeed"`
	PeakMemoryBytes   int64   `json:"peakMemoryBytes"`
	PeakCPUPercent    float64 `json:"peakCpuPercent"`
	PeakDiskBytes     int64   `json:"peakDiskBytes"`
}

type metricsLedger struct {
	Since   int64                    `json:"since"`
	Target  string                   `json:"target,omitempty"`
	Host    hostLedger               `json:"host"`
	Tunnels map[string]*tunnelLedger `json:"tunnels"`
}

type tunnelSampleState struct {
	hasCPU     bool
	cpuNS      uint64
	hasTraffic bool
	trafficIn  int64
	trafficOut int64
}

type metricsState struct {
	loaded      bool
	ledger      metricsLedger
	lastAt      time.Time
	prevTunnels map[string]*tunnelSampleState
	hostCPUSet  bool
	hostIdle    uint64
	hostTotal   uint64
	hostNetSet  bool
	hostIface   string
	hostRx      uint64
	hostTx      uint64
}

type tunnelConf struct {
	ID        string
	Name      string
	Role      string
	Transport string
	Port      string
	Ports     string
	Unit      string
	RawUnit   string
	HasRaw    bool
	API       int
	Index     int
	DiskBytes int64
}

type systemdUnit struct {
	ID              string
	LoadState       string
	ActiveState     string
	SubState        string
	MainPID         int
	NRestarts       int
	IPAccounting    string
	IngressBytes    int64
	EgressBytes     int64
	HasIngress      bool
	HasEgress       bool
	CPUUsageNSec    uint64
	HasCPU          bool
	MemoryCurrent   int64
	HasMemory       bool
	TasksCurrent    int
	ExecMainStartUs uint64
	ActiveEnterUs   uint64
}

type iranSnapshot struct {
	cores        int
	hostCPUOK    bool
	hostCPUIdle  uint64
	hostCPUTotal uint64
	load1, load5 float64
	load15       float64
	uptime       float64
	memOK        bool
	memTotal     int64
	memAvail     int64
	diskOK       bool
	diskTotal    int64
	diskUsed     int64
	netOK        bool
	netRx, netTx uint64
	netIface     string
	confs        []tunnelConf
	systemd      map[string]*systemdUnit
	procCPU      map[int]uint64
	procRSS      map[int]int64
}

// Metrics samples the Iran server over key-only SSH and computes live rates.
func (s *Service) Metrics(ctx context.Context) MetricsResponse {
	nowFn := s.now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn()
	resp := MetricsResponse{
		Available: true,
		SampledAt: now.UnixMilli(),
		Tunnels:   []TunnelMetrics{},
	}
	if reason := s.environmentReason(); reason != "" {
		resp.Available = false
		resp.Reason = reason
		return resp
	}

	conn, configured := s.loadIranConnection()
	if !configured {
		return resp
	}
	resp.Iran = IranStatus{
		Configured: true,
		IP:         conn.IP,
		SSHPort:    conn.SSHPort,
		SSHUser:    conn.SSHUser,
	}

	s.metricsMu.Lock()
	defer s.metricsMu.Unlock()

	if s.metrics == nil {
		s.metrics = &metricsState{}
	}
	st := s.metrics
	target := conn.SSHUser + "@" + conn.IP + ":" + strconv.Itoa(conn.SSHPort)

	snap, probeErr := s.sampleIran(ctx, conn)
	if probeErr != nil {
		st.resetBaselines()
		if !st.loaded || st.ledger.Target != target {
			st.ledger = s.loadMetricsLedger(target)
			st.loaded = true
		}
		resp.Iran.Reachable = false
		resp.Iran.Error = probeErr.Error()
		resp.Since = st.ledger.Since
		return resp
	}

	if !st.loaded || st.ledger.Target != target {
		st.ledger = s.loadMetricsLedger(target)
		st.resetBaselines()
		st.loaded = true
	}

	dt := 0.0
	if !st.lastAt.IsZero() {
		if seconds := now.Sub(st.lastAt).Seconds(); seconds > 0 {
			dt = seconds
		}
	}
	cores := snap.cores
	if cores < 1 {
		cores = 1
	}
	dirty := false

	host := HostMetrics{CPUCores: cores}
	if snap.hostCPUOK && st.hostCPUSet && snap.hostCPUTotal >= st.hostTotal {
		dtTotal := snap.hostCPUTotal - st.hostTotal
		if dtTotal > 0 {
			dtIdle := uint64(0)
			if snap.hostCPUIdle >= st.hostIdle {
				dtIdle = snap.hostCPUIdle - st.hostIdle
			}
			busy := 100 * (1 - float64(dtIdle)/float64(dtTotal))
			host.CPUPercent = round2(clampFloat(busy, 0, 100))
		}
	}
	if snap.hostCPUOK {
		st.hostIdle, st.hostTotal, st.hostCPUSet = snap.hostCPUIdle, snap.hostCPUTotal, true
	}

	host.Load1, host.Load5, host.Load15 = snap.load1, snap.load5, snap.load15
	if snap.uptime > 0 {
		host.UptimeSeconds = int64(snap.uptime)
	}
	if snap.memOK {
		host.MemTotal = snap.memTotal
		host.MemUsed = snap.memTotal - snap.memAvail
		if host.MemTotal > 0 {
			host.MemPercent = round2(clampFloat(float64(host.MemUsed)/float64(host.MemTotal)*100, 0, 100))
		}
	}
	if snap.diskOK && snap.diskTotal > 0 {
		host.DiskTotal = snap.diskTotal
		host.DiskUsed = snap.diskUsed
		host.DiskPercent = round2(clampFloat(float64(host.DiskUsed)/float64(host.DiskTotal)*100, 0, 100))
	}
	if snap.netOK {
		host.Interface = snap.netIface
		host.RxTotal = int64(snap.netRx)
		host.TxTotal = int64(snap.netTx)
		if st.hostNetSet && st.hostIface == snap.netIface && dt > 0 {
			if snap.netRx >= st.hostRx {
				host.RxSpeed = int64(math.Round(float64(snap.netRx-st.hostRx) / dt))
			}
			if snap.netTx >= st.hostTx {
				host.TxSpeed = int64(math.Round(float64(snap.netTx-st.hostTx) / dt))
			}
		}
		st.hostIface, st.hostRx, st.hostTx, st.hostNetSet = snap.netIface, snap.netRx, snap.netTx, true
	} else {
		st.hostNetSet = false
	}
	updatePeak := func(value *int64, peak *int64) {
		if *value > *peak {
			*peak = *value
			dirty = true
		}
	}
	updatePeakFloat := func(value *float64, peak *float64) {
		if *value > *peak {
			*peak = *value
			dirty = true
		}
	}
	updatePeakFloat(&host.CPUPercent, &st.ledger.Host.PeakCPUPercent)
	updatePeakFloat(&host.MemPercent, &st.ledger.Host.PeakMemPercent)
	updatePeakFloat(&host.DiskPercent, &st.ledger.Host.PeakDiskPercent)
	updatePeak(&host.RxSpeed, &st.ledger.Host.PeakRxSpeed)
	updatePeak(&host.TxSpeed, &st.ledger.Host.PeakTxSpeed)
	host.PeakCPUPercent = st.ledger.Host.PeakCPUPercent
	host.PeakMemPercent = st.ledger.Host.PeakMemPercent
	host.PeakDiskPercent = st.ledger.Host.PeakDiskPercent
	host.PeakRxSpeed = st.ledger.Host.PeakRxSpeed
	host.PeakTxSpeed = st.ledger.Host.PeakTxSpeed

	confs := snap.confs
	present := make(map[string]bool, len(confs))
	for _, conf := range confs {
		present[conf.ID] = true
	}
	for id := range st.ledger.Tunnels {
		if !present[id] {
			delete(st.ledger.Tunnels, id)
			delete(st.prevTunnels, id)
			dirty = true
		}
	}

	tunnels := make([]TunnelMetrics, 0, len(confs))
	for _, conf := range confs {
		u := snap.systemd[conf.Unit]
		raw := snap.systemd[conf.RawUnit]
		tm := TunnelMetrics{
			ID:        conf.ID,
			Name:      conf.Name,
			Role:      conf.Role,
			Transport: conf.Transport,
			Port:      conf.Port,
			Ports:     conf.Ports,
			HasRaw:    conf.HasRaw,
		}
		if tm.Name == "" {
			tm.Name = conf.ID
		}
		if u != nil {
			tm.State = u.ActiveState
			tm.Active = strings.EqualFold(u.ActiveState, "active")
			tm.MainPID = u.MainPID
			tm.Restarts = u.NRestarts
			tm.Tasks = u.TasksCurrent
			if tm.Active && u.ExecMainStartUs > 0 && host.UptimeSeconds > 0 {
				startSec := float64(u.ExecMainStartUs) / 1e6
				if up := float64(host.UptimeSeconds) - startSec; up > 0 {
					tm.UptimeSeconds = int64(up)
				}
			}
		}
		if conf.HasRaw && raw != nil {
			tm.RawState = raw.ActiveState
			tm.RawActive = strings.EqualFold(raw.ActiveState, "active")
			tm.Restarts += raw.NRestarts
			tm.Tasks += raw.TasksCurrent
		}

		led := st.ledger.Tunnels[conf.ID]
		if led == nil {
			led = &tunnelLedger{}
			st.ledger.Tunnels[conf.ID] = led
		}
		rt := st.prevTunnels[conf.ID]
		if rt == nil {
			rt = &tunnelSampleState{}
			st.prevTunnels[conf.ID] = rt
		}

		cpuNS, hasCPU := uint64(0), false
		if u != nil && u.HasCPU {
			cpuNS += u.CPUUsageNSec
			hasCPU = true
		}
		if conf.HasRaw && raw != nil && raw.HasCPU {
			cpuNS += raw.CPUUsageNSec
			hasCPU = true
		}
		if !hasCPU {
			if ns, ok := snap.procCPU[tm.MainPID]; ok {
				cpuNS, hasCPU = ns, true
			}
			if conf.HasRaw && raw != nil {
				if ns, ok := snap.procCPU[raw.MainPID]; ok {
					cpuNS += ns
					hasCPU = true
				}
			}
		}
		if hasCPU {
			if rt.hasCPU && dt > 0 && cpuNS >= rt.cpuNS {
				usedCores := float64(cpuNS-rt.cpuNS) / float64(dt) / 1e9
				tm.CPUPercent = round2(clampFloat(usedCores/float64(cores)*100, 0, 100))
			}
			rt.cpuNS, rt.hasCPU = cpuNS, true
		} else {
			rt.hasCPU = false
		}
		if tm.CPUPercent > led.PeakCPUPercent {
			led.PeakCPUPercent = tm.CPUPercent
			dirty = true
		}
		tm.PeakCPUPercent = led.PeakCPUPercent

		tm.MemoryBytes = tunnelMemoryBytes(snap.procRSS, tm.MainPID, rawPID(conf, raw), u, raw)
		updatePeak(&tm.MemoryBytes, &led.PeakMemoryBytes)
		tm.PeakMemoryBytes = led.PeakMemoryBytes

		tm.DiskBytes = conf.DiskBytes
		updatePeak(&tm.DiskBytes, &led.PeakDiskBytes)
		tm.PeakDiskBytes = led.PeakDiskBytes

		liveTraffic := false
		if u != nil && u.HasIngress && u.HasEgress &&
			(u.IPAccounting == "" || strings.EqualFold(u.IPAccounting, "yes")) {
			liveTraffic = true
			curIn, curOut := u.IngressBytes, u.EgressBytes
			var deltaIn, deltaOut int64
			if led.HasCounter {
				deltaIn = curIn - led.LastCounterIn
				if deltaIn < 0 {
					deltaIn = curIn
				}
				deltaOut = curOut - led.LastCounterOut
				if deltaOut < 0 {
					deltaOut = curOut
				}
			} else {
				deltaIn, deltaOut = curIn, curOut
			}
			if deltaIn < 0 {
				deltaIn = 0
			}
			if deltaOut < 0 {
				deltaOut = 0
			}
			if deltaIn != 0 || deltaOut != 0 || !led.HasCounter {
				led.TotalIn += deltaIn
				led.TotalOut += deltaOut
				led.LastCounterIn = curIn
				led.LastCounterOut = curOut
				led.HasCounter = true
				dirty = true
			}
			if rt.hasTraffic && dt > 0 {
				if curIn >= rt.trafficIn {
					tm.DownloadSpeed = int64(math.Round(float64(curIn-rt.trafficIn) / dt))
				}
				if curOut >= rt.trafficOut {
					tm.UploadSpeed = int64(math.Round(float64(curOut-rt.trafficOut) / dt))
				}
			}
			rt.trafficIn, rt.trafficOut, rt.hasTraffic = curIn, curOut, true
		} else {
			rt.hasTraffic = false
		}
		tm.TrafficAvailable = liveTraffic
		tm.TrafficIn = led.TotalIn
		tm.TrafficOut = led.TotalOut
		tm.TrafficTotal = led.TotalIn + led.TotalOut
		updatePeak(&tm.DownloadSpeed, &led.PeakDownloadSpeed)
		updatePeak(&tm.UploadSpeed, &led.PeakUploadSpeed)
		tm.PeakDownloadSpeed = led.PeakDownloadSpeed
		tm.PeakUploadSpeed = led.PeakUploadSpeed

		tunnels = append(tunnels, tm)
	}

	if st.lastAt.IsZero() {
		st.lastAt = now
	} else if dt > 0 {
		st.lastAt = now
	}
	if st.ledger.Since == 0 {
		st.ledger.Since = now.UnixMilli()
		dirty = true
	}
	if st.ledger.Target == "" {
		st.ledger.Target = target
		dirty = true
	}
	if dirty {
		s.saveMetricsLedger(st.ledger)
	}

	resp.SampledAt = now.UnixMilli()
	resp.Since = st.ledger.Since
	resp.Iran.Reachable = true
	resp.Host = host
	resp.Tunnels = tunnels
	return resp
}

func (st *metricsState) resetBaselines() {
	st.prevTunnels = map[string]*tunnelSampleState{}
	st.hostCPUSet = false
	st.hostNetSet = false
	st.lastAt = time.Time{}
}

func (s *Service) sampleIran(ctx context.Context, conn iranConnection) (iranSnapshot, error) {
	if !s.fileExists(s.iranKeyPath) {
		return iranSnapshot{}, errors.New("monitoring key is missing; reconnect the Iran server")
	}
	if s.exec == nil {
		return iranSnapshot{}, errors.New("SSH client is unavailable on the panel server")
	}
	args := []string{
		"-i", s.iranKeyPath,
		"-p", strconv.Itoa(conn.SSHPort),
		"-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=no",
		"-o", "UserKnownHostsFile=/dev/null",
		"-o", "PasswordAuthentication=no",
		"-o", "IdentitiesOnly=yes",
		"-o", "ConnectTimeout=5",
		"-o", "ServerAliveInterval=5",
		"-o", "ServerAliveCountMax=2",
		"-o", "LogLevel=ERROR",
		conn.SSHUser + "@" + conn.IP,
		metricsProbeScript,
	}
	stdout, stderr, err := s.exec(ctx, "ssh", args, nil, metricsProbeTimeout, nil)
	payload, found := extractProbePayload(stdout)
	if !found {
		if err != nil || strings.TrimSpace(stderr) != "" {
			return iranSnapshot{}, errors.New(probeErrorText(stderr, stdout, err))
		}
		return iranSnapshot{}, errors.New("unexpected monitoring response from the Iran server")
	}
	snap, parseErr := parseIranProbe(payload)
	if parseErr != nil {
		return iranSnapshot{}, parseErr
	}
	return snap, nil
}

func probeErrorText(stderr, stdout string, err error) string {
	msg := strings.TrimSpace(stripANSI(stderr))
	if msg == "" && err != nil {
		msg = err.Error()
	}
	if msg == "" {
		msg = strings.TrimSpace(stripANSI(stdout))
	}
	if msg == "" {
		msg = "unexpected monitoring response from the Iran server"
	}
	if idx := strings.IndexByte(msg, '\n'); idx > 0 {
		msg = strings.TrimSpace(msg[:idx])
	}
	if len(msg) > 240 {
		msg = msg[:240]
	}
	return msg
}

func extractProbePayload(raw string) (string, bool) {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	start := strings.Index(raw, probeBeginMarker)
	if start < 0 {
		return "", false
	}
	rest := raw[start+len(probeBeginMarker):]
	end := strings.Index(rest, probeEndMarker)
	if end < 0 {
		return "", false
	}
	return strings.Trim(rest[:end], "\n"), true
}

type iranProbeSection struct {
	key  string
	args []string
	body string
}

func splitIranProbeSections(payload string) []iranProbeSection {
	var sections []iranProbeSection
	var cur *iranProbeSection
	var body strings.Builder
	flush := func() {
		if cur == nil {
			return
		}
		cur.body = strings.TrimRight(body.String(), "\n")
		sections = append(sections, *cur)
		cur = nil
		body.Reset()
	}
	for _, raw := range strings.Split(payload, "\n") {
		line := strings.TrimRight(raw, "\r")
		if strings.HasPrefix(line, "@@") {
			flush()
			parts := strings.Split(line[2:], "\t")
			sec := iranProbeSection{key: strings.TrimSpace(parts[0])}
			if len(parts) > 1 {
				sec.args = parts[1:]
			}
			cur = &sec
			continue
		}
		if cur != nil {
			body.WriteString(line)
			body.WriteString("\n")
		}
	}
	flush()
	return sections
}

func parseIranProbe(payload string) (iranSnapshot, error) {
	snap := iranSnapshot{
		systemd: map[string]*systemdUnit{},
		procCPU: map[int]uint64{},
		procRSS: map[int]int64{},
	}
	sections := splitIranProbeSections(payload)
	if len(sections) == 0 {
		return snap, errors.New("empty monitoring response from the Iran server")
	}
	devs := map[string][2]uint64{}
	route := ""
	for _, sec := range sections {
		switch sec.key {
		case "HOSTSTAT":
			if idle, total, ok := parseHostCPUStat(sec.body); ok {
				snap.hostCPUOK = true
				snap.hostCPUIdle = idle
				snap.hostCPUTotal = total
			}
		case "HOSTLOAD":
			snap.load1, snap.load5, snap.load15 = parseHostLoad(sec.body)
		case "HOSTUPTIME":
			snap.uptime = parseHostUptime(sec.body)
		case "HOSTMEM":
			if total, avail, ok := parseHostMem(sec.body); ok {
				snap.memOK = true
				snap.memTotal = total
				snap.memAvail = avail
			}
		case "HOSTDEV":
			devs = parseNetDev(sec.body)
		case "HOSTROUTE":
			route = sec.body
		case "HOSTDF":
			if totalKB, availKB, ok := parseDiskDF(sec.body); ok {
				snap.diskOK = true
				snap.diskTotal = totalKB * 1024
				used := totalKB - availKB
				if used < 0 {
					used = 0
				}
				snap.diskUsed = used * 1024
			}
		case "CORES":
			if n, err := strconv.Atoi(strings.TrimSpace(sec.body)); err == nil && n > 0 {
				snap.cores = n
			}
		case "TUNNEL":
			if len(sec.args) == 0 {
				continue
			}
			id := sec.args[0]
			diskBytes := int64(0)
			if len(sec.args) > 1 {
				if n, err := strconv.ParseInt(sec.args[1], 10, 64); err == nil && n > 0 {
					diskBytes = n
				}
			}
			hasRawFile := len(sec.args) > 2 && sec.args[2] == "1"
			if conf, ok := tunnelConfFromProbe(id, sec.body, diskBytes, hasRawFile); ok {
				snap.confs = append(snap.confs, conf)
			}
		case "SYSTEMD":
			snap.systemd = parseSystemdShow(sec.body)
		case "PIDSTAT":
			if len(sec.args) == 0 {
				continue
			}
			pid, err := strconv.Atoi(sec.args[0])
			if err != nil || pid <= 0 {
				continue
			}
			if ns, ok := parseProcessCPUStat(sec.body); ok {
				snap.procCPU[pid] = ns
			}
		case "PIDRSS":
			if len(sec.args) == 0 {
				continue
			}
			pid, err := strconv.Atoi(sec.args[0])
			if err != nil || pid <= 0 {
				continue
			}
			kb, err := strconv.ParseInt(strings.TrimSpace(sec.body), 10, 64)
			if err == nil && kb >= 0 {
				snap.procRSS[pid] = kb * 1024
			}
		}
	}
	sort.Slice(snap.confs, func(i, j int) bool { return snap.confs[i].Index < snap.confs[j].Index })
	if len(devs) > 0 {
		if iface := netDefaultIface(route, devs); iface != "" {
			snap.netOK = true
			snap.netIface = iface
			snap.netRx = devs[iface][0]
			snap.netTx = devs[iface][1]
		}
	}
	return snap, nil
}

func parseHostCPUStat(text string) (idle, total uint64, ok bool) {
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		fields := strings.Fields(line)[1:]
		if len(fields) < 4 {
			return 0, 0, false
		}
		values := make([]uint64, 0, 8)
		for i := 0; i < len(fields) && i < 8; i++ {
			v, err := strconv.ParseUint(fields[i], 10, 64)
			if err != nil {
				return 0, 0, false
			}
			values = append(values, v)
			total += v
		}
		idle = values[3]
		if len(values) > 4 {
			idle += values[4]
		}
		return idle, total, true
	}
	return 0, 0, false
}

func parseHostLoad(text string) (l1, l5, l15 float64) {
	fields := strings.Fields(text)
	for i, dst := range []*float64{&l1, &l5, &l15} {
		if i >= len(fields) {
			break
		}
		if v, err := strconv.ParseFloat(fields[i], 64); err == nil {
			*dst = v
		}
	}
	return l1, l5, l15
}

func parseHostUptime(text string) float64 {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return 0
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || v < 0 {
		return 0
	}
	return v
}

func parseHostMem(text string) (total, available int64, ok bool) {
	values := map[string]int64{}
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		key := strings.TrimSuffix(fields[0], ":")
		v, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || v < 0 {
			continue
		}
		values[key] = v * 1024
	}
	total = values["MemTotal"]
	if total <= 0 {
		return 0, 0, false
	}
	avail, hasAvail := values["MemAvailable"]
	if !hasAvail {
		avail = values["MemFree"] + values["Buffers"] + values["Cached"]
	}
	if avail < 0 {
		avail = 0
	}
	if avail > total {
		avail = total
	}
	return total, avail, true
}

func parseNetDev(text string) map[string][2]uint64 {
	devs := map[string][2]uint64{}
	for i, line := range strings.Split(text, "\n") {
		if i < 2 {
			continue
		}
		idx := strings.Index(line, ":")
		if idx < 0 {
			continue
		}
		name := strings.TrimSpace(line[:idx])
		fields := strings.Fields(line[idx+1:])
		if len(fields) < 16 {
			continue
		}
		rxBytes, err1 := strconv.ParseUint(fields[0], 10, 64)
		txBytes, err2 := strconv.ParseUint(fields[8], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		devs[name] = [2]uint64{rxBytes, txBytes}
	}
	return devs
}

func netDefaultIface(route string, devs map[string][2]uint64) string {
	iface := ""
	if route != "" {
		for i, line := range strings.Split(route, "\n") {
			if i == 0 {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) >= 2 && fields[1] == "00000000" {
				if _, exists := devs[fields[0]]; exists {
					iface = fields[0]
					break
				}
			}
		}
	}
	if iface == "" {
		var candidates []string
		for name := range devs {
			if name == "lo" ||
				strings.HasPrefix(name, "docker") ||
				strings.HasPrefix(name, "veth") ||
				strings.HasPrefix(name, "br-") ||
				strings.HasPrefix(name, "tun") ||
				strings.HasPrefix(name, "tap") {
				continue
			}
			candidates = append(candidates, name)
		}
		sort.Strings(candidates)
		if len(candidates) > 0 {
			iface = candidates[0]
		}
	}
	return iface
}

func parseDiskDF(text string) (totalKB, availKB int64, ok bool) {
	fields := strings.Fields(text)
	if len(fields) < 2 {
		return 0, 0, false
	}
	totalKB, err1 := strconv.ParseInt(fields[0], 10, 64)
	availKB, err2 := strconv.ParseInt(fields[1], 10, 64)
	if err1 != nil || err2 != nil || totalKB <= 0 {
		return 0, 0, false
	}
	if availKB < 0 {
		availKB = 0
	}
	if availKB > totalKB {
		availKB = totalKB
	}
	return totalKB, availKB, true
}

func parseTunnelEnv(text string) map[string]string {
	env := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		env[strings.TrimSpace(key)] = strings.Trim(strings.TrimSpace(value), `"'`)
	}
	return env
}

func tunnelConfFromProbe(id, envText string, diskBytes int64, hasRawFile bool) (tunnelConf, bool) {
	if !tunnelIDRe.MatchString(id) {
		return tunnelConf{}, false
	}
	index := 1
	if id != "main" {
		n, err := strconv.Atoi(strings.TrimPrefix(id, "t"))
		if err != nil || n < 2 {
			return tunnelConf{}, false
		}
		index = n
	}
	env := parseTunnelEnv(envText)
	role := strings.ToLower(strings.TrimSpace(env["ROLE"]))
	if role != "iran" {
		return tunnelConf{}, false
	}
	svc := env["SVC"]
	if svc == "" {
		if id == "main" {
			svc = "overtun"
		} else {
			svc = "overtun-" + id
		}
	}
	rawSvc := env["RAWSVC"]
	if rawSvc == "" {
		if id == "main" {
			rawSvc = "overtun-raw"
		} else {
			rawSvc = "overtun-raw-" + id
		}
	}
	transport := strings.TrimSpace(env["TRANSPORT"])
	hasRaw := env["RAWSVC"] != "" || strings.EqualFold(transport, "faketcp") || hasRawFile
	apiPort := 0
	if rawPort := strings.TrimSpace(env["API"]); rawPort != "" {
		if parsed, err := strconv.Atoi(rawPort); err == nil && parsed > 0 && parsed <= 65535 {
			apiPort = parsed
		}
	}
	if apiPort == 0 {
		apiPort = 7500 + index - 1
	}
	name := strings.TrimSpace(env["NAME"])
	if name == "" {
		name = id
	}
	return tunnelConf{
		ID:        id,
		Name:      name,
		Role:      role,
		Transport: transport,
		Port:      strings.TrimSpace(env["TPORT"]),
		Ports:     strings.TrimSpace(env["PORTS"]),
		Unit:      svc,
		RawUnit:   rawSvc,
		HasRaw:    hasRaw,
		API:       apiPort,
		Index:     index,
		DiskBytes: diskBytes,
	}, true
}

func parseProcessCPUStat(text string) (uint64, bool) {
	idx := strings.LastIndex(text, ")")
	if idx < 0 {
		return 0, false
	}
	fields := strings.Fields(text[idx+1:])
	if len(fields) < 13 {
		return 0, false
	}
	utime, err1 := strconv.ParseUint(fields[11], 10, 64)
	stime, err2 := strconv.ParseUint(fields[12], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	// Linux exposes utime/stime in 100 Hz clock ticks (USER_HZ=100).
	return (utime + stime) * 10_000_000, true
}

func tunnelMemoryBytes(procRSS map[int]int64, mainPID, rawPID int, u, raw *systemdUnit) int64 {
	var total int64
	found := false
	if rss, ok := procRSS[mainPID]; ok && mainPID > 0 {
		total += rss
		found = true
	}
	if rawPID > 0 {
		if rss, ok := procRSS[rawPID]; ok {
			total += rss
			found = true
		}
	}
	if found {
		return total
	}
	if u != nil && u.HasMemory {
		total += u.MemoryCurrent
		found = true
	}
	if raw != nil && raw.HasMemory {
		total += raw.MemoryCurrent
		found = true
	}
	if !found {
		return 0
	}
	return total
}

func rawPID(conf tunnelConf, raw *systemdUnit) int {
	if !conf.HasRaw || raw == nil {
		return 0
	}
	return raw.MainPID
}

func (s *Service) loadMetricsLedger(target string) metricsLedger {
	led := metricsLedger{Target: target, Tunnels: map[string]*tunnelLedger{}}
	if s.metricsPath == "" {
		return led
	}
	data, err := os.ReadFile(s.metricsPath)
	if err != nil {
		return led
	}
	var loaded metricsLedger
	if err := json.Unmarshal(data, &loaded); err != nil {
		return led
	}
	if loaded.Target != target {
		return led
	}
	if loaded.Tunnels == nil {
		loaded.Tunnels = map[string]*tunnelLedger{}
	}
	for id, entry := range loaded.Tunnels {
		if entry == nil {
			delete(loaded.Tunnels, id)
		}
	}
	return loaded
}

func (s *Service) saveMetricsLedger(led metricsLedger) {
	if s.metricsPath == "" {
		return
	}
	data, err := json.Marshal(led)
	if err != nil {
		return
	}
	_ = writePrivateFile(s.metricsPath, data)
}

func parseSystemdShow(output string) map[string]*systemdUnit {
	units := map[string]*systemdUnit{}
	var cur *systemdUnit
	flush := func() {
		if cur == nil || cur.ID == "" {
			return
		}
		key := strings.TrimSuffix(cur.ID, ".service")
		units[key] = cur
	}
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			flush()
			cur = nil
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if key == "Id" {
			flush()
			cur = &systemdUnit{ID: value}
			continue
		}
		if cur == nil {
			continue
		}
		switch key {
		case "LoadState":
			cur.LoadState = value
		case "ActiveState":
			cur.ActiveState = value
		case "SubState":
			cur.SubState = value
		case "MainPID":
			if n, err := strconv.Atoi(value); err == nil {
				cur.MainPID = n
			}
		case "NRestarts":
			if n, err := strconv.Atoi(value); err == nil {
				cur.NRestarts = n
			}
		case "IPAccounting":
			cur.IPAccounting = value
		case "IPIngressBytes":
			if n, ok := parseUnsigned(value); ok {
				cur.IngressBytes = int64(n)
				cur.HasIngress = true
			}
		case "IPEgressBytes":
			if n, ok := parseUnsigned(value); ok {
				cur.EgressBytes = int64(n)
				cur.HasEgress = true
			}
		case "CPUUsageNSec":
			if n, ok := parseUnsigned(value); ok {
				cur.CPUUsageNSec = n
				cur.HasCPU = true
			}
		case "MemoryCurrent":
			if n, ok := parseUnsigned(value); ok {
				cur.MemoryCurrent = int64(n)
				cur.HasMemory = true
			}
		case "TasksCurrent":
			if n, err := strconv.Atoi(value); err == nil {
				cur.TasksCurrent = n
			}
		case "ExecMainStartTimestampMonotonic":
			if n, ok := parseUnsigned(value); ok {
				cur.ExecMainStartUs = n
			}
		case "ActiveEnterTimestampMonotonic":
			if n, ok := parseUnsigned(value); ok {
				cur.ActiveEnterUs = n
			}
		}
	}
	flush()
	return units
}

func parseUnsigned(value string) (uint64, bool) {
	value = strings.TrimSpace(value)
	if value == "" || strings.HasPrefix(value, "[") || value == "infinity" {
		return 0, false
	}
	n, err := strconv.ParseUint(value, 10, 64)
	if err != nil || n >= 1<<63 {
		return 0, false
	}
	return n, true
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func clampFloat(v, low, high float64) float64 {
	if v < low {
		return low
	}
	if v > high {
		return high
	}
	return v
}
