package overtunnel

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writeTunnelFixture(t *testing.T, base, id, env string) string {
	t.Helper()
	dir := base
	if id != "main" {
		dir = filepath.Join(base, "tunnels", id)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tunnel.env"), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "frp.toml"), []byte("serverAddr = \"127.0.0.1\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func fakeProcReader(files map[string]string) func(string) ([]byte, error) {
	return func(path string) ([]byte, error) {
		if data, ok := files[path]; ok {
			return []byte(data), nil
		}
		return nil, os.ErrNotExist
	}
}

func TestMetricsSamplesTrafficResourcesAndPeaks(t *testing.T) {
	svc, host := newTestService(t)
	base := svc.confDir
	mainDir := writeTunnelFixture(t, base, "main", "ROLE=kharej\nNAME=Test Tunnel\nTRANSPORT=wss\nTPORT=8443\nPORTS=2022,2053\nRAWSVC=overtun-raw\n")
	t2Dir := writeTunnelFixture(t, base, "t2", "ROLE=kharej\nNAME=Second\nTRANSPORT=faketcp\nTPORT=9443\nPORTS=2096\n")

	now := time.Unix(1_700_000_000, 0)
	svc.now = func() time.Time { return now }

	proc := map[string]string{
		"/proc/stat":       "cpu  100 0 100 800 0 0 0 0\ncpu0 50 0 50 400 0 0 0 0\n",
		"/proc/loadavg":    "0.50 0.25 0.10 1/100 1234\n",
		"/proc/uptime":     "1000.00 900.00\n",
		"/proc/meminfo":    "MemTotal:       1000000 kB\nMemFree:         100000 kB\nMemAvailable:    400000 kB\n",
		"/proc/net/dev":    "Inter-|   Receive                                                |  Transmit\n face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n  eth0: 10000 10 0 0 0 0 0 0 2000 20 0 0 0 0 0 0\n",
		"/proc/net/route":  "Iface\tDestination\tGateway\neth0\t00000000\t0100000A\n",
		"/proc/100/status": "Name:\tfrpc\nVmRSS:\t1024 kB\n",
		"/proc/101/status": "Name:\tudp2raw\nVmRSS:\t512 kB\n",
		"/proc/200/status": "Name:\tfrpc\nVmRSS:\t2048 kB\n",
	}
	svc.readProc = fakeProcReader(proc)

	diskUsed := uint64(250)
	svc.statDisk = func(string) (uint64, uint64, error) { return 1000, diskUsed, nil }
	svc.probeAdmin = func(_ context.Context, port int) (int, int, bool) {
		if port == 7400 {
			return 1, 2, true
		}
		return 0, 0, false
	}

	systemdOutput := func(mainIn, mainOut, mainCPU, rawCPU uint64, mainPID, rawPID int) string {
		return strings.Join([]string{
			"Id=overtun.service",
			"LoadState=loaded",
			"ActiveState=active",
			"SubState=running",
			"MainPID=" + itoa(mainPID),
			"NRestarts=1",
			"IPAccounting=yes",
			"IPIngressBytes=" + utoa(mainIn),
			"IPEgressBytes=" + utoa(mainOut),
			"CPUUsageNSec=" + utoa(mainCPU),
			"MemoryCurrent=4096",
			"TasksCurrent=3",
			"ExecMainStartTimestampMonotonic=900000000",
			"",
			"Id=overtun-raw.service",
			"LoadState=loaded",
			"ActiveState=active",
			"MainPID=" + itoa(rawPID),
			"NRestarts=0",
			"IPAccounting=no",
			"CPUUsageNSec=" + utoa(rawCPU),
			"MemoryCurrent=2048",
			"TasksCurrent=1",
			"",
			"Id=overtun-t2.service",
			"LoadState=loaded",
			"ActiveState=inactive",
			"MainPID=0",
			"IPAccounting=yes",
			"CPUUsageNSec=[not set]",
			"",
		}, "\n")
	}
	host.fn = func(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (string, string, error) {
		if name != "systemctl" {
			return "", "", errors.New("unexpected command: " + name)
		}
		joined := strings.Join(args, " ")
		if !strings.Contains(joined, "show") || !strings.Contains(joined, "overtun-t2") {
			return "", "", errors.New("unexpected systemctl args: " + joined)
		}
		switch {
		case now.Equal(time.Unix(1_700_000_000, 0)):
			return systemdOutput(1000, 500, 1_000_000_000, 500_000_000, 100, 101), "", nil
		case now.Equal(time.Unix(1_700_000_002, 0)):
			return systemdOutput(5000, 2500, 3_000_000_000, 1_500_000_000, 100, 101), "", nil
		default:
			return systemdOutput(100, 50, 500_000_000, 250_000_000, 100, 101), "", nil
		}
	}

	resp := svc.Metrics(context.Background())
	if !resp.Available || len(resp.Tunnels) != 2 {
		t.Fatalf("unexpected metrics response: %+v", resp)
	}
	if resp.Host.Interface != "eth0" || resp.Host.MemPercent != 60 || resp.Host.DiskPercent != 25 ||
		resp.Host.CPUCores != runtime.NumCPU() || resp.Host.UptimeSeconds != 1000 {
		t.Fatalf("unexpected host metrics: %+v", resp.Host)
	}
	if resp.Host.Load1 != 0.5 || resp.Host.RxTotal != 10000 || resp.Host.TxTotal != 2000 {
		t.Fatalf("unexpected host load/net: %+v", resp.Host)
	}
	main := resp.Tunnels[0]
	if main.ID != "main" || main.Name != "Test Tunnel" || main.Role != "kharej" ||
		!main.Active || main.State != "active" || !main.RawActive || main.MainPID != 100 ||
		main.Restarts != 1 || main.Tasks != 4 || main.UptimeSeconds != 100 {
		t.Fatalf("unexpected main tunnel meta: %+v", main)
	}
	if !main.TrafficAvailable || main.TrafficIn != 1000 || main.TrafficOut != 500 || main.TrafficTotal != 1500 {
		t.Fatalf("unexpected initial traffic: %+v", main)
	}
	if main.DownloadSpeed != 0 || main.UploadSpeed != 0 || main.PeakDownloadSpeed != 0 || main.PeakUploadSpeed != 0 {
		t.Fatalf("first sample must not report a speed: %+v", main)
	}
	if main.MemoryBytes != 1024*1024+512*1024 || main.PeakMemoryBytes != main.MemoryBytes {
		t.Fatalf("unexpected memory: %+v", main)
	}
	if main.DiskBytes <= 0 || main.PeakDiskBytes != main.DiskBytes {
		t.Fatalf("unexpected disk: %+v", main)
	}
	if !main.ProxiesKnown || main.ProxiesOnline != 1 || main.ProxiesTotal != 2 {
		t.Fatalf("unexpected proxy state: %+v", main)
	}
	second := resp.Tunnels[1]
	if second.ID != "t2" || second.Active || second.State != "inactive" || !second.HasRaw ||
		second.ProxiesKnown || second.TrafficAvailable {
		t.Fatalf("unexpected second tunnel: %+v", second)
	}
	if main.DiskBytes <= int64(len("ROLE=kharej\nNAME=Test Tunnel\nTRANSPORT=wss\nTPORT=8443\nPORTS=2022,2053\nRAWSVC=overtun-raw\n")) {
		t.Fatalf("expected main dir size to include files, got %d", main.DiskBytes)
	}
	if _, err := os.Stat(filepath.Join(base, "..", "overtun-metrics.json")); err != nil {
		t.Fatalf("metrics ledger was not persisted: %v", err)
	}

	// Second sample: deltas become live rates, peaks and counters advance.
	now = now.Add(2 * time.Second)
	proc["/proc/stat"] = "cpu  200 0 200 1600 0 0 0 0\n"
	proc["/proc/meminfo"] = "MemTotal:       1000000 kB\nMemFree:         100000 kB\nMemAvailable:    300000 kB\n"
	proc["/proc/net/dev"] = "Inter-|   Receive |  Transmit\n face |bytes ...\n  eth0: 30000 10 0 0 0 0 0 0 6000 20 0 0 0 0 0 0\n"
	proc["/proc/100/status"] = "Name:\tfrpc\nVmRSS:\t2048 kB\n"
	proc["/proc/101/status"] = "Name:\tudp2raw\nVmRSS:\t1024 kB\n"
	diskUsed = 300

	resp = svc.Metrics(context.Background())
	main = resp.Tunnels[0]
	if resp.Host.CPUPercent != 20 || resp.Host.PeakCPUPercent != 20 ||
		resp.Host.RxSpeed != 10000 || resp.Host.TxSpeed != 2000 ||
		resp.Host.PeakRxSpeed != 10000 || resp.Host.PeakTxSpeed != 2000 ||
		resp.Host.MemPercent != 70 || resp.Host.PeakMemPercent != 70 ||
		resp.Host.DiskPercent != 30 || resp.Host.PeakDiskPercent != 30 {
		t.Fatalf("unexpected second host sample: %+v", resp.Host)
	}
	if main.DownloadSpeed != 2000 || main.UploadSpeed != 1000 ||
		main.PeakDownloadSpeed != 2000 || main.PeakUploadSpeed != 1000 {
		t.Fatalf("unexpected live speeds: %+v", main)
	}
	if main.TrafficTotal != 5000+2500 || main.TrafficIn != 5000 || main.TrafficOut != 2500 {
		t.Fatalf("unexpected cumulative traffic: %+v", main)
	}
	expectedCPU := round2(clampFloat(1.5/float64(runtime.NumCPU())*100, 0, 100))
	if main.CPUPercent != expectedCPU || main.PeakCPUPercent != expectedCPU {
		t.Fatalf("unexpected tunnel CPU: got %.2f want %.2f", main.CPUPercent, expectedCPU)
	}
	if main.MemoryBytes != 2048*1024+1024*1024 || main.PeakMemoryBytes != main.MemoryBytes {
		t.Fatalf("unexpected tunnel memory: %+v", main)
	}

	// Third sample: service counters reset after a restart; totals add the new
	// counters and speeds/CPU drop to zero without lowering previous peaks.
	now = now.Add(2 * time.Second)
	resp = svc.Metrics(context.Background())
	main = resp.Tunnels[0]
	if main.TrafficIn != 5100 || main.TrafficOut != 2550 || main.TrafficTotal != 7650 {
		t.Fatalf("counter reset must not lose traffic: %+v", main)
	}
	if main.DownloadSpeed != 0 || main.UploadSpeed != 0 || main.CPUPercent != 0 {
		t.Fatalf("expected zero rates after reset, got %+v", main)
	}
	if main.PeakDownloadSpeed != 2000 || main.PeakUploadSpeed != 1000 || main.PeakCPUPercent != expectedCPU {
		t.Fatalf("peaks must survive counter reset: %+v", main)
	}

	// A new service instance reloads persisted totals and peaks.
	svc2, host2 := newTestService(t)
	svc2.confDir = base
	svc2.metricsPath = svc.metricsPath
	svc2.now = func() time.Time { return now.Add(2 * time.Second) }
	svc2.readProc = fakeProcReader(proc)
	svc2.statDisk = func(string) (uint64, uint64, error) { return 1000, diskUsed, nil }
	host2.fn = func(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (string, string, error) {
		return systemdOutput(150, 80, 750_000_000, 250_000_000, 100, 101), "", nil
	}
	resp = svc2.Metrics(context.Background())
	main = resp.Tunnels[0]
	if main.TrafficIn != 5150 || main.TrafficOut != 2580 || main.TrafficTotal != 7730 {
		t.Fatalf("persisted ledger not resumed: %+v", main)
	}
	if main.PeakDownloadSpeed != 2000 || main.PeakUploadSpeed != 1000 || main.PeakCPUPercent != expectedCPU {
		t.Fatalf("persisted peaks not loaded: %+v", main)
	}
	if resp.Host.PeakMemPercent != 70 || resp.Host.PeakDiskPercent != 30 || resp.Host.PeakRxSpeed != 10000 {
		t.Fatalf("persisted host peaks not loaded: %+v", resp.Host)
	}
	_ = t2Dir
	_ = mainDir
}

func TestMetricsUnavailableEnvironment(t *testing.T) {
	svc, _ := newTestService(t)
	svc.goos = "windows"
	resp := svc.Metrics(context.Background())
	if resp.Available || resp.Reason == "" || len(resp.Tunnels) != 0 {
		t.Fatalf("expected unavailable response, got %+v", resp)
	}
}

func TestMetricsEmptyDirectoryReturnsEmptyList(t *testing.T) {
	svc, _ := newTestService(t)
	resp := svc.Metrics(context.Background())
	if !resp.Available || resp.Tunnels == nil || len(resp.Tunnels) != 0 {
		t.Fatalf("expected available empty metrics, got %+v", resp)
	}
	if resp.SampledAt == 0 || resp.Since == 0 {
		t.Fatalf("expected timestamps, got %+v", resp)
	}
}

func TestParseSystemdShow(t *testing.T) {
	output := strings.Join([]string{
		"Id=overtun.service",
		"LoadState=loaded",
		"ActiveState=active",
		"MainPID=42",
		"NRestarts=7",
		"IPAccounting=yes",
		"IPIngressBytes=123456789012",
		"IPEgressBytes=18446744073709551615",
		"CPUUsageNSec=[not set]",
		"MemoryCurrent=18446744073709551615",
		"TasksCurrent=5",
		"ExecMainStartTimestampMonotonic=123456789",
		"",
		"Id=overtun-t2.service",
		"ActiveState=inactive",
		"MainPID=not-a-pid",
		"IPEgressBytes=77",
	}, "\n")
	units := parseSystemdShow(output)
	main := units["overtun"]
	if main == nil || main.ActiveState != "active" || main.MainPID != 42 || main.NRestarts != 7 ||
		!main.HasIngress || main.IngressBytes != 123456789012 || main.HasEgress ||
		main.HasCPU || main.HasMemory || main.TasksCurrent != 5 || main.ExecMainStartUs != 123456789 {
		t.Fatalf("unexpected main unit: %+v", main)
	}
	second := units["overtun-t2"]
	if second == nil || second.ActiveState != "inactive" || second.MainPID != 0 ||
		!second.HasEgress || second.EgressBytes != 77 || second.HasIngress {
		t.Fatalf("unexpected t2 unit: %+v", second)
	}
	if len(parseSystemdShow("")) != 0 {
		t.Fatalf("empty systemctl output must parse to no units")
	}
}

func TestMetricsLedgerJSONShape(t *testing.T) {
	svc, _ := newTestService(t)
	dir := filepath.Join(t.TempDir(), "x-ui")
	svc.metricsPath = filepath.Join(dir, "overtun-metrics.json")
	led := metricsLedger{
		Since: 123,
		Tunnels: map[string]*tunnelLedger{
			"main": {TotalIn: 10, TotalOut: 20, HasCounter: true, LastCounterIn: 1, LastCounterOut: 2},
		},
	}
	svc.saveMetricsLedger(led)
	data, err := os.ReadFile(svc.metricsPath)
	if err != nil {
		t.Fatalf("read ledger: %v", err)
	}
	var decoded metricsLedger
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("decode ledger: %v", err)
	}
	entry := decoded.Tunnels["main"]
	if decoded.Since != 123 || entry == nil || entry.TotalIn != 10 || entry.TotalOut != 20 || !entry.HasCounter {
		t.Fatalf("unexpected ledger roundtrip: %+v", decoded)
	}
	info, err := os.Stat(svc.metricsPath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("metrics ledger must be private, got mode %o", info.Mode().Perm())
	}
	if math.Abs(round2(12.345)-12.35) > 1e-9 {
		t.Fatalf("round2 mismatch: %v", round2(12.345))
	}
}

func itoa(v int) string { return utoa(uint64(v)) }

func utoa(v uint64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}
