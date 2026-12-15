package overtunnel

import (
	"context"
	"encoding/json"
	"io/fs"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	metricsSystemdTimeout = 5 * time.Second
	metricsAdminTimeout   = 350 * time.Millisecond
	metricsMaxWalkEntries = 4096
)

var metricsExtraTunnelRe = regexp.MustCompile(`^t([2-9]|1[0-9]|20)$`)

// MetricsResponse is the live monitoring snapshot returned to the panel.
type MetricsResponse struct {
	Available bool            `json:"available"`
	Reason    string          `json:"reason,omitempty"`
	SampledAt int64           `json:"sampledAt"`
	Since     int64           `json:"since,omitempty"`
	Host      HostMetrics     `json:"host"`
	Tunnels   []TunnelMetrics `json:"tunnels"`
}

// HostMetrics describes the panel host resources shared by all tunnels.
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

// TunnelMetrics describes one tunnel's live rates, persisted totals/peaks and resources.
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
	ProxiesKnown      bool    `json:"proxiesKnown"`
	ProxiesOnline     int     `json:"proxiesOnline"`
	ProxiesTotal      int     `json:"proxiesTotal"`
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
	Dir       string
	API       int
	Index     int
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

// Metrics samples per-tunnel and host metrics without touching the system.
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

	s.metricsMu.Lock()
	defer s.metricsMu.Unlock()

	if s.metrics == nil {
		s.metrics = &metricsState{}
	}
	st := s.metrics
	if !st.loaded {
		st.ledger = s.loadMetricsLedger()
		st.prevTunnels = map[string]*tunnelSampleState{}
		st.loaded = true
	}

	dt := 0.0
	if !st.lastAt.IsZero() {
		if seconds := now.Sub(st.lastAt).Seconds(); seconds > 0 {
			dt = seconds
		}
	}
	cores := runtime.NumCPU()
	if cores < 1 {
		cores = 1
	}
	dirty := false

	// Host metrics.
	host := HostMetrics{CPUCores: cores}
	idle, total, cpuOK := s.readHostCPU()
	if cpuOK && st.hostCPUSet && total >= st.hostTotal {
		dtTotal := total - st.hostTotal
		if dtTotal > 0 {
			dtIdle := uint64(0)
			if idle >= st.hostIdle {
				dtIdle = idle - st.hostIdle
			}
			busy := 100 * (1 - float64(dtIdle)/float64(dtTotal))
			host.CPUPercent = round2(clampFloat(busy, 0, 100))
		}
	}
	if cpuOK {
		st.hostIdle, st.hostTotal, st.hostCPUSet = idle, total, true
	}

	host.Load1, host.Load5, host.Load15 = s.readHostLoad()
	host.UptimeSeconds = s.readHostUptime()
	if totalMem, avail, ok := s.readHostMem(); ok {
		host.MemTotal = totalMem
		host.MemUsed = totalMem - avail
		if host.MemTotal > 0 {
			host.MemPercent = round2(clampFloat(float64(host.MemUsed)/float64(host.MemTotal)*100, 0, 100))
		}
	}
	if s.statDisk != nil {
		if diskTotal, diskUsed, err := s.statDisk("/"); err == nil && diskTotal > 0 {
			host.DiskTotal = int64(diskTotal)
			host.DiskUsed = int64(diskUsed)
			host.DiskPercent = round2(clampFloat(float64(diskUsed)/float64(diskTotal)*100, 0, 100))
		}
	}
	if rx, tx, iface, ok := s.readHostNet(); ok {
		host.Interface = iface
		host.RxTotal = int64(rx)
		host.TxTotal = int64(tx)
		if st.hostNetSet && st.hostIface == iface && dt > 0 {
			if rx >= st.hostRx {
				host.RxSpeed = int64(math.Round(float64(rx-st.hostRx) / dt))
			}
			if tx >= st.hostTx {
				host.TxSpeed = int64(math.Round(float64(tx-st.hostTx) / dt))
			}
		}
		st.hostIface, st.hostRx, st.hostTx, st.hostNetSet = iface, rx, tx, true
	} else {
		st.hostNetSet = false
	}
	if host.CPUPercent > st.ledger.Host.PeakCPUPercent {
		st.ledger.Host.PeakCPUPercent = host.CPUPercent
		dirty = true
	}
	if host.MemPercent > st.ledger.Host.PeakMemPercent {
		st.ledger.Host.PeakMemPercent = host.MemPercent
		dirty = true
	}
	if host.DiskPercent > st.ledger.Host.PeakDiskPercent {
		st.ledger.Host.PeakDiskPercent = host.DiskPercent
		dirty = true
	}
	if host.RxSpeed > st.ledger.Host.PeakRxSpeed {
		st.ledger.Host.PeakRxSpeed = host.RxSpeed
		dirty = true
	}
	if host.TxSpeed > st.ledger.Host.PeakTxSpeed {
		st.ledger.Host.PeakTxSpeed = host.TxSpeed
		dirty = true
	}
	host.PeakCPUPercent = st.ledger.Host.PeakCPUPercent
	host.PeakMemPercent = st.ledger.Host.PeakMemPercent
	host.PeakDiskPercent = st.ledger.Host.PeakDiskPercent
	host.PeakRxSpeed = st.ledger.Host.PeakRxSpeed
	host.PeakTxSpeed = st.ledger.Host.PeakTxSpeed

	// Tunnel metadata and systemd state.
	confs := s.scanTunnelConf()
	unitsToQuery := make([]string, 0, len(confs)*2)
	for _, conf := range confs {
		unitsToQuery = append(unitsToQuery, conf.Unit)
		if conf.HasRaw && conf.RawUnit != "" {
			unitsToQuery = append(unitsToQuery, conf.RawUnit)
		}
	}
	systemd := s.systemdShow(ctx, unitsToQuery)

	type adminProbeResult struct {
		online int
		total  int
		ok     bool
	}
	adminResults := make([]adminProbeResult, len(confs))
	if s.probeAdmin != nil {
		var wg sync.WaitGroup
		for i := range confs {
			conf := confs[i]
			if conf.Role != "kharej" || conf.API <= 0 {
				continue
			}
			u := systemd[conf.Unit]
			if u == nil || !strings.EqualFold(u.ActiveState, "active") {
				continue
			}
			wg.Add(1)
			go func(idx, port int) {
				defer wg.Done()
				online, total, ok := s.probeAdmin(ctx, port)
				adminResults[idx] = adminProbeResult{online: online, total: total, ok: ok}
			}(i, conf.API)
		}
		wg.Wait()
	}

	// Drop ledger entries for tunnels that no longer exist.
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
	for i, conf := range confs {
		u := systemd[conf.Unit]
		raw := systemd[conf.RawUnit]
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

		// CPU (systemd cgroup counter, with /proc fallback).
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
			if ns, ok := s.readProcessCPU(tm.MainPID); ok {
				cpuNS, hasCPU = ns, true
			}
			if conf.HasRaw && raw != nil {
				if ns, ok := s.readProcessCPU(raw.MainPID); ok {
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

		// Memory: sum VmRSS of the main/raw processes, falling back to cgroup memory.
		memBytes, _ := s.readTunnelMemory(tm.MainPID, rawPID(conf, raw), u, raw)
		tm.MemoryBytes = memBytes
		if memBytes > led.PeakMemoryBytes {
			led.PeakMemoryBytes = memBytes
			dirty = true
		}
		tm.PeakMemoryBytes = led.PeakMemoryBytes

		// Disk footprint of the tunnel configuration/data directory.
		tm.DiskBytes = tunnelDiskBytes(conf.Dir, conf.ID == "main")
		if tm.DiskBytes > led.PeakDiskBytes {
			led.PeakDiskBytes = tm.DiskBytes
			dirty = true
		}
		tm.PeakDiskBytes = led.PeakDiskBytes

		// Traffic accounting (systemd IPAccounting on the tunnel service).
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
		if tm.DownloadSpeed > led.PeakDownloadSpeed {
			led.PeakDownloadSpeed = tm.DownloadSpeed
			dirty = true
		}
		if tm.UploadSpeed > led.PeakUploadSpeed {
			led.PeakUploadSpeed = tm.UploadSpeed
			dirty = true
		}
		tm.PeakDownloadSpeed = led.PeakDownloadSpeed
		tm.PeakUploadSpeed = led.PeakUploadSpeed

		res := adminResults[i]
		if res.ok {
			tm.ProxiesKnown = true
			tm.ProxiesOnline = res.online
			tm.ProxiesTotal = res.total
		}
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
	if dirty {
		s.saveMetricsLedger(st.ledger)
	}

	resp.SampledAt = now.UnixMilli()
	resp.Since = st.ledger.Since
	resp.Host = host
	resp.Tunnels = tunnels
	return resp
}

func rawPID(conf tunnelConf, raw *systemdUnit) int {
	if !conf.HasRaw || raw == nil {
		return 0
	}
	return raw.MainPID
}

func (s *Service) loadMetricsLedger() metricsLedger {
	led := metricsLedger{Tunnels: map[string]*tunnelLedger{}}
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
	dir := filepath.Dir(s.metricsPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	file, err := os.CreateTemp(dir, ".overtun-metrics-*.tmp")
	if err != nil {
		return
	}
	name := file.Name()
	defer os.Remove(name)
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		return
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return
	}
	if err := file.Close(); err != nil {
		return
	}
	_ = os.Rename(name, s.metricsPath)
}

func (s *Service) scanTunnelConf() []tunnelConf {
	base := s.confDir
	if base == "" {
		return nil
	}
	var confs []tunnelConf
	mainDir := base
	if conf, ok := s.readTunnelConf("main", mainDir, 1); ok {
		confs = append(confs, conf)
	}
	extraRoot := filepath.Join(base, "tunnels")
	entries, err := os.ReadDir(extraRoot)
	if err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			match := metricsExtraTunnelRe.FindStringSubmatch(entry.Name())
			if match == nil {
				continue
			}
			index, err := strconv.Atoi(match[1])
			if err != nil {
				continue
			}
			id := "t" + match[1]
			if conf, ok := s.readTunnelConf(id, filepath.Join(extraRoot, id), index); ok {
				confs = append(confs, conf)
			}
		}
	}
	sort.Slice(confs, func(i, j int) bool { return confs[i].Index < confs[j].Index })
	return confs
}

func (s *Service) readTunnelConf(id, dir string, index int) (tunnelConf, bool) {
	envPath := filepath.Join(dir, "tunnel.env")
	rawEnv, err := os.ReadFile(envPath)
	if err != nil {
		return tunnelConf{}, false
	}
	if _, err := os.Stat(filepath.Join(dir, "frp.toml")); err != nil {
		return tunnelConf{}, false
	}
	env := map[string]string{}
	for _, line := range strings.Split(string(rawEnv), "\n") {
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
	role := strings.ToLower(strings.TrimSpace(env["ROLE"]))
	if role != "iran" && role != "kharej" {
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
	hasRaw := env["RAWSVC"] != "" || strings.EqualFold(transport, "faketcp")
	if !hasRaw {
		if _, err := os.Stat(filepath.Join("/etc/systemd/system", rawSvc+".service")); err == nil {
			hasRaw = true
		}
	}
	apiPort := 0
	if rawPort := strings.TrimSpace(env["API"]); rawPort != "" {
		if parsed, err := strconv.Atoi(rawPort); err == nil && parsed > 0 && parsed <= 65535 {
			apiPort = parsed
		}
	}
	if apiPort == 0 {
		if role == "iran" {
			apiPort = 7500 + index - 1
		} else {
			apiPort = 7400 + index - 1
		}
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
		Dir:       dir,
		API:       apiPort,
		Index:     index,
	}, true
}

func (s *Service) systemdShow(ctx context.Context, units []string) map[string]*systemdUnit {
	out := map[string]*systemdUnit{}
	if len(units) == 0 || s.exec == nil {
		return out
	}
	props := "Id,LoadState,ActiveState,SubState,MainPID,NRestarts,IPAccounting,IPIngressBytes,IPEgressBytes,CPUUsageNSec,MemoryCurrent,TasksCurrent,ExecMainStartTimestampMonotonic,ActiveEnterTimestampMonotonic"
	args := append([]string{"show", "--property=" + props}, units...)
	stdout, _, _ := s.exec(ctx, "systemctl", args, nil, metricsSystemdTimeout, nil)
	return parseSystemdShow(stdout)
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

func (s *Service) readProcFile(path string) ([]byte, error) {
	if s.readProc != nil {
		return s.readProc(path)
	}
	return os.ReadFile(path)
}

func (s *Service) readHostCPU() (idle, total uint64, ok bool) {
	data, err := s.readProcFile("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	for _, line := range strings.Split(string(data), "\n") {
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

func (s *Service) readHostLoad() (l1, l5, l15 float64) {
	data, err := s.readProcFile("/proc/loadavg")
	if err != nil {
		return 0, 0, 0
	}
	fields := strings.Fields(string(data))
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

func (s *Service) readHostUptime() int64 {
	data, err := s.readProcFile("/proc/uptime")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return 0
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || v < 0 {
		return 0
	}
	return int64(v)
}

func (s *Service) readHostMem() (total, available int64, ok bool) {
	data, err := s.readProcFile("/proc/meminfo")
	if err != nil {
		return 0, 0, false
	}
	values := map[string]int64{}
	for _, line := range strings.Split(string(data), "\n") {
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

func (s *Service) readHostNet() (rx, tx uint64, iface string, ok bool) {
	devData, err := s.readProcFile("/proc/net/dev")
	if err != nil {
		return 0, 0, "", false
	}
	devs := map[string][2]uint64{}
	lines := strings.Split(string(devData), "\n")
	for i, line := range lines {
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
	if len(devs) == 0 {
		return 0, 0, "", false
	}
	if routeData, err := s.readProcFile("/proc/net/route"); err == nil {
		for i, line := range strings.Split(string(routeData), "\n") {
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
	if iface == "" {
		return 0, 0, "", false
	}
	stat := devs[iface]
	return stat[0], stat[1], iface, true
}

func (s *Service) readProcessCPU(pid int) (uint64, bool) {
	if pid <= 0 {
		return 0, false
	}
	data, err := s.readProcFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, false
	}
	text := string(data)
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

func (s *Service) readProcessRSS(pid int) (int64, bool) {
	if pid <= 0 {
		return 0, false
	}
	data, err := s.readProcFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "VmRSS:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return 0, false
		}
		kb, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || kb < 0 {
			return 0, false
		}
		return kb * 1024, true
	}
	return 0, false
}

func (s *Service) readTunnelMemory(mainPID, rawMainPID int, u, raw *systemdUnit) (int64, bool) {
	var total int64
	found := false
	if rss, ok := s.readProcessRSS(mainPID); ok {
		total += rss
		found = true
	}
	if rawMainPID > 0 {
		if rss, ok := s.readProcessRSS(rawMainPID); ok {
			total += rss
			found = true
		}
	}
	if found {
		return total, true
	}
	if u != nil && u.HasMemory {
		total += u.MemoryCurrent
		found = true
	}
	if raw != nil && raw.HasMemory {
		total += raw.MemoryCurrent
		found = true
	}
	return total, found
}

func tunnelDiskBytes(dir string, isMain bool) int64 {
	if dir == "" {
		return 0
	}
	var total int64
	seen := 0
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if isMain && path != dir && d.Name() == "tunnels" {
				return filepath.SkipDir
			}
			return nil
		}
		seen++
		if seen > metricsMaxWalkEntries {
			return filepath.SkipAll
		}
		if info, err := d.Info(); err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}

// probeFrpcAdmin queries the local frpc admin API for proxy online state.
func probeFrpcAdmin(ctx context.Context, port int) (online, total int, ok bool) {
	if port <= 0 {
		return 0, 0, false
	}
	reqCtx, cancel := context.WithTimeout(ctx, metricsAdminTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(port)+"/api/status", nil)
	if err != nil {
		return 0, 0, false
	}
	client := http.Client{Timeout: metricsAdminTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return 0, 0, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, 0, false
	}
	var raw map[string]json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return 0, 0, false
	}
	for _, value := range raw {
		var proxies []struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(value, &proxies); err != nil {
			continue
		}
		for _, proxy := range proxies {
			total++
			if proxy.Status == "running" {
				online++
			}
		}
	}
	return online, total, true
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
