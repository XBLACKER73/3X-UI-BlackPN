// Package overtunnel drives the Overal-Tun v6 engine from the panel.
//
// The panel server is always the Kharej (foreign) side of the tunnel and the
// remote Iran server is configured over SSH through the engine's own
// zero-touch deploy helper. The SSH password is only ever handed to that
// helper through a 0600 temporary JSON file (which the helper unlinks) and is
// scrubbed from every log line returned to the panel.
package overtunnel

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/mhsanaei/3x-ui/v3/internal/config"
)

//go:embed assets/tunnel.sh
var tunnelScript []byte

const (
	defaultCommandPath = "/usr/local/bin/over-tun"
	defaultDeployPath  = "/usr/local/bin/overtun-deploy.py"
	maxJobLogBytes     = 256 << 10
	maxJobs            = 20
	deployTimeout      = 15 * time.Minute
	commandTimeout     = 2 * time.Minute
	sshTestTimeout     = 45 * time.Second
)

var (
	ansiRe       = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	forbiddenRe  = regexp.MustCompile("['\"`$\\\\;&|<>(){}*?\\[\\]#=]")
	portsRe      = regexp.MustCompile(`^\d{1,5}(,\d{1,5})*$`)
	sshUserRe    = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)
	domainRe     = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	tunnelIDRe   = regexp.MustCompile(`^(main|t([2-9]|1[0-9]|20))$`)
	validMethods = map[string]bool{
		"auto": true, "spoof-auto": true, "faketcp": true,
		"icmp": true, "wss": true, "tls": true, "stealth": true,
	}
	validModes = map[string]bool{"medium": true, "turbo": true, "advanced": true}
)

// execFunc runs a local command. When onLine is non-nil, complete output lines
// are delivered to it as they are produced.
type execFunc func(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (stdout, stderr string, err error)

// Service manages local Overal-Tun tunnels and remote Iran deployments.
type Service struct {
	commandPath    string
	deployPath     string
	secretDir      string
	goos           string
	isRoot         func() bool
	lookPath       func(string) (string, error)
	exec           execFunc
	findSystemdRun func() (string, error)
	localIP        func() string
	now            func() time.Time

	iranPath    string
	iranKeyPath string
	metricsPath string

	installMu sync.Mutex

	mu       sync.Mutex
	jobs     map[string]*Job
	jobOrder []string
	activeID string

	metricsMu sync.Mutex
	metrics   *metricsState
}

// NewService builds a Service wired to the real host.
func NewService() *Service {
	return &Service{
		commandPath:    defaultCommandPath,
		deployPath:     defaultDeployPath,
		secretDir:      defaultSecretDir(),
		goos:           runtime.GOOS,
		isRoot:         func() bool { return os.Geteuid() == 0 },
		lookPath:       exec.LookPath,
		exec:           defaultExec,
		findSystemdRun: locateSystemdRun,
		localIP:        detectLocalIP,
		now:            time.Now,
		iranPath:       filepath.Join(config.GetDBFolderPath(), "overtun-iran.json"),
		iranKeyPath:    filepath.Join(config.GetDBFolderPath(), "overtun-monitor-key"),
		metricsPath:    filepath.Join(config.GetDBFolderPath(), "overtun-metrics.json"),
		jobs:           map[string]*Job{},
	}
}

// Tunnel is one installed tunnel as reported by `over-tun list`.
type Tunnel struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Role      string `json:"role"`
	Transport string `json:"transport"`
	Port      string `json:"port"`
	Ports     string `json:"ports"`
	Active    string `json:"active"`
}

// Job is a background deployment with its scrubbed log.
type Job struct {
	ID         string `json:"id"`
	Action     string `json:"action"`
	Running    bool   `json:"running"`
	Success    bool   `json:"success"`
	Message    string `json:"message"`
	Log        string `json:"log"`
	StartedAt  int64  `json:"startedAt"`
	FinishedAt int64  `json:"finishedAt,omitempty"`
}

// Status reports whether the engine can run here and whether it is installed.
type StatusResponse struct {
	Available   bool   `json:"available"`
	Reason      string `json:"reason,omitempty"`
	Installed   bool   `json:"installed"`
	EngineReady bool   `json:"engineReady"`
	LocalIP     string `json:"localIp,omitempty"`
	Busy        bool   `json:"busy"`
	ActiveJob   *Job   `json:"activeJob,omitempty"`
}

// TestSSHRequest asks the deploy helper to verify the remote SSH login.
type TestSSHRequest struct {
	RemoteIP string `json:"remoteIp"`
	SSHPort  int    `json:"sshPort"`
	SSHUser  string `json:"sshUser"`
	SSHPass  string `json:"sshPass"`
}

// SSHTestResult is the parsed reply from the deploy helper's --test mode.
type SSHTestResult struct {
	OK         bool   `json:"ok"`
	Output     string `json:"output"`
	Arch       string `json:"arch,omitempty"`
	Cores      int    `json:"cores,omitempty"`
	RAMMB      int    `json:"ramMb,omitempty"`
	OS         string `json:"os,omitempty"`
	HasOverTun bool   `json:"hasOvertun"`
}

// DeployRequest describes a zero-touch deployment from this Kharej panel to
// the remote Iran server.
type DeployRequest struct {
	IranIP     string `json:"iranIp"`
	KharejIP   string `json:"kharejIp"`
	SSHPort    int    `json:"sshPort"`
	SSHUser    string `json:"sshUser"`
	SSHPass    string `json:"sshPass"`
	Name       string `json:"name"`
	Method     string `json:"method"`
	Mode       string `json:"mode"`
	TPort      string `json:"tport"`
	Ports      string `json:"ports"`
	UDP        bool   `json:"udp"`
	Domain     string `json:"domain"`
	AutoShield bool   `json:"autoShield"`
	AutoIPLock bool   `json:"autoIpLock"`
}

// ActionRequest is a lifecycle or tuning command against one tunnel.
type ActionRequest struct {
	ID     string `json:"id"`
	Action string `json:"action"`
	Value  string `json:"value"`
}

// ActionResult carries the engine's output; Success is the command's own
// result, independent of the HTTP/API envelope.
type ActionResult struct {
	Success bool   `json:"success"`
	Output  string `json:"output"`
}

type testPayload struct {
	RemoteIP string `json:"remote_ip"`
	SSHPort  int    `json:"ssh_port"`
	SSHUser  string `json:"ssh_user"`
	SSHPass  string `json:"ssh_pass"`
}

type deployPayload struct {
	LocalRole     string `json:"local_role"`
	IranIP        string `json:"iran_ip"`
	KharejIP      string `json:"kharej_ip"`
	SSHPort       int    `json:"ssh_port"`
	SSHUser       string `json:"ssh_user"`
	SSHPass       string `json:"ssh_pass"`
	Method        string `json:"method"`
	Name          string `json:"name"`
	Mode          string `json:"mode"`
	TPort         string `json:"tport"`
	Ports         string `json:"ports"`
	UDP           bool   `json:"udp"`
	Domain        string `json:"domain"`
	AutoShield    bool   `json:"auto_shield"`
	AutoIPLock    bool   `json:"auto_iplock"`
	MonitorPubKey string `json:"monitor_pubkey"`
}

type sshTestRaw struct {
	OK         bool   `json:"ok"`
	Output     string `json:"output"`
	Arch       string `json:"arch"`
	Cores      int    `json:"cores"`
	RAMMB      int    `json:"ram_mb"`
	OS         string `json:"os"`
	HasOverTun bool   `json:"has_overtun"`
}

func defaultSecretDir() string {
	if info, err := os.Stat("/run"); err == nil && info.IsDir() {
		return "/run"
	}
	return os.TempDir()
}

func detectLocalIP() string {
	conn, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(context.Background(), "udp4", "1.1.1.1:80")
	if err == nil {
		defer conn.Close()
		if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok && addr.IP != nil && !addr.IP.IsUnspecified() {
			return addr.IP.String()
		}
	}
	addrs, err := net.InterfaceAddrs()
	if err == nil {
		for _, addr := range addrs {
			if ipn, ok := addr.(*net.IPNet); ok && !ipn.IP.IsLoopback() && ipn.IP.To4() != nil {
				return ipn.IP.String()
			}
		}
	}
	return ""
}

// locateSystemdRun reports whether this host can launch transient systemd units.
// Inside the panel service ProtectSystem=full makes /usr and /etc read-only, so
// Overal-Tun installs and engine actions must run outside that sandbox via
// systemd-run, just like the web updater.
func locateSystemdRun() (string, error) {
	if info, err := os.Stat("/run/systemd/system"); err != nil || !info.IsDir() {
		return "", errors.New("systemd is not running")
	}
	return exec.LookPath("systemd-run")
}

// systemdRunUnavailable matches failures to reach the systemd manager (e.g. a
// container without systemd) so runCommand can fall back to a direct child.
func systemdRunUnavailable(text string) bool {
	trimmed := strings.TrimSpace(text)
	return strings.HasPrefix(trimmed, "System has not been booted with systemd") ||
		strings.HasPrefix(trimmed, "Failed to connect to bus") ||
		strings.HasPrefix(trimmed, "Failed to determine whether bus is available")
}

// runCommand executes a host command. On a systemd host it runs in a transient
// unit outside the panel service sandbox; otherwise it falls back to a direct
// child process (writable filesystems in containers/non-systemd hosts).
func (s *Service) runCommand(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (string, string, error) {
	if s.findSystemdRun == nil {
		return s.exec(ctx, name, args, env, timeout, onLine)
	}
	systemdRun, err := s.findSystemdRun()
	if err != nil || systemdRun == "" {
		return s.exec(ctx, name, args, env, timeout, onLine)
	}
	command := name
	if !filepath.IsAbs(command) && s.lookPath != nil {
		if resolved, lookErr := s.lookPath(name); lookErr == nil {
			command = resolved
		}
	}
	runArgs := []string{
		"--quiet",
		"--pipe",
		"--wait",
		"--unit", "bpn-overtun-" + newJobID(),
	}
	for _, kv := range env {
		runArgs = append(runArgs, "--setenv", kv)
	}
	runArgs = append(runArgs, command)
	runArgs = append(runArgs, args...)
	stdout, stderr, runErr := s.exec(ctx, systemdRun, runArgs, nil, timeout, onLine)
	if runErr != nil && systemdRunUnavailable(stdout+"\n"+stderr) {
		return s.exec(ctx, name, args, env, timeout, onLine)
	}
	return stdout, stderr, runErr
}

// defaultExec runs a command with an optional timeout and line streaming.
func defaultExec(ctx context.Context, name string, args []string, env []string, timeout time.Duration, onLine func(string)) (string, string, error) {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, name, args...)
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	var outBuf, errBuf bytes.Buffer
	var writer *lineWriter
	if onLine != nil {
		writer = &lineWriter{emit: onLine}
		cmd.Stdout = io.MultiWriter(&outBuf, writer)
		cmd.Stderr = io.MultiWriter(&errBuf, writer)
	} else {
		cmd.Stdout = &outBuf
		cmd.Stderr = &errBuf
	}
	err := cmd.Run()
	if writer != nil {
		writer.Flush()
	}
	stdout := outBuf.String()
	stderr := errBuf.String()
	if ctx.Err() == context.DeadlineExceeded {
		if stdout == "" && stderr == "" {
			stderr = "command timed out"
		}
		if err == nil {
			err = errors.New("command timed out")
		}
	}
	return stdout, stderr, err
}

type lineWriter struct {
	mu   sync.Mutex
	buf  []byte
	emit func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		idx := bytes.IndexByte(w.buf, '\n')
		if idx < 0 {
			break
		}
		line := strings.TrimRight(string(w.buf[:idx]), "\r")
		w.buf = w.buf[idx+1:]
		if w.emit != nil {
			w.emit(line)
		}
	}
	return len(p), nil
}

// Flush emits any trailing partial line.
func (w *lineWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buf) == 0 {
		return
	}
	line := strings.TrimRight(string(w.buf), "\r\n")
	w.buf = nil
	if line != "" && w.emit != nil {
		w.emit(line)
	}
}

func stripANSI(text string) string {
	return ansiRe.ReplaceAllString(text, "")
}

// scrub removes the SSH password and terminal escape sequences from text.
func scrub(password, text string) string {
	clean := stripANSI(text)
	if password != "" {
		clean = strings.ReplaceAll(clean, password, "***")
	}
	return clean
}

func execErrText(stderr string, err error) string {
	if msg := strings.TrimSpace(stripANSI(stderr)); msg != "" {
		return msg
	}
	if err != nil {
		return err.Error()
	}
	return "unknown error"
}

func (s *Service) fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func (s *Service) environmentReason() string {
	if s.goos != "linux" {
		return "Overal-Tun is only available when the panel runs on a Linux server"
	}
	if s.isRoot == nil || !s.isRoot() {
		return "the panel process must run as root to manage Overal-Tun"
	}
	return ""
}

func (s *Service) ensureEnv() error {
	if reason := s.environmentReason(); reason != "" {
		return errors.New(reason)
	}
	if _, err := s.lookPath("python3"); err != nil {
		return errors.New("python3 is required on the panel server for Overal-Tun")
	}
	return nil
}

// Status inspects the host without changing it.
func (s *Service) Status() StatusResponse {
	status := StatusResponse{Available: true}
	if reason := s.environmentReason(); reason != "" {
		status.Available = false
		status.Reason = reason
	}
	if status.Available {
		status.Installed = s.fileExists(s.commandPath)
		status.EngineReady = s.fileExists(s.deployPath)
		if s.localIP != nil {
			status.LocalIP = s.localIP()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activeID != "" {
		if job := s.jobs[s.activeID]; job != nil && job.Running {
			status.Busy = true
			cp := *job
			status.ActiveJob = &cp
		}
	}
	return status
}

// installEngineScript installs a staged copy of the engine into the target
// directory, refreshes its aliases and, when needed, creates the deploy helper.
// It runs outside the panel service sandbox via runCommand.
const installEngineScript = `set -eu
stage="$1"
target="$2"
deploy="$3"
bin_dir=$(dirname -- "$target")
mkdir -p -- "$bin_dir"
tmp="$target.tmp.$$"
trap 'rm -f -- "$tmp"' EXIT
cp -- "$stage" "$tmp"
chmod 0755 -- "$tmp"
mv -f -- "$tmp" "$target"
trap - EXIT
for alias in overtun Over-Tun; do
	link="$bin_dir/$alias"
	if [ "$link" != "$target" ] && [ ! "$link" -ef "$target" ]; then
		ln -sfn -- "$target" "$link"
	fi
done
bash -c 'source "$1" && write_deploy_engine' _ "$target"
test -f "$deploy"
`

func (s *Service) stageEngine() (string, error) {
	file, err := os.CreateTemp("", "overtun-engine-*.sh")
	if err != nil {
		return "", err
	}
	name := file.Name()
	if _, err := file.Write(tunnelScript); err != nil {
		_ = file.Close()
		_ = os.Remove(name)
		return "", err
	}
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		_ = os.Remove(name)
		return "", err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

// Install writes the bundled tunnel engine and prepares the deploy helper on
// the panel host. It is safe to call repeatedly.
func (s *Service) Install(ctx context.Context) error {
	if reason := s.environmentReason(); reason != "" {
		return errors.New(reason)
	}
	s.installMu.Lock()
	defer s.installMu.Unlock()

	binDir := filepath.Dir(s.commandPath)
	current, readErr := os.ReadFile(s.commandPath)
	upToDate := readErr == nil && bytes.Equal(current, tunnelScript) && s.fileExists(s.deployPath)
	if upToDate {
		aliasesOK := true
		for _, alias := range []string{"overtun", "Over-Tun"} {
			if !s.fileExists(filepath.Join(binDir, alias)) {
				aliasesOK = false
				break
			}
		}
		if aliasesOK {
			return nil
		}
	}
	staged, err := s.stageEngine()
	if err != nil {
		return fmt.Errorf("stage tunnel engine: %w", err)
	}
	defer os.Remove(staged)
	if _, stderr, err := s.runCommand(ctx, "bash", []string{"-c", installEngineScript, "_", staged, s.commandPath, s.deployPath}, nil, commandTimeout, nil); err != nil {
		return fmt.Errorf("install tunnel engine: %s", execErrText(stderr, err))
	}
	if !s.fileExists(s.commandPath) {
		return errors.New("the tunnel engine was not created")
	}
	if !s.fileExists(s.deployPath) {
		return errors.New("the tunnel deploy helper was not created")
	}
	return nil
}

// EnsureInstalled installs or refreshes the bundled engine before an operation.
func (s *Service) EnsureInstalled(ctx context.Context) error {
	current, err := os.ReadFile(s.commandPath)
	if err == nil && bytes.Equal(current, tunnelScript) && s.fileExists(s.deployPath) {
		return nil
	}
	return s.Install(ctx)
}

func (s *Service) writeSecret(payload any) (string, error) {
	dir := s.secretDir
	if dir == "" {
		dir = os.TempDir()
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("prepare secret directory: %w", err)
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("encode payload: %w", err)
	}
	file, err := os.CreateTemp(dir, "overtun-sec-*.json")
	if err != nil {
		return "", fmt.Errorf("create secret payload: %w", err)
	}
	name := file.Name()
	fail := func(err error) (string, error) {
		_ = file.Close()
		_ = os.Remove(name)
		return "", err
	}
	if err := file.Chmod(0o600); err != nil {
		return fail(fmt.Errorf("secure secret payload: %w", err))
	}
	if _, err := file.Write(data); err != nil {
		return fail(fmt.Errorf("write secret payload: %w", err))
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(name)
		return "", fmt.Errorf("close secret payload: %w", err)
	}
	return name, nil
}

func normalizeIP(raw string) (string, error) {
	ip := strings.TrimSpace(raw)
	if strings.HasPrefix(ip, "[") && strings.HasSuffix(ip, "]") {
		ip = strings.TrimSuffix(strings.TrimPrefix(ip, "["), "]")
	}
	if ip == "" {
		return "", errors.New("IP address is required")
	}
	if net.ParseIP(ip) == nil {
		return "", fmt.Errorf("invalid IP address: %s", raw)
	}
	return ip, nil
}

func normalizeSSHPort(port int) (int, error) {
	if port == 0 {
		return 22, nil
	}
	if port < 1 || port > 65535 {
		return 0, errors.New("SSH port must be between 1 and 65535")
	}
	return port, nil
}

func normalizeSSHUser(user string) (string, error) {
	user = strings.TrimSpace(user)
	if user == "" {
		return "root", nil
	}
	if !sshUserRe.MatchString(user) {
		return "", errors.New("invalid SSH username")
	}
	return user, nil
}

func validateSSHPass(password string) error {
	if password == "" {
		return errors.New("SSH password is required")
	}
	if strings.ContainsRune(password, 0) {
		return errors.New("SSH password contains an unsupported character")
	}
	if len(password) > 1024 {
		return errors.New("SSH password is too long")
	}
	return nil
}

func validTunnelName(name string) bool {
	if utf8.RuneCountInString(name) > 24 {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return !forbiddenRe.MatchString(name)
}

func isReservedPort(port int) bool {
	return (port >= 7400 && port <= 7420) ||
		(port >= 7500 && port <= 7520) ||
		(port >= 17400 && port <= 17620)
}

func parsePortNumber(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, errors.New("port is required")
	}
	port, err := strconv.Atoi(raw)
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("invalid port: %s", raw)
	}
	if isReservedPort(port) {
		return 0, fmt.Errorf("port %d is reserved for Overal-Tun", port)
	}
	return port, nil
}

func normalizePorts(raw string) (string, error) {
	cleaned := strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, strings.TrimSpace(raw))
	if !portsRe.MatchString(cleaned) {
		return "", errors.New("service ports must be a comma-separated list like 2022,2053")
	}
	seen := map[int]bool{}
	for _, part := range strings.Split(cleaned, ",") {
		port, err := parsePortNumber(part)
		if err != nil {
			return "", err
		}
		if seen[port] {
			return "", fmt.Errorf("duplicate service port: %d", port)
		}
		seen[port] = true
	}
	return cleaned, nil
}

func cleanDomain(raw string) string {
	value := strings.TrimSpace(strings.ToLower(raw))
	value = strings.TrimPrefix(value, "https://")
	value = strings.TrimPrefix(value, "http://")
	if idx := strings.IndexAny(value, "/?#"); idx >= 0 {
		value = value[:idx]
	}
	value = strings.TrimSuffix(value, ".")
	return value
}

func (r *TestSSHRequest) validate() error {
	ip, err := normalizeIP(r.RemoteIP)
	if err != nil {
		return fmt.Errorf("Iran server IP: %w", err)
	}
	r.RemoteIP = ip
	port, err := normalizeSSHPort(r.SSHPort)
	if err != nil {
		return err
	}
	r.SSHPort = port
	user, err := normalizeSSHUser(r.SSHUser)
	if err != nil {
		return err
	}
	r.SSHUser = user
	if err := validateSSHPass(r.SSHPass); err != nil {
		return err
	}
	return nil
}

func (r *DeployRequest) normalizeValidate(localIP string) error {
	iranIP, err := normalizeIP(r.IranIP)
	if err != nil {
		return fmt.Errorf("Iran server IP: %w", err)
	}
	r.IranIP = iranIP
	kharejIP := strings.TrimSpace(r.KharejIP)
	if kharejIP == "" {
		kharejIP = localIP
	}
	kharejIP, err = normalizeIP(kharejIP)
	if err != nil {
		return fmt.Errorf("Kharej (panel) IP could not be detected; enter it explicitly: %w", err)
	}
	r.KharejIP = kharejIP
	port, err := normalizeSSHPort(r.SSHPort)
	if err != nil {
		return err
	}
	r.SSHPort = port
	user, err := normalizeSSHUser(r.SSHUser)
	if err != nil {
		return err
	}
	r.SSHUser = user
	if err := validateSSHPass(r.SSHPass); err != nil {
		return err
	}
	r.Name = strings.TrimSpace(r.Name)
	if !validTunnelName(r.Name) {
		return errors.New("invalid tunnel name (max 24 characters, no special symbols)")
	}
	r.Method = strings.ToLower(strings.TrimSpace(r.Method))
	if r.Method == "" {
		r.Method = "auto"
	}
	if !validMethods[r.Method] {
		return errors.New("unsupported tunnel method")
	}
	r.Mode = strings.ToLower(strings.TrimSpace(r.Mode))
	if r.Mode == "" || r.Mode == "auto" {
		r.Mode = "advanced"
	}
	if !validModes[r.Mode] {
		return errors.New("speed mode must be medium, turbo or advanced")
	}
	ports, err := normalizePorts(r.Ports)
	if err != nil {
		return err
	}
	r.Ports = ports
	r.TPort = strings.ToLower(strings.TrimSpace(r.TPort))
	if r.TPort == "" {
		r.TPort = "auto"
	}
	if r.TPort != "auto" {
		tport, err := parsePortNumber(r.TPort)
		if err != nil {
			return fmt.Errorf("tunnel port: %w", err)
		}
		for _, part := range strings.Split(ports, ",") {
			if part == strconv.Itoa(tport) {
				return errors.New("the tunnel port cannot also be a service port")
			}
		}
		r.TPort = strconv.Itoa(tport)
	}
	r.Domain = cleanDomain(r.Domain)
	if r.Domain != "" {
		if len(r.Domain) > 253 || !domainRe.MatchString(r.Domain) {
			return errors.New("invalid domain / SNI")
		}
	}
	if r.Method == "stealth" && r.Domain == "" {
		return errors.New("Stealth Pro+ needs a domain pointed to the Iran server")
	}
	return nil
}

// TestSSH verifies the remote login through the deploy helper.
func (s *Service) TestSSH(ctx context.Context, req TestSSHRequest) (*SSHTestResult, error) {
	if err := s.ensureEnv(); err != nil {
		return nil, err
	}
	if err := req.validate(); err != nil {
		return nil, err
	}
	if err := s.EnsureInstalled(ctx); err != nil {
		return nil, err
	}
	secretPath, err := s.writeSecret(testPayload(req))
	if err != nil {
		return nil, err
	}
	defer os.Remove(secretPath)
	stdout, stderr, err := s.runCommand(ctx, "python3", []string{s.deployPath, "--test", secretPath}, nil, sshTestTimeout, nil)
	cleanOut := strings.TrimSpace(scrub(req.SSHPass, stdout))
	if cleanOut == "" {
		return nil, fmt.Errorf("SSH test failed: %s", scrub(req.SSHPass, execErrText(stderr, err)))
	}
	var raw sshTestRaw
	if jerr := json.Unmarshal([]byte(cleanOut), &raw); jerr != nil {
		if err != nil {
			return nil, fmt.Errorf("SSH test failed: %s", scrub(req.SSHPass, execErrText(stderr, err)))
		}
		return nil, fmt.Errorf("unexpected SSH test response: %s", scrub(req.SSHPass, firstLine(cleanOut)))
	}
	return &SSHTestResult{
		OK:         raw.OK,
		Output:     raw.Output,
		Arch:       raw.Arch,
		Cores:      raw.Cores,
		RAMMB:      raw.RAMMB,
		OS:         raw.OS,
		HasOverTun: raw.HasOverTun,
	}, nil
}

// List returns the tunnels installed on this panel (Kharej) host.
func (s *Service) List(ctx context.Context) ([]Tunnel, error) {
	if err := s.ensureEnv(); err != nil {
		return nil, err
	}
	if !s.fileExists(s.commandPath) {
		return []Tunnel{}, nil
	}
	stdout, stderr, err := s.runCommand(ctx, s.commandPath, []string{"list"}, nil, 20*time.Second, nil)
	if err != nil {
		return nil, fmt.Errorf("list tunnels: %s", execErrText(stderr, err))
	}
	return parseTunnelList(stdout), nil
}

func parseTunnelList(output string) []Tunnel {
	tunnels := []Tunnel{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(stripANSI(line))
		if line == "" {
			continue
		}
		parts := strings.Split(line, "|")
		if len(parts) < 7 {
			continue
		}
		id := strings.TrimSpace(parts[0])
		if !tunnelIDRe.MatchString(id) {
			continue
		}
		tunnels = append(tunnels, Tunnel{
			ID:        id,
			Name:      strings.TrimSpace(parts[1]),
			Role:      strings.TrimSpace(parts[2]),
			Transport: strings.TrimSpace(parts[3]),
			Port:      strings.TrimSpace(parts[4]),
			Ports:     strings.TrimSpace(parts[5]),
			Active:    strings.TrimSpace(parts[6]),
		})
	}
	return tunnels
}

func newJobID() string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(buf[:])
}

// Deploy starts a background zero-touch deployment to the remote Iran server.
func (s *Service) Deploy(ctx context.Context, req DeployRequest) (*Job, error) {
	if err := s.ensureEnv(); err != nil {
		return nil, err
	}
	localIP := ""
	if s.localIP != nil {
		localIP = s.localIP()
	}
	if err := req.normalizeValidate(localIP); err != nil {
		return nil, err
	}
	if err := s.EnsureInstalled(ctx); err != nil {
		return nil, err
	}
	monitorKey, err := s.ensureIranKey()
	if err != nil {
		return nil, err
	}
	secretPath, err := s.writeSecret(deployPayload{
		LocalRole:     "kharej",
		IranIP:        req.IranIP,
		KharejIP:      req.KharejIP,
		SSHPort:       req.SSHPort,
		SSHUser:       req.SSHUser,
		SSHPass:       req.SSHPass,
		Method:        req.Method,
		Name:          req.Name,
		Mode:          req.Mode,
		TPort:         req.TPort,
		Ports:         req.Ports,
		UDP:           req.UDP,
		Domain:        req.Domain,
		AutoShield:    req.AutoShield,
		AutoIPLock:    req.AutoIPLock,
		MonitorPubKey: monitorKey,
	})
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	if s.activeID != "" {
		if active := s.jobs[s.activeID]; active != nil && active.Running {
			s.mu.Unlock()
			_ = os.Remove(secretPath)
			return nil, errors.New("another tunnel deployment is already running")
		}
	}
	id := newJobID()
	for _, exists := s.jobs[id]; exists; _, exists = s.jobs[id] {
		id = newJobID()
	}
	job := &Job{
		ID:        id,
		Action:    "deploy",
		Running:   true,
		Message:   "Tunnel deployment started",
		StartedAt: s.now().UnixMilli(),
	}
	s.jobs[id] = job
	s.jobOrder = append(s.jobOrder, id)
	s.trimJobsLocked()
	s.activeID = id
	snapshot := *job
	s.mu.Unlock()

	conn := iranConnection{IP: req.IranIP, SSHPort: req.SSHPort, SSHUser: req.SSHUser}
	go s.runDeploy(secretPath, id, req.SSHPass, conn)
	return &snapshot, nil
}

func (s *Service) trimJobsLocked() {
	for len(s.jobOrder) > maxJobs {
		oldest := s.jobOrder[0]
		s.jobOrder = s.jobOrder[1:]
		if oldest != s.activeID {
			delete(s.jobs, oldest)
		}
	}
}

func (s *Service) runDeploy(secretPath, jobID, password string, conn iranConnection) {
	stdout, stderr, err := s.runCommand(context.Background(), "python3", []string{s.deployPath, "--run", secretPath}, nil, deployTimeout, func(line string) {
		s.appendJobLine(jobID, password, line)
	})
	_ = os.Remove(secretPath)
	cleanOut := scrub(password, stdout)
	success := err == nil
	message := "Tunnel deployed successfully"
	if success {
		if saveErr := s.saveIranConnection(conn); saveErr != nil {
			s.appendJobLine(jobID, password, "WARN: could not save the Iran server for live monitoring: "+saveErr.Error())
		}
	}
	if !success {
		message = extractError(cleanOut)
		if message == "" {
			message = scrub(password, execErrText(stderr, err))
		}
		if message == "" {
			message = "Tunnel deployment failed"
		}
		s.appendJobLine(jobID, password, "ERROR: "+message)
	}
	s.finishJob(jobID, success, message)
}

func extractError(output string) string {
	lines := strings.Split(output, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if strings.Contains(line, "ERROR:") {
			return line
		}
	}
	return ""
}

func firstLine(text string) string {
	if idx := strings.IndexByte(text, '\n'); idx >= 0 {
		return text[:idx]
	}
	if len(text) > 200 {
		return text[:200]
	}
	return text
}

func (s *Service) appendJobLine(jobID, password, line string) {
	line = scrub(password, strings.TrimRight(line, "\r\n"))
	s.mu.Lock()
	defer s.mu.Unlock()
	job := s.jobs[jobID]
	if job == nil {
		return
	}
	job.Log += line + "\n"
	if len(job.Log) > maxJobLogBytes {
		cut := len(job.Log) - maxJobLogBytes
		if idx := strings.IndexByte(job.Log[cut:], '\n'); idx >= 0 {
			cut += idx + 1
		}
		job.Log = job.Log[cut:]
	}
}

func (s *Service) finishJob(jobID string, success bool, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job := s.jobs[jobID]
	if job == nil {
		return
	}
	job.Running = false
	job.Success = success
	job.Message = message
	job.FinishedAt = s.now().UnixMilli()
	if s.activeID == jobID {
		s.activeID = ""
	}
}

// Job returns a snapshot of a deployment job.
func (s *Service) Job(id string) (*Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job, ok := s.jobs[id]
	if !ok {
		return nil, errors.New("tunnel job not found")
	}
	snapshot := *job
	return &snapshot, nil
}

// Action runs start/stop/restart/remove/rename/port/mode/spoof commands.
func (s *Service) Action(ctx context.Context, req ActionRequest) (*ActionResult, error) {
	if err := s.ensureEnv(); err != nil {
		return nil, err
	}
	if !s.fileExists(s.commandPath) {
		return nil, errors.New("Overal-Tun is not installed on the panel server")
	}
	id := strings.TrimSpace(req.ID)
	action := strings.TrimSpace(req.Action)
	value := strings.TrimSpace(req.Value)
	var args []string
	needID := func() error {
		if !tunnelIDRe.MatchString(id) {
			return errors.New("invalid tunnel id")
		}
		return nil
	}
	switch action {
	case "start", "stop", "restart":
		if err := needID(); err != nil {
			return nil, err
		}
		args = []string{"-t", id, action}
	case "remove":
		if err := needID(); err != nil {
			return nil, err
		}
		args = []string{"-t", id, "remove-tunnel"}
	case "rename":
		if err := needID(); err != nil {
			return nil, err
		}
		if value == "" || !validTunnelName(value) {
			return nil, errors.New("invalid tunnel name (max 24 characters, no special symbols)")
		}
		args = []string{"-t", id, "rename", value}
	case "portAdd", "portDel":
		if err := needID(); err != nil {
			return nil, err
		}
		port, err := parsePortNumber(value)
		if err != nil {
			return nil, err
		}
		sub := "port-add"
		if action == "portDel" {
			sub = "port-del"
		}
		args = []string{"-t", id, sub, strconv.Itoa(port)}
	case "mode":
		if !validModes[value] {
			return nil, errors.New("speed mode must be medium, turbo or advanced")
		}
		args = []string{"mode", value}
	case "spoofOn":
		sni := value
		if sni == "" {
			sni = "www.aparat.com"
		}
		if len(sni) > 100 || !domainRe.MatchString(sni) {
			return nil, errors.New("invalid decoy SNI")
		}
		args = []string{"spoof", "on", "combo", sni, "4", "1", "auto"}
	case "spoofOff":
		args = []string{"spoof", "off"}
	default:
		return nil, errors.New("unsupported tunnel action")
	}
	stdout, stderr, err := s.runCommand(ctx, s.commandPath, args, nil, commandTimeout, nil)
	output := strings.TrimSpace(stripANSI(stdout + stderr))
	if err != nil && output == "" {
		output = execErrText(stderr, err)
	}
	return &ActionResult{Success: err == nil, Output: output}, nil
}
