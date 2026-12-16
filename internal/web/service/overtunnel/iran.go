package overtunnel

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	xssh "golang.org/x/crypto/ssh"
)

const iranKeyComment = "bpn-monitor"

type iranConnection struct {
	IP      string `json:"ip"`
	SSHPort int    `json:"sshPort"`
	SSHUser string `json:"sshUser"`
}

// ConnectMonitoringRequest verifies the Iran SSH login, installs the panel's
// monitoring key there, and saves the connection for live monitoring.
type ConnectMonitoringRequest struct {
	IranIP  string `json:"iranIp"`
	SSHPort int    `json:"sshPort"`
	SSHUser string `json:"sshUser"`
	SSHPass string `json:"sshPass"`
}

// MonitorConnectResult reports whether the Iran monitoring connection is ready.
type MonitorConnectResult struct {
	OK      bool       `json:"ok"`
	Message string     `json:"message"`
	Iran    IranStatus `json:"iran"`
}

type authorizePayload struct {
	RemoteIP  string `json:"remote_ip"`
	SSHPort   int    `json:"ssh_port"`
	SSHUser   string `json:"ssh_user"`
	SSHPass   string `json:"ssh_pass"`
	PublicKey string `json:"public_key"`
}

type authorizeRaw struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

func writePrivateFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".iran-conn-*.tmp")
	if err != nil {
		return err
	}
	name := file.Name()
	remove := true
	defer func() {
		if remove {
			_ = os.Remove(name)
		}
	}()
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	remove = false
	return nil
}

func (s *Service) loadIranConnection() (iranConnection, bool) {
	if s.iranPath == "" {
		return iranConnection{}, false
	}
	data, err := os.ReadFile(s.iranPath)
	if err != nil {
		return iranConnection{}, false
	}
	var conn iranConnection
	if err := json.Unmarshal(data, &conn); err != nil {
		return iranConnection{}, false
	}
	ip, err := normalizeIP(conn.IP)
	if err != nil {
		return iranConnection{}, false
	}
	port, err := normalizeSSHPort(conn.SSHPort)
	if err != nil {
		return iranConnection{}, false
	}
	user, err := normalizeSSHUser(conn.SSHUser)
	if err != nil {
		return iranConnection{}, false
	}
	return iranConnection{IP: ip, SSHPort: port, SSHUser: user}, true
}

func (s *Service) saveIranConnection(conn iranConnection) error {
	if s.iranPath == "" {
		return errors.New("monitoring connection path is not configured")
	}
	data, err := json.Marshal(iranConnection{IP: conn.IP, SSHPort: conn.SSHPort, SSHUser: conn.SSHUser})
	if err != nil {
		return err
	}
	return writePrivateFile(s.iranPath, data)
}

func (s *Service) ensureIranKey() (string, error) {
	if s.iranKeyPath == "" {
		return "", errors.New("monitoring key path is not configured")
	}
	pubPath := s.iranKeyPath + ".pub"
	if s.fileExists(s.iranKeyPath) && s.fileExists(pubPath) {
		if data, err := os.ReadFile(pubPath); err == nil {
			if key := strings.TrimSpace(string(data)); strings.HasPrefix(key, "ssh-ed25519 ") {
				return key, nil
			}
		}
	}
	accountPub, accountPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", fmt.Errorf("generate monitoring key: %w", err)
	}
	block, err := xssh.MarshalPrivateKey(accountPriv, iranKeyComment)
	if err != nil {
		return "", fmt.Errorf("encode monitoring key: %w", err)
	}
	pub, err := xssh.NewPublicKey(accountPub)
	if err != nil {
		return "", fmt.Errorf("encode monitoring public key: %w", err)
	}
	line := strings.TrimSpace(string(xssh.MarshalAuthorizedKey(pub))) + " " + iranKeyComment
	if err := writePrivateFile(s.iranKeyPath, pem.EncodeToMemory(block)); err != nil {
		return "", fmt.Errorf("save monitoring key: %w", err)
	}
	if err := writePrivateFile(pubPath, []byte(line+"\n")); err != nil {
		return "", fmt.Errorf("save monitoring public key: %w", err)
	}
	return line, nil
}

// ConnectMonitoring authorizes the panel monitoring key on the Iran server.
func (s *Service) ConnectMonitoring(ctx context.Context, req ConnectMonitoringRequest) (*MonitorConnectResult, error) {
	if err := s.ensureEnv(); err != nil {
		return nil, err
	}
	test := TestSSHRequest{
		RemoteIP: req.IranIP,
		SSHPort:  req.SSHPort,
		SSHUser:  req.SSHUser,
		SSHPass:  req.SSHPass,
	}
	if err := test.validate(); err != nil {
		return nil, err
	}
	pubKey, err := s.ensureIranKey()
	if err != nil {
		return nil, err
	}
	if err := s.EnsureInstalled(ctx); err != nil {
		return nil, err
	}
	secretPath, err := s.writeSecret(authorizePayload{
		RemoteIP:  test.RemoteIP,
		SSHPort:   test.SSHPort,
		SSHUser:   test.SSHUser,
		SSHPass:   test.SSHPass,
		PublicKey: pubKey,
	})
	if err != nil {
		return nil, err
	}
	defer os.Remove(secretPath)
	stdout, stderr, err := s.runCommand(ctx, "python3", []string{s.deployPath, "--authorize", secretPath}, nil, sshTestTimeout, nil)
	cleanOut := strings.TrimSpace(scrub(test.SSHPass, stdout))
	if cleanOut == "" {
		return nil, fmt.Errorf("monitoring setup failed: %s", scrub(test.SSHPass, execErrText(stderr, err)))
	}
	var raw authorizeRaw
	if jerr := json.Unmarshal([]byte(cleanOut), &raw); jerr != nil {
		if err != nil {
			return nil, fmt.Errorf("monitoring setup failed: %s", scrub(test.SSHPass, execErrText(stderr, err)))
		}
		return nil, fmt.Errorf("unexpected monitoring setup response: %s", scrub(test.SSHPass, firstLine(cleanOut)))
	}
	result := &MonitorConnectResult{
		OK:      raw.OK,
		Message: scrub(test.SSHPass, raw.Message),
	}
	if !raw.OK {
		return result, nil
	}
	conn := iranConnection{IP: test.RemoteIP, SSHPort: test.SSHPort, SSHUser: test.SSHUser}
	if err := s.saveIranConnection(conn); err != nil {
		return nil, fmt.Errorf("save monitoring connection: %w", err)
	}
	s.metricsMu.Lock()
	s.metrics = nil
	s.metricsMu.Unlock()
	result.Iran = IranStatus{
		Configured: true,
		IP:         conn.IP,
		SSHPort:    conn.SSHPort,
		SSHUser:    conn.SSHUser,
	}
	return result, nil
}
