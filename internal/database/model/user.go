package model

import (
	"encoding/json"
	"slices"
	"strings"
)

// Panel roles. Owner is the only role that may manage panel users.
const (
	RoleOwner   = "owner"
	RoleAdmin   = "admin"
	RoleSupport = "support"
)

// Panel permission sections. Each maps to a group of panel pages and API routes.
const (
	PermDashboard = "dashboard"
	PermInbounds  = "inbounds"
	PermClients   = "clients"
	PermShop      = "shop"
	PermNodes     = "nodes"
	PermHosts     = "hosts"
	PermXray      = "xray"
	PermSettings  = "settings"
	PermUsers     = "users"
	PermAudit     = "audit"
	PermTickets   = "tickets"
)

// AllPermissions is the canonical order shown in the panel's access editor.
var AllPermissions = []string{
	PermDashboard, PermInbounds, PermClients, PermShop, PermNodes, PermHosts,
	PermXray, PermSettings, PermUsers, PermAudit, PermTickets,
}

var roleDefaults = map[string][]string{
	RoleOwner: AllPermissions,
	RoleAdmin: {
		PermDashboard, PermInbounds, PermClients, PermShop, PermNodes, PermHosts,
		PermXray, PermSettings, PermAudit, PermTickets,
	},
	RoleSupport: {PermDashboard, PermInbounds, PermClients, PermShop, PermTickets},
}

// IsOwner reports whether the user holds the owner role. Legacy rows without a
// stored role are treated as owner so the original account keeps full access.
func (u *User) IsOwner() bool {
	return u != nil && (u.Role == "" || u.Role == RoleOwner)
}

// NormalizeRole returns a known role, defaulting empty legacy values to owner.
func NormalizeRole(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "", RoleOwner:
		return RoleOwner
	case RoleAdmin:
		return RoleAdmin
	case RoleSupport:
		return RoleSupport
	default:
		return ""
	}
}

// ParsePermissions decodes a stored JSON array, dropping unknown section keys.
func ParsePermissions(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var list []string
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		// Also accept comma-separated input from older or hand-made rows.
		list = strings.Split(raw, ",")
	}
	out := make([]string, 0, len(list))
	for _, p := range list {
		p = strings.ToLower(strings.TrimSpace(p))
		if slices.Contains(AllPermissions, p) && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// EncodePermissions serializes a permission list for storage.
func EncodePermissions(list []string) string {
	out := make([]string, 0, len(list))
	for _, p := range list {
		p = strings.ToLower(strings.TrimSpace(p))
		if slices.Contains(AllPermissions, p) && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return ""
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// EffectivePermissions returns the sections this user may open. Owner always
// gets everything; other roles use their explicit list, falling back to role defaults.
func (u *User) EffectivePermissions() []string {
	if u == nil {
		return nil
	}
	if u.IsOwner() {
		return slices.Clone(AllPermissions)
	}
	role := NormalizeRole(u.Role)
	if role == "" {
		return nil
	}
	custom := ParsePermissions(u.Permissions)
	if len(custom) > 0 {
		out := make([]string, 0, len(custom))
		for _, p := range custom {
			if p != PermUsers {
				out = append(out, p)
			}
		}
		return out
	}
	defaults := roleDefaults[role]
	out := make([]string, 0, len(defaults))
	for _, p := range defaults {
		if p != PermUsers {
			out = append(out, p)
		}
	}
	return out
}

// HasPermission reports whether the user may open the given panel section.
func (u *User) HasPermission(perm string) bool {
	if u == nil {
		return false
	}
	if u.IsOwner() {
		return true
	}
	if perm == PermUsers {
		return false
	}
	return slices.Contains(u.EffectivePermissions(), perm)
}
