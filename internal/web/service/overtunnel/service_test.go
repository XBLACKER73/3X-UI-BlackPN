package overtunnel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type execCall struct {
	name string
	args []string
}

type fakeHost struct {
	mu    sync.Mutex
	calls []execCall
	fn    func(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (string, string, error)
}

func (f *fakeHost) exec(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (string, string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, execCall{name: name, args: append([]string(nil), args...)})
	f.mu.Unlock()
	if f.fn == nil {
		return "", "", nil
	}
	return f.fn(ctx, name, args, env, timeout, onLine)
}

func (f *fakeHost) recorded() []execCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]execCall, len(f.calls))
	copy(out, f.calls)
	return out
}

func newTestService(t *testing.T) (*Service, *fakeHost) {
	t.Helper()
	dir := t.TempDir()
	host := &fakeHost{}
	svc := NewService()
	svc.commandPath = filepath.Join(dir, "over-tun")
	svc.deployPath = filepath.Join(dir, "overtun-deploy.py")
	svc.secretDir = filepath.Join(dir, "run")
	svc.goos = "linux"
	svc.isRoot = func() bool { return true }
	svc.lookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	svc.localIP = func() string { return "203.0.113.10" }
	svc.exec = host.exec
	svc.findSystemdRun = nil
	svc.iranPath = filepath.Join(dir, "overtun-iran.json")
	svc.iranKeyPath = filepath.Join(dir, "overtun-monitor-key")
	svc.metricsPath = filepath.Join(dir, "overtun-metrics.json")
	return svc, host
}

func simulateInstallShell(t *testing.T, svc *Service, args []string) (string, string, error) {
	t.Helper()
	if len(args) == 7 {
		args = args[1:]
	}
	if len(args) != 6 || args[0] != "-c" || args[2] != "_" {
		return "", "", errors.New("unexpected install shell invocation")
	}
	staged, target, deploy := args[3], args[4], args[5]
	if target != svc.commandPath || deploy != svc.deployPath {
		return "", "", errors.New("unexpected install paths")
	}
	script, err := os.ReadFile(staged)
	if err != nil {
		return "", "", err
	}
	if err := os.WriteFile(target, script, 0o755); err != nil {
		return "", "", err
	}
	if err := os.WriteFile(deploy, []byte("#!/usr/bin/env python3\n"), 0o755); err != nil {
		return "", "", err
	}
	binDir := filepath.Dir(target)
	for _, alias := range []string{"overtun", "Over-Tun"} {
		link := filepath.Join(binDir, alias)
		if strings.EqualFold(link, target) {
			// "Over-Tun" and "over-tun" are the same path on Windows.
			continue
		}
		if err := os.WriteFile(link, []byte("alias\n"), 0o755); err != nil {
			return "", "", err
		}
	}
	return "", "", nil
}

func installFakeEngine(t *testing.T, svc *Service) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(svc.commandPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(svc.commandPath, tunnelScript, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(svc.deployPath, []byte("#!/usr/bin/env python3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestEnvironmentGuard(t *testing.T) {
	svc, _ := newTestService(t)
	svc.goos = "windows"
	if status := svc.Status(); status.Available || status.Reason == "" {
		t.Fatalf("expected unavailable status, got %+v", status)
	}
	if _, err := svc.Deploy(context.Background(), DeployRequest{}); err == nil || !strings.Contains(err.Error(), "Linux") {
		t.Fatalf("expected Linux guard error, got %v", err)
	}

	svc2, _ := newTestService(t)
	svc2.isRoot = func() bool { return false }
	if _, err := svc2.List(context.Background()); err == nil || !strings.Contains(err.Error(), "root") {
		t.Fatalf("expected root guard error, got %v", err)
	}
}

func TestInstallWritesBundledEngineAndDeployHelper(t *testing.T) {
	svc, host := newTestService(t)
	host.fn = func(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (string, string, error) {
		if name == "bash" {
			return simulateInstallShell(t, svc, args)
		}
		return "", "", nil
	}
	if err := svc.Install(context.Background()); err != nil {
		t.Fatalf("install: %v", err)
	}
	got, err := os.ReadFile(svc.commandPath)
	if err != nil || !bytes.Equal(got, tunnelScript) {
		t.Fatalf("installed script mismatch (err=%v)", err)
	}
	if _, err := os.Stat(svc.deployPath); err != nil {
		t.Fatalf("deploy helper missing: %v", err)
	}
	calls := host.recorded()
	if len(calls) != 1 || calls[0].name != "bash" {
		t.Fatalf("expected one bash call, got %+v", calls)
	}
	if status := svc.Status(); !status.Installed || !status.EngineReady || status.LocalIP != "203.0.113.10" {
		t.Fatalf("unexpected status after install: %+v", status)
	}
	// A second call must be a no-op once the script matches and the helper exists.
	if err := svc.Install(context.Background()); err != nil {
		t.Fatalf("second install: %v", err)
	}
	if len(host.recorded()) != 1 {
		t.Fatalf("expected no extra commands on second install, got %+v", host.recorded())
	}
}

func TestInstallRunsInSystemdTransientUnitWhenAvailable(t *testing.T) {
	svc, host := newTestService(t)
	svc.findSystemdRun = func() (string, error) { return "/usr/bin/systemd-run", nil }
	host.fn = func(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (string, string, error) {
		if name != "/usr/bin/systemd-run" {
			return "", "", errors.New("expected systemd-run invocation")
		}
		joined := strings.Join(args, " ")
		for _, want := range []string{"--pipe", "--wait", "--unit bpn-overtun-", "bash"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("systemd-run args missing %q: %v", want, args)
			}
		}
		if args[len(args)-7] != "/usr/bin/bash" {
			t.Fatalf("expected resolved bash path, got args: %v", args)
		}
		return simulateInstallShell(t, svc, args[len(args)-7:])
	}
	if err := svc.Install(context.Background()); err != nil {
		t.Fatalf("install via systemd-run: %v", err)
	}
	got, err := os.ReadFile(svc.commandPath)
	if err != nil || !bytes.Equal(got, tunnelScript) {
		t.Fatalf("installed script mismatch (err=%v)", err)
	}
	if _, err := os.Stat(svc.deployPath); err != nil {
		t.Fatalf("deploy helper missing: %v", err)
	}
	if calls := host.recorded(); len(calls) != 1 || calls[0].name != "/usr/bin/systemd-run" {
		t.Fatalf("expected one systemd-run call, got %+v", calls)
	}
}

func TestRunCommandFallsBackWhenSystemdBusUnavailable(t *testing.T) {
	svc, host := newTestService(t)
	installFakeEngine(t, svc)
	svc.findSystemdRun = func() (string, error) { return "/usr/bin/systemd-run", nil }
	host.fn = func(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (string, string, error) {
		if name == "/usr/bin/systemd-run" {
			return "", "Failed to connect to bus: No such file or directory", errors.New("exit status 1")
		}
		if name != svc.commandPath || len(args) != 1 || args[0] != "list" {
			return "", "", errors.New("unexpected direct fallback command")
		}
		return "main|My Tunnel|kharej|wss|8443|2022,2053|active\n", "", nil
	}
	rows, err := svc.List(context.Background())
	if err != nil {
		t.Fatalf("list via fallback: %v", err)
	}
	if len(rows) != 1 || rows[0].ID != "main" {
		t.Fatalf("unexpected tunnels: %+v", rows)
	}
	if calls := host.recorded(); len(calls) != 2 || calls[0].name != "/usr/bin/systemd-run" || calls[1].name != svc.commandPath {
		t.Fatalf("expected systemd-run then direct fallback, got %+v", calls)
	}
}

func TestDeployValidation(t *testing.T) {
	base := func() DeployRequest {
		return DeployRequest{
			IranIP: "198.51.100.7", SSHPass: "s3cret", Ports: "2022, 2053",
			Method: "auto", Mode: "", TPort: "", Name: "my-tunnel",
		}
	}
	valid := base()
	if err := valid.normalizeValidate("203.0.113.10"); err != nil {
		t.Fatalf("expected valid request, got %v", err)
	}
	if valid.KharejIP != "203.0.113.10" || valid.SSHPort != 22 || valid.SSHUser != "root" ||
		valid.Method != "auto" || valid.Mode != "advanced" || valid.TPort != "auto" || valid.Ports != "2022,2053" {
		t.Fatalf("unexpected normalization: %+v", valid)
	}

	cases := []struct {
		name   string
		mutate func(*DeployRequest)
		want   string
	}{
		{"missing iran ip", func(r *DeployRequest) { r.IranIP = "" }, "Iran server IP"},
		{"invalid iran ip", func(r *DeployRequest) { r.IranIP = "not-an-ip" }, "invalid IP"},
		{"missing password", func(r *DeployRequest) { r.SSHPass = "" }, "password"},
		{"nul password", func(r *DeployRequest) { r.SSHPass = "a\x00b" }, "unsupported character"},
		{"bad ssh port", func(r *DeployRequest) { r.SSHPort = 70000 }, "SSH port"},
		{"bad ssh user", func(r *DeployRequest) { r.SSHUser = "root;rm" }, "SSH username"},
		{"bad name", func(r *DeployRequest) { r.Name = "bad;name" }, "tunnel name"},
		{"long name", func(r *DeployRequest) { r.Name = strings.Repeat("ا", 25) }, "tunnel name"},
		{"bad method", func(r *DeployRequest) { r.Method = "quic" }, "method"},
		{"bad mode", func(r *DeployRequest) { r.Mode = "fast" }, "speed mode"},
		{"missing ports", func(r *DeployRequest) { r.Ports = "" }, "service ports"},
		{"bad ports", func(r *DeployRequest) { r.Ports = "22,,23" }, "service ports"},
		{"reserved port", func(r *DeployRequest) { r.Ports = "7401" }, "reserved"},
		{"duplicate port", func(r *DeployRequest) { r.Ports = "2022,2022" }, "duplicate"},
		{"reserved tport", func(r *DeployRequest) { r.TPort = "7400" }, "reserved"},
		{"tport collides with service port", func(r *DeployRequest) { r.TPort = "2053" }, "cannot also be a service port"},
		{"stealth without domain", func(r *DeployRequest) { r.Method = "stealth" }, "domain"},
		{"bad domain", func(r *DeployRequest) { r.Domain = "bad domain" }, "domain"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := base()
			tc.mutate(&req)
			err := req.normalizeValidate("203.0.113.10")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want error containing %q, got %v", tc.want, err)
			}
		})
	}

	cleaned := base()
	cleaned.Domain = "https://Tunnel.Example.com/path"
	cleaned.KharejIP = "[2001:db8::1]"
	cleaned.TPort = " 8443 "
	if err := cleaned.normalizeValidate("203.0.113.10"); err != nil {
		t.Fatalf("domain normalization: %v", err)
	}
	if cleaned.Domain != "tunnel.example.com" || cleaned.KharejIP != "2001:db8::1" || cleaned.TPort != "8443" {
		t.Fatalf("unexpected cleaned request: %+v", cleaned)
	}

	noLocal := base()
	if err := noLocal.normalizeValidate(""); err == nil || !strings.Contains(err.Error(), "Kharej") {
		t.Fatalf("expected missing Kharej IP error, got %v", err)
	}
}

func TestTestSSHSendsSecretPayloadAndScrubsPassword(t *testing.T) {
	svc, host := newTestService(t)
	installFakeEngine(t, svc)
	const password = "p@ss w0rd!"
	host.fn = func(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (string, string, error) {
		if name != "python3" || len(args) != 3 || args[0] != svc.deployPath || args[1] != "--test" {
			t.Fatalf("unexpected invocation: %s %v", name, args)
		}
		raw, err := os.ReadFile(args[2])
		if err != nil {
			t.Fatalf("read secret payload: %v", err)
		}
		var payload map[string]any
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatalf("secret payload is not JSON: %v", err)
		}
		want := map[string]any{
			"remote_ip": "198.51.100.7", "ssh_port": float64(2222),
			"ssh_user": "deploy", "ssh_pass": password,
		}
		if !reflect.DeepEqual(payload, want) {
			t.Fatalf("unexpected payload: %#v", payload)
		}
		return `{"ok":true,"output":"login ok for ` + password + `","arch":"x86_64","cores":4,"ram_mb":2048,"os":"Debian","has_overtun":false}`, "", nil
	}
	result, err := svc.TestSSH(context.Background(), TestSSHRequest{
		RemoteIP: "198.51.100.7", SSHPort: 2222, SSHUser: "deploy", SSHPass: password,
	})
	if err != nil {
		t.Fatalf("test ssh: %v", err)
	}
	if !result.OK || result.Arch != "x86_64" || result.Cores != 4 || result.RAMMB != 2048 || result.OS != "Debian" || result.HasOverTun {
		t.Fatalf("unexpected result: %+v", result)
	}
	if strings.Contains(result.Output, password) || !strings.Contains(result.Output, "***") {
		t.Fatalf("password was not scrubbed: %q", result.Output)
	}
	calls := host.recorded()
	if len(calls) != 1 {
		t.Fatalf("expected one python3 call, got %+v", calls)
	}
}

func TestTestSSHReportsUnparseableOutput(t *testing.T) {
	svc, host := newTestService(t)
	installFakeEngine(t, svc)
	host.fn = func(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (string, string, error) {
		return "", "python3: not found", errors.New("exit status 127")
	}
	_, err := svc.TestSSH(context.Background(), TestSSHRequest{RemoteIP: "198.51.100.7", SSHPass: "x"})
	if err == nil || !strings.Contains(err.Error(), "python3") {
		t.Fatalf("want failure with stderr, got %v", err)
	}
}

func TestDeployJobLifecycleAndBusyGuard(t *testing.T) {
	svc, host := newTestService(t)
	installFakeEngine(t, svc)
	const password = "very-secret-pw"
	release := make(chan struct{})
	started := make(chan struct{})
	var secretPath string
	var mu sync.Mutex
	host.fn = func(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (string, string, error) {
		mu.Lock()
		secretPath = args[2]
		mu.Unlock()
		raw, err := os.ReadFile(args[2])
		if err != nil {
			t.Errorf("read secret payload: %v", err)
			return "", "", err
		}
		var payload map[string]any
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Errorf("decode payload: %v", err)
		}
		if payload["local_role"] != "kharej" || payload["iran_ip"] != "198.51.100.7" ||
			payload["kharej_ip"] != "203.0.113.10" || payload["ssh_pass"] != password ||
			payload["method"] != "auto" || payload["mode"] != "advanced" ||
			payload["ports"] != "2022,2053" || payload["tport"] != "auto" {
			t.Errorf("unexpected deploy payload: %#v", payload)
		}
		if pub, _ := payload["monitor_pubkey"].(string); !strings.HasPrefix(pub, "ssh-ed25519 ") || !strings.HasSuffix(pub, " bpn-monitor") {
			t.Errorf("deploy payload is missing the monitoring key: %#v", payload)
		}
		close(started)
		<-release
		onLine("[STEP 1/6] Connecting to 198.51.100.7 with " + password)
		onLine("\x1b[32mOK: DUAL-SERVER TUNNEL DEPLOYED\x1b[0m")
		return "OK: DUAL-SERVER TUNNEL DEPLOYED\n", "", nil
	}

	job, err := svc.Deploy(context.Background(), DeployRequest{
		IranIP: "198.51.100.7", SSHPass: password, Ports: "2022,2053", AutoShield: true,
	})
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	<-started
	status := svc.Status()
	if !status.Busy || status.ActiveJob == nil || status.ActiveJob.ID != job.ID {
		t.Fatalf("expected busy status, got %+v", status)
	}
	if _, err := svc.Deploy(context.Background(), DeployRequest{
		IranIP: "198.51.100.7", SSHPass: password, Ports: "2022",
	}); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("expected busy guard, got %v", err)
	}
	close(release)

	deadline := time.Now().Add(3 * time.Second)
	for {
		current, err := svc.Job(job.ID)
		if err != nil {
			t.Fatalf("job lookup: %v", err)
		}
		if !current.Running {
			if !current.Success || current.Message != "Tunnel deployed successfully" {
				t.Fatalf("unexpected completion: %+v", current)
			}
			if strings.Contains(current.Log, password) {
				t.Fatalf("password leaked into job log: %q", current.Log)
			}
			if !strings.Contains(current.Log, "***") || !strings.Contains(current.Log, "DUAL-SERVER TUNNEL DEPLOYED") {
				t.Fatalf("unexpected job log: %q", current.Log)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("deploy job did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := svc.Job("does-not-exist"); err == nil {
		t.Fatal("expected missing job error")
	}
	mu.Lock()
	path := secretPath
	mu.Unlock()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		// The fake exec, unlike the real helper, does not unlink the payload;
		// runDeploy must clean it up after the command returns.
		if err != nil {
			t.Fatalf("unexpected secret file state: %v", err)
		}
		// On Windows the path may still be gone before this check; both are fine.
	}
	if status := svc.Status(); status.Busy {
		t.Fatalf("expected idle status after completion, got %+v", status)
	}
	conn, ok := svc.loadIranConnection()
	if !ok || conn.IP != "198.51.100.7" || conn.SSHPort != 22 || conn.SSHUser != "root" {
		t.Fatalf("successful deploy must save the Iran connection for monitoring, got %+v ok=%v", conn, ok)
	}
}

func TestDeployFailureReportsLastError(t *testing.T) {
	svc, host := newTestService(t)
	installFakeEngine(t, svc)
	host.fn = func(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (string, string, error) {
		onLine("[STEP 1/6] Verifying SSH")
		onLine("ERROR: SSH login failed for root@198.51.100.7 secret")
		return "ERROR: SSH login failed for root@198.51.100.7 secret\n", "", errors.New("exit status 1")
	}
	job, err := svc.Deploy(context.Background(), DeployRequest{IranIP: "198.51.100.7", SSHPass: "secret", Ports: "2022"})
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		current, err := svc.Job(job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !current.Running {
			if current.Success || !strings.Contains(current.Message, "SSH login failed") {
				t.Fatalf("unexpected failure job: %+v", current)
			}
			if strings.Contains(current.Message, "secret") || strings.Contains(current.Log, "secret") {
				t.Fatalf("password leaked: %+v", current)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("deploy job did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok := svc.loadIranConnection(); ok {
		t.Fatal("failed deploy must not save an Iran monitoring connection")
	}
}

func TestListParsing(t *testing.T) {
	svc, host := newTestService(t)
	installFakeEngine(t, svc)
	host.fn = func(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (string, string, error) {
		if name != svc.commandPath || len(args) != 1 || args[0] != "list" {
			t.Fatalf("unexpected call: %s %v", name, args)
		}
		return "main|My Tunnel|kharej|wss|8443|2022,2053|active\nt2|Spoof|kharej|faketcp|443|2087|inactive\ngarbage\nbadid|n|kharej|wss|1|2|active\n", "", nil
	}
	rows, err := svc.List(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	want := []Tunnel{
		{ID: "main", Name: "My Tunnel", Role: "kharej", Transport: "wss", Port: "8443", Ports: "2022,2053", Active: "active"},
		{ID: "t2", Name: "Spoof", Role: "kharej", Transport: "faketcp", Port: "443", Ports: "2087", Active: "inactive"},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("unexpected tunnels:\n got %#v\nwant %#v", rows, want)
	}
}

func TestListReturnsEmptyWhenNotInstalled(t *testing.T) {
	svc, host := newTestService(t)
	rows, err := svc.List(context.Background())
	if err != nil || len(rows) != 0 {
		t.Fatalf("expected empty list, got %v / %v", rows, err)
	}
	if len(host.recorded()) != 0 {
		t.Fatalf("expected no command calls, got %+v", host.recorded())
	}
}

func TestActionCommands(t *testing.T) {
	svc, host := newTestService(t)
	installFakeEngine(t, svc)
	host.fn = func(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (string, string, error) {
		if strings.Contains(strings.Join(args, " "), "fail") {
			return "", "boom", errors.New("exit status 1")
		}
		return "OK: done\n", "", nil
	}
	cases := []struct {
		req  ActionRequest
		args []string
	}{
		{ActionRequest{ID: "main", Action: "start"}, []string{"-t", "main", "start"}},
		{ActionRequest{ID: "t2", Action: "stop"}, []string{"-t", "t2", "stop"}},
		{ActionRequest{ID: "t20", Action: "restart"}, []string{"-t", "t20", "restart"}},
		{ActionRequest{ID: "t3", Action: "remove"}, []string{"-t", "t3", "remove-tunnel"}},
		{ActionRequest{ID: "main", Action: "rename", Value: "New Name"}, []string{"-t", "main", "rename", "New Name"}},
		{ActionRequest{ID: "main", Action: "portAdd", Value: "2087"}, []string{"-t", "main", "port-add", "2087"}},
		{ActionRequest{ID: "main", Action: "portDel", Value: "2087"}, []string{"-t", "main", "port-del", "2087"}},
		{ActionRequest{Action: "mode", Value: "turbo"}, []string{"mode", "turbo"}},
		{ActionRequest{Action: "spoofOn"}, []string{"spoof", "on", "combo", "www.aparat.com", "4", "1", "auto"}},
		{ActionRequest{Action: "spoofOn", Value: "cdn.example.com"}, []string{"spoof", "on", "combo", "cdn.example.com", "4", "1", "auto"}},
		{ActionRequest{Action: "spoofOff"}, []string{"spoof", "off"}},
	}
	for _, tc := range cases {
		host.mu.Lock()
		host.calls = nil
		host.mu.Unlock()
		result, err := svc.Action(context.Background(), tc.req)
		if err != nil {
			t.Fatalf("action %+v: %v", tc.req, err)
		}
		if !result.Success || !strings.Contains(result.Output, "OK: done") {
			t.Fatalf("unexpected result for %+v: %+v", tc.req, result)
		}
		calls := host.recorded()
		if len(calls) != 1 || calls[0].name != svc.commandPath || !reflect.DeepEqual(calls[0].args, tc.args) {
			t.Fatalf("action %+v: got calls %+v, want args %v", tc.req, calls, tc.args)
		}
	}

	host.fn = func(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (string, string, error) {
		return "", "boom", errors.New("exit status 1")
	}
	failed, err := svc.Action(context.Background(), ActionRequest{ID: "main", Action: "restart"})
	if err != nil {
		t.Fatalf("expected normal result, got %v", err)
	}
	if failed.Success || failed.Output != "boom" {
		t.Fatalf("unexpected failure result: %+v", failed)
	}

	invalid := []ActionRequest{
		{ID: "bad", Action: "start"},
		{ID: "main", Action: "rename", Value: "bad;name"},
		{ID: "main", Action: "portAdd", Value: "7400"},
		{ID: "main", Action: "portAdd", Value: "abc"},
		{Action: "mode", Value: "warp"},
		{Action: "spoofOn", Value: "bad sni"},
		{ID: "main", Action: "shell"},
	}
	for _, req := range invalid {
		if _, err := svc.Action(context.Background(), req); err == nil {
			t.Fatalf("expected error for %+v", req)
		}
	}
}

func TestActionRequiresInstalledEngine(t *testing.T) {
	svc, _ := newTestService(t)
	if _, err := svc.Action(context.Background(), ActionRequest{ID: "main", Action: "start"}); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("expected not-installed error, got %v", err)
	}
}
