package overtunnel

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	xssh "golang.org/x/crypto/ssh"
)

func TestConnectMonitoringAuthorizesKeyAndSavesConnection(t *testing.T) {
	svc, host := newTestService(t)
	installFakeEngine(t, svc)
	const password = "p@ss w0rd!"
	var payload map[string]any
	var secretPath string
	host.fn = func(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (string, string, error) {
		if name != "python3" || len(args) != 3 || args[0] != svc.deployPath || args[1] != "--authorize" {
			t.Fatalf("unexpected invocation: %s %v", name, args)
		}
		secretPath = args[2]
		raw, err := os.ReadFile(args[2])
		if err != nil {
			t.Fatalf("read secret payload: %v", err)
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatalf("secret payload is not JSON: %v", err)
		}
		return `{"ok":true,"message":"connected with ` + password + `"}`, "", nil
	}
	result, err := svc.ConnectMonitoring(context.Background(), ConnectMonitoringRequest{
		IranIP: "198.51.100.7", SSHPort: 2222, SSHUser: "deploy", SSHPass: password,
	})
	if err != nil {
		t.Fatalf("connect monitoring: %v", err)
	}
	if !result.OK || !strings.Contains(result.Message, "***") || strings.Contains(result.Message, password) {
		t.Fatalf("unexpected result or unscrubbed password: %+v", result)
	}
	if !result.Iran.Configured || result.Iran.IP != "198.51.100.7" || result.Iran.SSHPort != 2222 || result.Iran.SSHUser != "deploy" {
		t.Fatalf("unexpected iran status: %+v", result.Iran)
	}
	pub, _ := payload["public_key"].(string)
	if !strings.HasPrefix(pub, "ssh-ed25519 ") || !strings.HasSuffix(pub, " bpn-monitor") {
		t.Fatalf("invalid monitoring public key in payload: %q", pub)
	}
	if _, _, _, _, err := xssh.ParseAuthorizedKey([]byte(pub)); err != nil {
		t.Fatalf("monitoring public key is not parseable: %v", err)
	}
	want := map[string]any{
		"remote_ip": "198.51.100.7", "ssh_port": float64(2222),
		"ssh_user": "deploy", "ssh_pass": password, "public_key": pub,
	}
	if !reflect.DeepEqual(payload, want) {
		t.Fatalf("unexpected payload: %#v", payload)
	}
	if _, err := os.Stat(secretPath); !os.IsNotExist(err) {
		t.Fatalf("secret payload must be removed after the helper finishes: %v", err)
	}
	conn, ok := svc.loadIranConnection()
	if !ok || conn.IP != "198.51.100.7" || conn.SSHPort != 2222 || conn.SSHUser != "deploy" {
		t.Fatalf("connection was not saved: %+v ok=%v", conn, ok)
	}
	priv, err := os.ReadFile(svc.iranKeyPath)
	if err != nil || !strings.Contains(string(priv), "OPENSSH PRIVATE KEY") {
		t.Fatalf("private monitoring key missing or invalid: %v", err)
	}
	info, err := os.Stat(svc.iranKeyPath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("private monitoring key must be private, got mode %o", info.Mode().Perm())
	}

	// A second connection reuses the same key pair.
	host.fn = func(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (string, string, error) {
		raw, err := os.ReadFile(args[2])
		if err != nil {
			t.Fatalf("read secret payload: %v", err)
		}
		var again map[string]any
		if err := json.Unmarshal(raw, &again); err != nil {
			t.Fatalf("secret payload is not JSON: %v", err)
		}
		if again["public_key"] != pub {
			t.Fatalf("second connection must reuse the monitoring key, got %v", again["public_key"])
		}
		return `{"ok":true,"message":"already installed"}`, "", nil
	}
	if _, err := svc.ConnectMonitoring(context.Background(), ConnectMonitoringRequest{
		IranIP: "198.51.100.7", SSHPort: 2222, SSHUser: "deploy", SSHPass: "other-password",
	}); err != nil {
		t.Fatalf("second connect: %v", err)
	}
}

func TestConnectMonitoringFailureDoesNotSaveConnection(t *testing.T) {
	svc, host := newTestService(t)
	installFakeEngine(t, svc)
	const password = "secret-pw"
	host.fn = func(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (string, string, error) {
		return `{"ok":false,"message":"SSH login failed for ` + password + `"}`, "", nil
	}
	result, err := svc.ConnectMonitoring(context.Background(), ConnectMonitoringRequest{
		IranIP: "198.51.100.7", SSHPass: password,
	})
	if err != nil {
		t.Fatalf("expected normal result, got %v", err)
	}
	if result.OK || !strings.Contains(result.Message, "***") || strings.Contains(result.Message, password) {
		t.Fatalf("unexpected failed result: %+v", result)
	}
	if _, ok := svc.loadIranConnection(); ok {
		t.Fatal("failed connect must not save the Iran connection")
	}

	host.fn = func(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (string, string, error) {
		return "", "python3: not found", errors.New("exit status 127")
	}
	_, err = svc.ConnectMonitoring(context.Background(), ConnectMonitoringRequest{IranIP: "198.51.100.7", SSHPass: "x"})
	if err == nil || !strings.Contains(err.Error(), "python3") {
		t.Fatalf("want failure with stderr, got %v", err)
	}
	if _, err := svc.ConnectMonitoring(context.Background(), ConnectMonitoringRequest{IranIP: "not-an-ip", SSHPass: "x"}); err == nil || !strings.Contains(err.Error(), "Iran server IP") {
		t.Fatalf("want invalid IP error, got %v", err)
	}
}

func TestDeployPayloadCarriesMonitoringKey(t *testing.T) {
	svc, host := newTestService(t)
	installFakeEngine(t, svc)
	host.fn = func(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (string, string, error) {
		return "ERROR: boom", "", errors.New("exit status 1")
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
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("deploy job did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
	pub, err := os.ReadFile(svc.iranKeyPath + ".pub")
	if err != nil || !strings.HasPrefix(strings.TrimSpace(string(pub)), "ssh-ed25519 ") {
		t.Fatalf("deploy must create the monitoring key pair in the panel data folder: %v", err)
	}
}
