package service

import (
	"net"
	"strings"
	"sync"

	"gorm.io/gorm"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
)

// panelHostSettingKey stores the last host the panel UI was opened on.
//
// The panel builds a client's subscription link from the request host (see
// BuildSubURIBase and GetPanelSubscriptionLinks): with subURI left empty, the
// link is http://<host the browser used>:<subPort><subPath><subId>. The bot has
// no request of its own, so it replays this host to hand out the very link the
// panel's own QR/copy button shows. It is a plain settings row, not an
// AllSetting field, because no panel form edits it.
const panelHostSettingKey = "lastPanelHost"

// panelHostWriter keeps the last value written by this process, so a page load
// only touches the database when the host actually changed.
var panelHostWriter struct {
	sync.Mutex
	db   *gorm.DB
	host string
}

// RecordPanelHost remembers the host a panel request arrived on. Loopback and
// unspecified hosts are skipped: a local health check, or the admin opening the
// panel on the server itself, never produces a link a buyer could reach.
func RecordPanelHost(host string) {
	host = normalizePanelHost(host)
	if host == "" {
		return
	}
	db := database.GetDB()
	if db == nil {
		return
	}

	panelHostWriter.Lock()
	if panelHostWriter.db == db && panelHostWriter.host == host {
		panelHostWriter.Unlock()
		return
	}
	panelHostWriter.db = db
	panelHostWriter.host = host
	panelHostWriter.Unlock()

	if err := saveSettingOn(db, panelHostSettingKey, host); err != nil {
		logger.Warning("cannot store the panel host:", err)
	}
}

// LastPanelHost returns the host the panel was last opened on, or "" when it was
// never opened on a reachable address since this feature shipped.
func LastPanelHost() string {
	db := database.GetDB()
	if db == nil {
		return ""
	}
	var setting model.Setting
	if err := db.Where("key = ?", panelHostSettingKey).First(&setting).Error; err != nil {
		return ""
	}
	return normalizePanelHost(setting.Value)
}

// normalizePanelHost drops the hosts no buyer could ever open: interfaces that
// only exist on the server. A usable address keeps its port, because the panel
// keeps it too (BuildSubURIBase strips the port it replaces).
func normalizePanelHost(host string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return ""
	}
	name := host
	if parsed, _, err := net.SplitHostPort(host); err == nil {
		name = parsed
	}
	name = strings.Trim(strings.TrimSpace(name), "[]")
	switch strings.ToLower(name) {
	case "", "localhost", "0.0.0.0", "::":
		return ""
	}
	if ip := net.ParseIP(name); ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		return ""
	}
	return host
}
