package service

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

// TestManagedXraySpeedLimitsThrottleUpAndDown runs against a real (patched)
// xray-core binary and proves two things the JSON/config-only tests cannot:
// traffic is actually paced, and upload and download limits are independent.
// Skipped unless XRAY_E2E_BINARY points at a core built with
// `go run ./tools/build_xray` (which understands the rateLimits section).
func TestManagedXraySpeedLimitsThrottleUpAndDown(t *testing.T) {
	bin := os.Getenv("XRAY_E2E_BINARY")
	if bin == "" {
		t.Skip("set XRAY_E2E_BINARY to a patched xray binary to run the real-core speed limit test")
	}
	dir := t.TempDir()
	t.Setenv("XUI_BIN_FOLDER", dir)
	t.Setenv("XUI_LOG_FOLDER", dir)
	installSpeedLimitTestBinary(t, bin, dir)

	const (
		plainTag = "speed-plain"
		capTag   = "speed-capped"
		emailA   = "speed-a@example.test"
		emailC   = "speed-c@example.test"
		emailD   = "speed-d@example.test"
		emailE   = "speed-e@example.test"
	)
	idA, idC, idD := uuid.New(), uuid.New(), uuid.New()
	originPort := startSpeedLimitOrigin(t)
	plainPort, capPort, trojanPort := freeLoopbackPort(t), freeLoopbackPort(t), freeLoopbackPort(t)

	vlessInbound := func(port int, tag string, clients ...map[string]any) xray.InboundConfig {
		return xray.InboundConfig{
			Listen:   mustJSON(t, "127.0.0.1"),
			Port:     port,
			Protocol: "vless",
			Tag:      tag,
			Settings: mustJSON(t, map[string]any{"decryption": "none", "clients": clients}),
		}
	}
	cfg := &xray.Config{
		LogConfig:    mustJSON(t, map[string]any{"loglevel": "warning"}),
		RouterConfig: mustJSON(t, map[string]any{"rules": []any{}}),
		OutboundConfigs: mustJSON(t, []any{
			map[string]any{
				"protocol": "freedom",
				"tag":      "direct",
				"settings": map[string]any{
					"finalRules": []any{map[string]any{"action": "allow", "ip": []string{"127.0.0.1/32"}}},
				},
			},
		}),
		RateLimits: mustJSON(t, map[string]any{
			"users": map[string]any{
				emailA: map[string]int{"upMbps": 4, "downMbps": 12},
				// Zero / missing upload cap: download is limited, upload is unlimited.
				emailC: map[string]int{"downMbps": 4},
				emailD: map[string]int{"upMbps": 10, "downMbps": 10},
				emailE: map[string]int{"upMbps": 4, "downMbps": 12},
			},
			"inbounds": map[string]any{
				// Stricter than user D's 10/10 in the download direction only.
				capTag: map[string]int{"downMbps": 3},
			},
		}),
		InboundConfigs: []xray.InboundConfig{
			vlessInbound(plainPort, plainTag,
				map[string]any{"id": idA.String(), "email": emailA},
				map[string]any{"id": idC.String(), "email": emailC},
			),
			vlessInbound(capPort, capTag,
				map[string]any{"id": idD.String(), "email": emailD},
			),
			{
				// Trojan goes through the dispatcher's Dispatch/getLink path
				// (VLESS uses DispatchLink/WrapLink), exercising both wrappers.
				Listen:   mustJSON(t, "127.0.0.1"),
				Port:     trojanPort,
				Protocol: "trojan",
				Tag:      "speed-trojan",
				Settings: mustJSON(t, map[string]any{
					"clients": []any{map[string]any{"password": "speed-pass", "email": emailE}},
				}),
			},
		},
	}
	process := xray.NewTestProcess(cfg, filepath.Join(dir, "config.json"))
	if err := process.Start(); err != nil {
		t.Fatalf("start xray: %v", err)
	}
	t.Cleanup(func() { _ = process.Stop() })
	waitForSpeedLimitProxy(t, plainPort)
	waitForSpeedLimitProxy(t, capPort)
	waitForSpeedLimitProxy(t, trojanPort)

	measuredMbps := func(size int, elapsed time.Duration) float64 {
		return float64(size) * 8 / 1e6 / elapsed.Seconds()
	}
	assertElapsed := func(name string, size int, elapsed time.Duration, minElapsed, maxElapsed time.Duration) {
		t.Helper()
		t.Logf("%s: %d bytes in %v (%.2f Mbps)", name, size, elapsed, measuredMbps(size, elapsed))
		if elapsed < minElapsed || elapsed > maxElapsed {
			t.Fatalf("%s took %v, want between %v and %v (%.2f Mbps)", name, elapsed, minElapsed, maxElapsed, measuredMbps(size, elapsed))
		}
	}

	// Download: 12 Mbps cap. 1.5 MB minus the 150 KB burst takes ~0.9s; an
	// unlimited path finishes in milliseconds and a swapped 4 Mbps cap ~2.9s.
	const downloadA = 1_500_000
	elapsed := measureVLESSDownload(t, idA, plainPort, originPort, downloadA)
	assertElapsed("A download (12 Mbps)", downloadA, elapsed, 550*time.Millisecond, 2200*time.Millisecond)

	// Upload: 4 Mbps cap. 600 KB minus the 50 KB burst takes ~1.1s; a swapped
	// 12 Mbps cap would take ~0.3s.
	const uploadA = 600_000
	elapsed = measureVLESSUpload(t, idA, plainPort, originPort, uploadA)
	assertElapsed("A upload (4 Mbps)", uploadA, elapsed, 720*time.Millisecond, 2500*time.Millisecond)

	// Inbound download cap (3 Mbps) must win over user D's 10 Mbps cap.
	const downloadD = 400_000
	elapsed = measureVLESSDownload(t, idD, capPort, originPort, downloadD)
	assertElapsed("D download (inbound cap 3 Mbps)", downloadD, elapsed, 620*time.Millisecond, 2500*time.Millisecond)

	// User C has only a download cap: download is throttled to 4 Mbps while
	// upload (0 = unlimited) stays fast.
	const downloadC = 400_000
	elapsed = measureVLESSDownload(t, idC, plainPort, originPort, downloadC)
	assertElapsed("C download (4 Mbps)", downloadC, elapsed, 420*time.Millisecond, 1800*time.Millisecond)

	const uploadC = 600_000
	elapsed = measureVLESSUpload(t, idC, plainPort, originPort, uploadC)
	t.Logf("C upload (unlimited): %d bytes in %v (%.2f Mbps)", uploadC, elapsed, measuredMbps(uploadC, elapsed))
	if elapsed > 550*time.Millisecond {
		t.Fatalf("C upload took %v, want fast unlimited transfer", elapsed)
	}

	// Trojan exercises the getLink path with the same separate 4/12 caps.
	elapsed = measureTrojanDownload(t, "speed-pass", trojanPort, originPort, downloadA)
	assertElapsed("E trojan download (12 Mbps)", downloadA, elapsed, 550*time.Millisecond, 2200*time.Millisecond)
	elapsed = measureTrojanUpload(t, "speed-pass", trojanPort, originPort, uploadA)
	assertElapsed("E trojan upload (4 Mbps)", uploadA, elapsed, 720*time.Millisecond, 2500*time.Millisecond)
}

func installSpeedLimitTestBinary(t *testing.T, bin, dir string) {
	t.Helper()
	target := filepath.Join(dir, xray.GetBinaryName())
	names := []string{target}
	if runtime.GOOS == "windows" {
		// Windows exec resolution appends .exe to the extension-less
		// GetBinaryName(), so place the binary under both names.
		names = append(names, target+".exe")
	}
	for _, name := range names {
		if err := os.Symlink(bin, name); err == nil {
			continue
		}
		in, err := os.Open(bin)
		if err != nil {
			t.Fatal(err)
		}
		out, err := os.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			_ = in.Close()
			t.Fatal(err)
		}
		_, copyErr := io.Copy(out, in)
		_ = in.Close()
		if closeErr := out.Close(); copyErr == nil {
			copyErr = closeErr
		}
		if copyErr != nil {
			t.Fatal(copyErr)
		}
	}
}

func startSpeedLimitOrigin(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveSpeedLimitOrigin(conn)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func serveSpeedLimitOrigin(conn net.Conn) {
	defer conn.Close()
	br := bufio.NewReader(conn)
	line, err := br.ReadString('\n')
	if err != nil {
		return
	}
	fields := strings.Fields(line)
	if len(fields) != 2 {
		return
	}
	size, err := strconv.Atoi(fields[1])
	if err != nil || size < 0 {
		return
	}
	switch fields[0] {
	case "U":
		if _, err := io.CopyN(io.Discard, br, int64(size)); err != nil {
			return
		}
		_, _ = conn.Write([]byte{'K'})
	case "D":
		chunk := make([]byte, 32*1024)
		for remaining := size; remaining > 0; {
			n := min(len(chunk), remaining)
			if _, err := conn.Write(chunk[:n]); err != nil {
				return
			}
			remaining -= n
		}
	}
}

func waitForSpeedLimitProxy(t *testing.T, port int) {
	t.Helper()
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	deadline := time.Now().Add(15 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp4", address, 200*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("xray proxy port %d never became ready: %v", port, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func dialSpeedLimitVLESS(t *testing.T, id uuid.UUID, proxyPort, originPort int) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(proxyPort)), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		_ = conn.Close()
		t.Fatal(err)
	}
	if _, err := conn.Write(managedVLESSHeader(id, originPort)); err != nil {
		_ = conn.Close()
		t.Fatal(err)
	}
	return conn
}

func measureVLESSDownload(t *testing.T, id uuid.UUID, proxyPort, originPort, size int) time.Duration {
	t.Helper()
	conn := dialSpeedLimitVLESS(t, id, proxyPort, originPort)
	defer conn.Close()
	start := time.Now()
	if _, err := fmt.Fprintf(conn, "D %d\n", size); err != nil {
		t.Fatal(err)
	}
	// VLESS response header (version + addons length).
	if _, err := io.ReadFull(conn, make([]byte, 2)); err != nil {
		t.Fatalf("read VLESS response header: %v", err)
	}
	if _, err := io.CopyN(io.Discard, conn, int64(size)); err != nil {
		t.Fatalf("read download payload: %v", err)
	}
	return time.Since(start)
}

func trojanConnectHeader(password string, originPort int) []byte {
	sum := sha256.Sum224([]byte(password))
	header := []byte(hex.EncodeToString(sum[:]))
	header = append(header, '\r', '\n', 1, 1, 127, 0, 0, 1)
	header = binary.BigEndian.AppendUint16(header, uint16(originPort))
	return append(header, '\r', '\n')
}

func dialSpeedLimitTrojan(t *testing.T, password string, proxyPort, originPort int) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(proxyPort)), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		_ = conn.Close()
		t.Fatal(err)
	}
	if _, err := conn.Write(trojanConnectHeader(password, originPort)); err != nil {
		_ = conn.Close()
		t.Fatal(err)
	}
	return conn
}

func measureTrojanDownload(t *testing.T, password string, proxyPort, originPort, size int) time.Duration {
	t.Helper()
	conn := dialSpeedLimitTrojan(t, password, proxyPort, originPort)
	defer conn.Close()
	start := time.Now()
	if _, err := fmt.Fprintf(conn, "D %d\n", size); err != nil {
		t.Fatal(err)
	}
	if _, err := io.CopyN(io.Discard, conn, int64(size)); err != nil {
		t.Fatalf("read trojan download payload: %v", err)
	}
	return time.Since(start)
}

func measureTrojanUpload(t *testing.T, password string, proxyPort, originPort, size int) time.Duration {
	t.Helper()
	conn := dialSpeedLimitTrojan(t, password, proxyPort, originPort)
	defer conn.Close()
	payload := bytes.Repeat([]byte{'x'}, size)
	start := time.Now()
	if _, err := fmt.Fprintf(conn, "U %d\n", size); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(payload); err != nil {
		t.Fatalf("write trojan upload payload: %v", err)
	}
	var ack [1]byte
	if _, err := io.ReadFull(conn, ack[:]); err != nil {
		t.Fatalf("read trojan upload ack: %v", err)
	}
	if ack[0] != 'K' {
		t.Fatalf("unexpected trojan upload ack %q", ack)
	}
	return time.Since(start)
}

func measureVLESSUpload(t *testing.T, id uuid.UUID, proxyPort, originPort, size int) time.Duration {
	t.Helper()
	conn := dialSpeedLimitVLESS(t, id, proxyPort, originPort)
	defer conn.Close()
	payload := bytes.Repeat([]byte{'x'}, size)
	start := time.Now()
	if _, err := fmt.Fprintf(conn, "U %d\n", size); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(payload); err != nil {
		t.Fatalf("write upload payload: %v", err)
	}
	// Response header + 1-byte origin acknowledgement sent after it received
	// all bytes, so the elapsed time covers the throttled uplink end to end.
	var ack [3]byte
	if _, err := io.ReadFull(conn, ack[:]); err != nil {
		t.Fatalf("read upload ack: %v", err)
	}
	if ack[2] != 'K' {
		t.Fatalf("unexpected upload ack %q", ack)
	}
	return time.Since(start)
}
