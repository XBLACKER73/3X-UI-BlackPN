package service

import "encoding/json"

// rateLimitPair is the per-direction Mbps cap understood by the patched
// xray-core "rateLimits" section. Zero means unlimited in that direction.
type rateLimitPair struct {
	UpMbps   int `json:"upMbps,omitempty"`
	DownMbps int `json:"downMbps,omitempty"`
}

// rateLimitConfig mirrors the top-level "rateLimits" JSON section. User caps
// are keyed by client email and inbound caps by inbound tag; when both apply
// to a connection the patched core enforces the stricter cap per direction.
type rateLimitConfig struct {
	Users    map[string]rateLimitPair `json:"users,omitempty"`
	Inbounds map[string]rateLimitPair `json:"inbounds,omitempty"`
}

func newRateLimitConfig() *rateLimitConfig {
	return &rateLimitConfig{
		Users:    make(map[string]rateLimitPair),
		Inbounds: make(map[string]rateLimitPair),
	}
}

// marshal serializes the generated section, reporting ok=false when no limits
// are active so the field is omitted from the Xray config entirely.
func (c *rateLimitConfig) marshal() ([]byte, bool) {
	if c == nil || (len(c.Users) == 0 && len(c.Inbounds) == 0) {
		return nil, false
	}
	encoded, err := json.Marshal(c)
	if err != nil {
		return nil, false
	}
	return encoded, true
}
