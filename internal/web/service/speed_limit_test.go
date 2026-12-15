package service

import (
	"encoding/json"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// The panel injects a top-level "rateLimits" section that the patched xray-core
// enforces. User caps come from client records, inbound caps from the inbound
// row, legacy limits still apply to both directions and disabled/empty entries
// stay out of the section.
func TestGetXrayConfig_EmitsRateLimits(t *testing.T) {
	setupConflictDB(t)
	inboundSvc := &InboundService{}
	clientSvc := &ClientService{}

	separate, _, err := inboundSvc.AddInbound(&model.Inbound{
		Tag: "rl-separate", Enable: true, Listen: "127.0.0.1", Port: 52301, Protocol: model.VLESS,
		Settings: `{"clients":[],"decryption":"none"}`, StreamSettings: `{"network":"tcp","security":"none"}`,
		SpeedLimitMbps: 20, SpeedLimitUpMbps: 5,
	})
	if err != nil {
		t.Fatalf("AddInbound(separate): %v", err)
	}
	// A separate cap supersedes the legacy field on write.
	if separate.SpeedLimitMbps != 0 || separate.SpeedLimitUpMbps != 5 || separate.SpeedLimitDownMbps != 0 {
		t.Fatalf("AddInbound did not normalize speed limits: legacy=%d up=%d down=%d",
			separate.SpeedLimitMbps, separate.SpeedLimitUpMbps, separate.SpeedLimitDownMbps)
	}
	legacyInbound, _, err := inboundSvc.AddInbound(&model.Inbound{
		Tag: "rl-legacy", Enable: true, Listen: "127.0.0.1", Port: 52302, Protocol: model.VLESS,
		Settings: `{"clients":[],"decryption":"none"}`, StreamSettings: `{"network":"tcp","security":"none"}`,
		SpeedLimitMbps: 15,
	})
	if err != nil {
		t.Fatalf("AddInbound(legacy): %v", err)
	}
	if _, _, err := inboundSvc.AddInbound(&model.Inbound{
		Tag: "rl-disabled", Enable: false, Listen: "127.0.0.1", Port: 52303, Protocol: model.VLESS,
		Settings: `{"clients":[],"decryption":"none"}`, StreamSettings: `{"network":"tcp","security":"none"}`,
		SpeedLimitUpMbps: 9,
	}); err != nil {
		t.Fatalf("AddInbound(disabled): %v", err)
	}

	seed := []model.Client{
		{
			Email: "rl-separate@example.test", ID: "11111111-1111-4111-8111-111111111111", Enable: true,
			SpeedLimitUpMbps: 4, SpeedLimitDownMbps: 12,
		},
		{
			Email: "rl-legacy@example.test", ID: "22222222-2222-4222-8222-222222222222", Enable: true,
			SpeedLimitMbps: 20,
		},
		{
			Email: "rl-none@example.test", ID: "33333333-3333-4333-8333-333333333333", Enable: true,
		},
	}
	for _, client := range seed {
		if _, err := clientSvc.Create(inboundSvc, &ClientCreatePayload{
			Client:     client,
			InboundIds: []int{separate.Id},
		}); err != nil {
			t.Fatalf("Create(%s): %v", client.Email, err)
		}
	}

	cfg, err := (&XrayService{}).GetXrayConfig()
	if err != nil {
		t.Fatalf("GetXrayConfig: %v", err)
	}
	if len(cfg.RateLimits) == 0 {
		t.Fatal("GetXrayConfig emitted no rateLimits section")
	}
	var limits struct {
		Users    map[string]map[string]int `json:"users"`
		Inbounds map[string]map[string]int `json:"inbounds"`
	}
	if err := json.Unmarshal(cfg.RateLimits, &limits); err != nil {
		t.Fatalf("decode rateLimits: %v", err)
	}

	if got := limits.Users["rl-separate@example.test"]; got["upMbps"] != 4 || got["downMbps"] != 12 {
		t.Fatalf("separate user limits = %v, want up 4 / down 12", got)
	}
	if got := limits.Users["rl-legacy@example.test"]; got["upMbps"] != 20 || got["downMbps"] != 20 {
		t.Fatalf("legacy user limits = %v, want legacy applied to both directions", got)
	}
	if _, ok := limits.Users["rl-none@example.test"]; ok {
		t.Fatal("unlimited client must not appear in rateLimits.users")
	}
	if got := limits.Inbounds["rl-separate"]; got["upMbps"] != 5 || len(got) != 1 {
		t.Fatalf("separate inbound limits = %v, want only upMbps 5", got)
	}
	if got := limits.Inbounds["rl-legacy"]; got["upMbps"] != 15 || got["downMbps"] != 15 {
		t.Fatalf("legacy inbound limits = %v, want 15/15", got)
	}
	if _, ok := limits.Inbounds["rl-disabled"]; ok {
		t.Fatal("disabled inbound must not appear in rateLimits.inbounds")
	}
	if _, ok := limits.Inbounds[legacyInbound.Tag]; !ok {
		t.Fatal("legacy inbound tag missing from rateLimits.inbounds")
	}
}

// A restored template can carry a stale rateLimits section; the panel rebuilds
// it from the database and omits it entirely when no limits are active.
func TestGetXrayConfig_DropsStaleTemplateRateLimits(t *testing.T) {
	setupConflictDB(t)
	template := `{"outbounds":[{"protocol":"freedom","tag":"direct"}],` +
		`"rateLimits":{"users":{"stale@example.test":{"upMbps":9}}}}`
	if err := (&SettingService{}).saveSetting("xrayTemplateConfig", template); err != nil {
		t.Fatalf("seed template: %v", err)
	}
	cfg, err := (&XrayService{}).GetXrayConfig()
	if err != nil {
		t.Fatalf("GetXrayConfig: %v", err)
	}
	if len(cfg.RateLimits) != 0 {
		t.Fatalf("stale template rateLimits survived: %s", cfg.RateLimits)
	}
}

func TestUpdateByEmailJSONSpeedLimitSemantics(t *testing.T) {
	setupBulkDB(t)
	svc := &ClientService{}
	ib := mkInbound(t, 52305, model.VLESS, `{"clients":[],"decryption":"none"}`)
	const email = "limits@vless"
	if _, err := svc.Create(&InboundService{}, &ClientCreatePayload{
		Client: model.Client{
			Email: email, ID: "44444444-4444-4444-8444-444444444444", Enable: true,
			SpeedLimitMbps: 20,
		},
		InboundIds: []int{ib.Id},
	}); err != nil {
		t.Fatalf("seed client: %v", err)
	}
	assertLimits := func(step string, legacy, up, down int) {
		t.Helper()
		rec := lookupClientRecord(t, email)
		if rec.SpeedLimitMbps != legacy || rec.SpeedLimitUpMbps != up || rec.SpeedLimitDownMbps != down {
			t.Fatalf("%s: record limits = legacy %d, up %d, down %d; want legacy %d, up %d, down %d",
				step, rec.SpeedLimitMbps, rec.SpeedLimitUpMbps, rec.SpeedLimitDownMbps, legacy, up, down)
		}
	}

	updateByEmailJSON(t, svc, email, `{"expiryTime": 1893456000001}`)
	assertLimits("omitted keys keep legacy", 20, 0, 0)

	// Setting one direction keeps the effective legacy value for the other.
	updateByEmailJSON(t, svc, email, `{"speedLimitUpMbps": 5}`)
	assertLimits("upload only derives download from legacy", 0, 5, 20)

	updateByEmailJSON(t, svc, email, `{"speedLimitDownMbps": 7}`)
	assertLimits("download only keeps stored upload", 0, 5, 7)
	peer := inboundClientByEmail(t, ib.Id, email)
	if peer.SpeedLimitMbps != 0 || peer.SpeedLimitUpMbps != 5 || peer.SpeedLimitDownMbps != 7 {
		t.Fatalf("inbound settings client limits = legacy %d, up %d, down %d",
			peer.SpeedLimitMbps, peer.SpeedLimitUpMbps, peer.SpeedLimitDownMbps)
	}

	updateByEmailJSON(t, svc, email, `{"expiryTime": 1893456000002}`)
	assertLimits("omitted keys preserve separate limits", 0, 5, 7)

	// A symmetric write supersedes the separate caps, including zero.
	updateByEmailJSON(t, svc, email, `{"speedLimitMbps": 9}`)
	assertLimits("legacy write clears separate caps", 9, 0, 0)

	updateByEmailJSON(t, svc, email, `{"speedLimitUpMbps": 3}`)
	assertLimits("upload only after legacy derives download from legacy", 0, 3, 9)

	updateByEmailJSON(t, svc, email, `{"speedLimitMbps": 0}`)
	assertLimits("legacy zero removes every limit", 0, 0, 0)

	updateByEmailJSON(t, svc, email, `{"speedLimitUpMbps": 4, "speedLimitDownMbps": 8}`)
	assertLimits("both directions written", 0, 4, 8)

	updateByEmailJSON(t, svc, email, `{"speedLimitUpMbps": 0, "speedLimitDownMbps": 0}`)
	assertLimits("clearing both directions removes the limit", 0, 0, 0)
}
