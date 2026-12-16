package overtunnel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type probeSection struct {
	key  string
	args []string
	body string
}

func probeOutput(sections ...probeSection) string {
	var b strings.Builder
	b.WriteString("__OVM_BEGIN__\n")
	for _, sec := range sections {
		b.WriteString("@@" + sec.key)
		for _, arg := range sec.args {
			b.WriteString("\t" + arg)
		}
		b.WriteString("\n")
		if sec.body != "" {
			b.WriteString(strings.TrimRight(sec.body, "\n") + "\n")
		}
	}
	b.WriteString("@@END\n__OVM_END__\n")
	return b.String()
}

type iranProbeFixture struct {
	cpuTotal, cpuIdle uint64
	memTotalKB        int64
	memAvailKB        int64
	netRx, netTx      int64
	diskTotalKB       int64
	diskAvailKB       int64
	cores             int
	uptime            float64
	load              string
	mainIn, mainOut   int64
	mainCPU, rawCPU   uint64
	mainRSSKB         int64
	rawRSSKB          int64
	mainPID, rawPID   int
}

func defaultIranFixture() iranProbeFixture {
	return iranProbeFixture{
		cpuTotal: 1000, cpuIdle: 800,
		memTotalKB: 1_000_000, memAvailKB: 400_000,
		netRx: 10000, netTx: 2000,
		diskTotalKB: 1_000_000, diskAvailKB: 750_000,
		cores: 4, uptime: 1000, load: "0.50 0.25 0.10 1/100 1234",
		mainIn: 1000, mainOut: 500,
		mainCPU: 1_000_000_000, rawCPU: 500_000_000,
		mainRSSKB: 1024, rawRSSKB: 512,
		mainPID: 100, rawPID: 101,
	}
}

func (f iranProbeFixture) text() string {
	cpuUser := uint64(0)
	if f.cpuTotal > f.cpuIdle {
		cpuUser = f.cpuTotal - f.cpuIdle
	}
	mem := fmt.Sprintf("MemTotal:       %d kB\nMemFree:         100000 kB\nMemAvailable:    %d kB\n", f.memTotalKB, f.memAvailKB)
	dev := "Inter-|   Receive                                                |  Transmit\n" +
		" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n" +
		fmt.Sprintf("  eth0: %d 10 0 0 0 0 0 0 %d 20 0 0 0 0 0 0\n", f.netRx, f.netTx)
	route := "Iface\tDestination\tGateway\neth0\t00000000\t0100000A\n"
	sysd := strings.Join([]string{
		"Id=overtun.service", "LoadState=loaded", "ActiveState=active", "SubState=running",
		"MainPID=" + itoa(f.mainPID), "NRestarts=1", "IPAccounting=yes",
		"IPIngressBytes=" + utoa(uint64(f.mainIn)), "IPEgressBytes=" + utoa(uint64(f.mainOut)),
		"CPUUsageNSec=" + utoa(f.mainCPU), "MemoryCurrent=4096", "TasksCurrent=3",
		"ExecMainStartTimestampMonotonic=900000000", "",
		"Id=overtun-raw.service", "LoadState=loaded", "ActiveState=active", "MainPID=" + itoa(f.rawPID),
		"NRestarts=0", "IPAccounting=no", "CPUUsageNSec=" + utoa(f.rawCPU), "MemoryCurrent=2048",
		"TasksCurrent=1", "",
		"Id=overtun-t2.service", "LoadState=loaded", "ActiveState=inactive", "MainPID=0",
		"NRestarts=0", "IPAccounting=yes", "CPUUsageNSec=[not set]", "",
		"Id=overtun-raw-t2.service", "LoadState=loaded", "ActiveState=inactive", "MainPID=0",
		"NRestarts=0", "IPAccounting=no", "CPUUsageNSec=[not set]", "",
	}, "\n")
	mainEnv := "ROLE=iran\nNAME=Iran Main\nTRANSPORT=wss\nTPORT=8443\nPORTS=2022,2053\nRAWSVC=overtun-raw\n"
	t2Env := "ROLE=iran\nNAME=Second\nTRANSPORT=faketcp\nTPORT=9443\nPORTS=2096\n"
	kharejEnv := "ROLE=kharej\nNAME=Should Skip\nTRANSPORT=wss\nTPORT=8443\nPORTS=2022\n"
	mainStat := "100 (frps) S 1 100 100 0 -1 4194560 100 0 0 0 10 10 0 0 20 0 1 0 900 1000 100 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0\n"
	rawStat := "101 (udp2raw) S 1 101 101 0 -1 4194560 100 0 0 0 5 5 0 0 20 0 1 0 900 1000 100 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0\n"
	return probeOutput(
		probeSection{key: "HOSTSTAT", body: fmt.Sprintf("cpu  %d 0 0 %d 0 0 0 0\ncpu0 1 0 0 1 0 0 0 0\n", cpuUser, f.cpuIdle)},
		probeSection{key: "HOSTLOAD", body: f.load + "\n"},
		probeSection{key: "HOSTUPTIME", body: fmt.Sprintf("%.2f 900.00\n", f.uptime)},
		probeSection{key: "HOSTMEM", body: mem},
		probeSection{key: "HOSTDEV", body: dev},
		probeSection{key: "HOSTROUTE", body: route},
		probeSection{key: "HOSTDF", body: fmt.Sprintf("%d %d\n", f.diskTotalKB, f.diskAvailKB)},
		probeSection{key: "CORES", body: itoa(f.cores) + "\n"},
		probeSection{key: "TUNNEL", args: []string{"main", "4096", "1"}, body: mainEnv},
		probeSection{key: "TUNNEL", args: []string{"t2", "2048", "1"}, body: t2Env},
		probeSection{key: "TUNNEL", args: []string{"t3", "512", "0"}, body: kharejEnv},
		probeSection{key: "SYSTEMD", body: sysd},
		probeSection{key: "PIDSTAT", args: []string{itoa(f.mainPID)}, body: mainStat},
		probeSection{key: "PIDRSS", args: []string{itoa(f.mainPID)}, body: fmt.Sprintf("%d\n", f.mainRSSKB)},
		probeSection{key: "PIDSTAT", args: []string{itoa(f.rawPID)}, body: rawStat},
		probeSection{key: "PIDRSS", args: []string{itoa(f.rawPID)}, body: fmt.Sprintf("%d\n", f.rawRSSKB)},
	)
}

func seedIranConnection(t *testing.T, svc *Service, ip string, port int, user string) {
	t.Helper()
	data, err := json.Marshal(iranConnection{IP: ip, SSHPort: port, SSHUser: user})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(svc.iranPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(svc.iranKeyPath, []byte("-----BEGIN OPENSSH PRIVATE KEY-----\ntest\n-----END OPENSSH PRIVATE KEY-----\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// sshProbeHost fakes the panel's SSH client: only `ssh -i <iranKey>` is expected.
func sshProbeHost(svc *Service, output func() (string, string, error)) func(context.Context, string, []string, []string, time.Duration, func(string)) (string, string, error) {
	return func(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (string, string, error) {
		if name != "ssh" {
			return "", "", errors.New("unexpected command: " + name)
		}
		if len(args) < 4 || args[0] != "-i" || args[1] != svc.iranKeyPath || args[2] != "-p" {
			return "", "", fmt.Errorf("unexpected ssh args: %v", args)
		}
		joined := strings.Join(args, " ")
		for _, want := range []string{"BatchMode=yes", "PasswordAuthentication=no", "IdentitiesOnly=yes", "StrictHostKeyChecking=no", "LogLevel=ERROR"} {
			if !strings.Contains(joined, want) {
				return "", "", fmt.Errorf("ssh args missing %q: %v", want, args)
			}
		}
		target := args[len(args)-2]
		if !strings.HasSuffix(target, "@198.51.100.7") && !strings.HasSuffix(target, "@198.51.100.8") || !strings.Contains(args[len(args)-1], "__OVM_BEGIN__") {
			return "", "", fmt.Errorf("unexpected ssh target/script: %v", args[len(args)-2:])
		}
		return output()
	}
}

func TestParseIranProbe(t *testing.T) {
	fx := defaultIranFixture()
	fx.mainCPU = 3_000_000_000
	fx.rawCPU = 1_500_000_000
	raw := fx.text()
	payload, ok := extractProbePayload(raw)
	if !ok {
		t.Fatalf("probe markers not found in fixture")
	}
	snap, err := parseIranProbe(payload)
	if err != nil {
		t.Fatalf("parseIranProbe: %v", err)
	}
	if snap.cores != 4 || snap.hostCPUIdle != 800 || snap.hostCPUTotal != 1000 || !snap.hostCPUOK {
		t.Fatalf("unexpected cpu snapshot: %+v", snap)
	}
	if snap.load1 != 0.5 || snap.load5 != 0.25 || snap.load15 != 0.1 || snap.uptime != 1000 {
		t.Fatalf("unexpected load/uptime: %+v", snap)
	}
	if !snap.memOK || snap.memTotal != 1_000_000*1024 || snap.memAvail != 400_000*1024 {
		t.Fatalf("unexpected memory: %+v", snap)
	}
	if !snap.diskOK || snap.diskTotal != 1_000_000*1024 || snap.diskUsed != 250_000*1024 {
		t.Fatalf("unexpected disk: %+v", snap)
	}
	if !snap.netOK || snap.netRx != 10000 || snap.netTx != 2000 || snap.netIface != "eth0" {
		t.Fatalf("unexpected network: %+v", snap)
	}
	if len(snap.confs) != 2 {
		t.Fatalf("expected only iran tunnels (kharej filtered), got %+v", snap.confs)
	}
	main := snap.confs[0]
	if main.ID != "main" || main.Name != "Iran Main" || main.Role != "iran" || main.Transport != "wss" ||
		main.Unit != "overtun" || main.RawUnit != "overtun-raw" || !main.HasRaw || main.DiskBytes != 4096 || main.API != 7500 {
		t.Fatalf("unexpected main conf: %+v", main)
	}
	second := snap.confs[1]
	if second.ID != "t2" || second.Name != "Second" || second.Role != "iran" || !second.HasRaw || second.DiskBytes != 2048 || second.API != 7501 {
		t.Fatalf("unexpected second conf: %+v", second)
	}
	unit := snap.systemd["overtun"]
	if unit == nil || unit.MainPID != 100 || unit.NRestarts != 1 || unit.IngressBytes != 1000 || unit.EgressBytes != 500 || unit.CPUUsageNSec != 3_000_000_000 {
		t.Fatalf("unexpected systemd unit: %+v", unit)
	}
	if snap.procCPU[100] != 200_000_000 || snap.procCPU[101] != 100_000_000 {
		t.Fatalf("unexpected process cpu: %+v", snap.procCPU)
	}
	if snap.procRSS[100] != 1024*1024 || snap.procRSS[101] != 512*1024 {
		t.Fatalf("unexpected process rss: %+v", snap.procRSS)
	}
	if _, err := parseIranProbe(""); err == nil {
		t.Fatal("empty probe output must fail")
	}
}

func TestMetricsNotConfigured(t *testing.T) {
	svc, host := newTestService(t)
	resp := svc.Metrics(context.Background())
	if !resp.Available || resp.Reason != "" || resp.SampledAt == 0 {
		t.Fatalf("unexpected response envelope: %+v", resp)
	}
	if resp.Iran.Configured || resp.Iran.Reachable {
		t.Fatalf("fresh service must not be configured: %+v", resp.Iran)
	}
	if resp.Tunnels == nil || len(resp.Tunnels) != 0 {
		t.Fatalf("expected empty tunnel list, got %+v", resp.Tunnels)
	}
	if len(host.recorded()) != 0 {
		t.Fatalf("not-configured monitoring must not run commands: %+v", host.recorded())
	}
}

func TestMetricsProbesIranServerAndTracksPeaks(t *testing.T) {
	svc, host := newTestService(t)
	seedIranConnection(t, svc, "198.51.100.7", 2222, "monitor")
	now := time.Unix(1_700_000_000, 0)
	svc.now = func() time.Time { return now }

	fx := defaultIranFixture()
	var failProbe error
	host.fn = sshProbeHost(svc, func() (string, string, error) {
		if failProbe != nil {
			return "", "ssh: connect to host 198.51.100.7 port 2222: Connection timed out", failProbe
		}
		return fx.text(), "", nil
	})

	resp := svc.Metrics(context.Background())
	if !resp.Available || !resp.Iran.Configured || !resp.Iran.Reachable || resp.Iran.Error != "" {
		t.Fatalf("unexpected iran status: %+v", resp)
	}
	if resp.Iran.IP != "198.51.100.7" || resp.Iran.SSHPort != 2222 || resp.Iran.SSHUser != "monitor" {
		t.Fatalf("unexpected iran info: %+v", resp.Iran)
	}
	if len(resp.Tunnels) != 2 {
		t.Fatalf("expected two iran tunnels, got %+v", resp.Tunnels)
	}
	if resp.Host.Interface != "eth0" || resp.Host.MemPercent != 60 || resp.Host.DiskPercent != 25 ||
		resp.Host.CPUCores != 4 || resp.Host.UptimeSeconds != 1000 {
		t.Fatalf("unexpected host metrics: %+v", resp.Host)
	}
	if resp.Host.Load1 != 0.5 || resp.Host.RxTotal != 10000 || resp.Host.TxTotal != 2000 ||
		resp.Host.DiskTotal != 1_000_000*1024 || resp.Host.DiskUsed != 250_000*1024 {
		t.Fatalf("unexpected host load/net/disk: %+v", resp.Host)
	}
	main := resp.Tunnels[0]
	if main.ID != "main" || main.Name != "Iran Main" || main.Role != "iran" ||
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
	if main.DiskBytes != 4096 || main.PeakDiskBytes != 4096 {
		t.Fatalf("unexpected disk: %+v", main)
	}
	second := resp.Tunnels[1]
	if second.ID != "t2" || second.Active || second.State != "inactive" || !second.HasRaw ||
		second.RawActive || second.TrafficAvailable || second.DiskBytes != 2048 {
		t.Fatalf("unexpected second tunnel: %+v", second)
	}
	if _, err := os.Stat(svc.metricsPath); err != nil {
		t.Fatalf("metrics ledger was not persisted: %v", err)
	}

	// Second sample: deltas become live rates, peaks and counters advance.
	now = now.Add(2 * time.Second)
	fx.cpuTotal, fx.cpuIdle = 2000, 1600
	fx.memAvailKB = 300_000
	fx.netRx, fx.netTx = 30000, 6000
	fx.diskAvailKB = 700_000
	fx.mainIn, fx.mainOut = 5000, 2500
	fx.mainCPU, fx.rawCPU = 3_000_000_000, 1_500_000_000
	fx.mainRSSKB, fx.rawRSSKB = 2048, 1024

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
	expectedCPU := round2(clampFloat(1.5/4*100, 0, 100))
	if main.CPUPercent != expectedCPU || main.PeakCPUPercent != expectedCPU {
		t.Fatalf("unexpected tunnel CPU: got %.2f want %.2f", main.CPUPercent, expectedCPU)
	}
	if main.MemoryBytes != 2048*1024+1024*1024 || main.PeakMemoryBytes != main.MemoryBytes {
		t.Fatalf("unexpected tunnel memory: %+v", main)
	}

	// Third sample: service counters reset after a restart; totals add the new
	// counters and speeds/CPU drop to zero without lowering previous peaks.
	now = now.Add(2 * time.Second)
	fx.mainIn, fx.mainOut = 100, 50
	fx.mainCPU, fx.rawCPU = 500_000_000, 250_000_000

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

	// A new service instance reloads persisted totals and peaks for the same Iran server.
	svc2, host2 := newTestService(t)
	svc2.iranPath = svc.iranPath
	svc2.iranKeyPath = svc.iranKeyPath
	svc2.metricsPath = svc.metricsPath
	svc2.now = func() time.Time { return now.Add(2 * time.Second) }
	fx2 := fx
	fx2.mainIn, fx2.mainOut = 150, 80
	fx2.mainCPU, fx2.rawCPU = 750_000_000, 250_000_000
	host2.fn = sshProbeHost(svc2, func() (string, string, error) { return fx2.text(), "", nil })
	resp = svc2.Metrics(context.Background())
	main = resp.Tunnels[0]
	if main.TrafficIn != 5150 || main.TrafficOut != 2580 || main.TrafficTotal != 7730 {
		t.Fatalf("persisted ledger not resumed: %+v", main)
	}
	if main.PeakDownloadSpeed != 2000 || main.PeakUploadSpeed != 1000 || main.PeakCPUPercent != expectedCPU {
		t.Fatalf("persisted tunnel peaks not loaded: %+v", main)
	}
	if resp.Host.PeakMemPercent != 70 || resp.Host.PeakDiskPercent != 30 || resp.Host.PeakRxSpeed != 10000 {
		t.Fatalf("persisted host peaks not loaded: %+v", resp.Host)
	}
}

func TestMetricsReportsProbeFailureAndResetsBaselines(t *testing.T) {
	svc, host := newTestService(t)
	seedIranConnection(t, svc, "198.51.100.7", 2222, "monitor")
	now := time.Unix(1_700_000_000, 0)
	svc.now = func() time.Time { return now }
	fx := defaultIranFixture()
	var fail bool
	host.fn = sshProbeHost(svc, func() (string, string, error) {
		if fail {
			return "", "ssh: connect to host 198.51.100.7 port 2222: Connection timed out", errors.New("exit status 255")
		}
		return fx.text(), "", nil
	})
	first := svc.Metrics(context.Background())
	if !first.Iran.Reachable || len(first.Tunnels) != 2 || first.Since == 0 {
		t.Fatalf("initial sample failed: %+v", first)
	}

	now = now.Add(2 * time.Second)
	fail = true
	resp := svc.Metrics(context.Background())
	if !resp.Available || !resp.Iran.Configured || resp.Iran.Reachable {
		t.Fatalf("probe failure must mark iran unreachable: %+v", resp)
	}
	if !strings.Contains(resp.Iran.Error, "timed out") || resp.Iran.IP != "198.51.100.7" {
		t.Fatalf("unexpected iran error info: %+v", resp.Iran)
	}
	if len(resp.Tunnels) != 0 || resp.Host.CPUCores != 0 {
		t.Fatalf("failed probe must not report stale metrics: %+v", resp)
	}
	if resp.Since != first.Since {
		t.Fatalf("since must survive a failed probe: got %d want %d", resp.Since, first.Since)
	}

	// Recovery starts a fresh speed baseline instead of averaging over the outage.
	now = now.Add(30 * time.Second)
	fail = false
	fx.mainIn, fx.mainOut = 9000, 4500
	recovered := svc.Metrics(context.Background())
	if !recovered.Iran.Reachable || len(recovered.Tunnels) != 2 {
		t.Fatalf("recovered probe failed: %+v", recovered)
	}
	main := recovered.Tunnels[0]
	if main.DownloadSpeed != 0 || main.UploadSpeed != 0 || recovered.Host.CPUPercent != 0 || recovered.Host.RxSpeed != 0 {
		t.Fatalf("recovery must establish a new baseline, got %+v host=%+v", main, recovered.Host)
	}
	if main.TrafficIn != 9000 || main.TrafficOut != 4500 {
		t.Fatalf("recovery counters must be added to persisted totals: %+v", main)
	}
}

func TestMetricsLedgerResetsWhenIranConnectionChanges(t *testing.T) {
	svc, host := newTestService(t)
	seedIranConnection(t, svc, "198.51.100.7", 22, "root")
	svc.now = func() time.Time { return time.Unix(1_700_000_000, 0) }
	fx := defaultIranFixture()
	fx.mainIn, fx.mainOut = 1000, 500
	host.fn = sshProbeHost(svc, func() (string, string, error) { return fx.text(), "", nil })
	first := svc.Metrics(context.Background())
	if first.Tunnels[0].TrafficIn != 1000 {
		t.Fatalf("unexpected first totals: %+v", first.Tunnels[0])
	}

	svc2, host2 := newTestService(t)
	svc2.iranPath = svc.iranPath
	svc2.iranKeyPath = svc.iranKeyPath
	svc2.metricsPath = svc.metricsPath
	seedIranConnection(t, svc2, "198.51.100.8", 22, "root")
	svc2.now = func() time.Time { return time.Unix(1_700_000_002, 0) }
	fx2 := fx
	fx2.mainIn, fx2.mainOut = 200, 100
	host2.fn = sshProbeHost(svc2, func() (string, string, error) { return fx2.text(), "", nil })
	second := svc2.Metrics(context.Background())
	if !second.Iran.Reachable || second.Iran.IP != "198.51.100.8" {
		t.Fatalf("unexpected second iran info: %+v", second)
	}
	if second.Tunnels[0].TrafficIn != 200 || second.Tunnels[0].TrafficOut != 100 || second.Tunnels[0].TrafficTotal != 300 {
		t.Fatalf("a different Iran server must not inherit the old server's totals: %+v", second.Tunnels[0])
	}
	if second.Host.PeakMemPercent != 60 || second.Host.PeakRxSpeed != 0 {
		t.Fatalf("host peaks must restart for a different Iran server: %+v", second.Host)
	}
}

func TestMetricsUnavailableEnvironment(t *testing.T) {
	svc, host := newTestService(t)
	seedIranConnection(t, svc, "198.51.100.7", 22, "root")
	svc.goos = "windows"
	resp := svc.Metrics(context.Background())
	if resp.Available || resp.Reason == "" || len(resp.Tunnels) != 0 || resp.Iran.Configured {
		t.Fatalf("expected unavailable response, got %+v", resp)
	}
	if len(host.recorded()) != 0 {
		t.Fatalf("unavailable environment must not run commands: %+v", host.recorded())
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
		Since:  123,
		Target: "root@198.51.100.7:22",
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
	if decoded.Since != 123 || decoded.Target != "root@198.51.100.7:22" || entry == nil || entry.TotalIn != 10 || entry.TotalOut != 20 || !entry.HasCounter {
		t.Fatalf("unexpected ledger roundtrip: %+v", decoded)
	}
	info, err := os.Stat(svc.metricsPath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("metrics ledger must be private, got mode %o", info.Mode().Perm())
	}
	if loaded := svc.loadMetricsLedger("other@198.51.100.8:22"); len(loaded.Tunnels) != 0 || loaded.Target != "other@198.51.100.8:22" || loaded.Since != 0 {
		t.Fatalf("ledger for another Iran server must start fresh: %+v", loaded)
	}
	if loaded := svc.loadMetricsLedger("root@198.51.100.7:22"); loaded.Since != 123 || loaded.Tunnels["main"] == nil {
		t.Fatalf("ledger for the same Iran server must resume: %+v", loaded)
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
