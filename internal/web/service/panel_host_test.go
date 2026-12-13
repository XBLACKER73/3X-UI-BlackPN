package service

import (
	"path/filepath"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
)

// The panel builds a subscription link from the host the browser used, so the
// bot replays exactly that host instead of falling back to the machine name.
func TestPanelHostIsRememberedAcrossReads(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))

	RecordPanelHost("203.0.113.9:2053")
	if got := LastPanelHost(); got != "203.0.113.9:2053" {
		t.Fatalf("LastPanelHost() = %q, want the recorded request host", got)
	}

	// A later visit on another address replaces it: the newest one is the panel's
	// current link.
	RecordPanelHost("panel.example.com")
	if got := LastPanelHost(); got != "panel.example.com" {
		t.Fatalf("LastPanelHost() = %q, want the newest host", got)
	}
}

// A loopback or unspecified host only exists on the server; replaying it would
// hand the buyer an unreachable link.
func TestPanelHostIgnoresHostsNoBuyerCanReach(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))

	for _, host := range []string{
		"", "   ", "localhost:2053", "127.0.0.1:2053", "127.0.0.53", "[::1]:2053", "0.0.0.0:2053", "[::]:2053",
	} {
		RecordPanelHost(host)
		if got := LastPanelHost(); got != "" {
			t.Fatalf("RecordPanelHost(%q) stored %q, want nothing", host, got)
		}
	}

	// A private or public address is a real answer, so it is kept.
	RecordPanelHost("192.168.1.20:2053")
	if got := LastPanelHost(); got != "192.168.1.20:2053" {
		t.Fatalf("LastPanelHost() = %q, want the LAN address", got)
	}
}
