package tgbot

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// channelMemberAnswer is what Telegram returns for one status.
func channelMemberAnswer(status string) map[string]any {
	user := map[string]any{"id": 4242, "is_bot": false, "first_name": "buyer"}
	return map[string]any{"ok": true, "result": map[string]any{"status": status, "user": user}}
}

// openChannelShop opens a shop with one plan and an optional gate on a public
// channel.
func openChannelShop(t *testing.T, enable bool, link string) service.ShopPlan {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &service.ShopService{}
	plan, err := svc.CreatePlan(service.ShopPlan{TrafficGB: 30, Days: 30, Price: 120_000})
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	gate := ""
	if enable {
		gate = "@mychannel"
	}
	if err := svc.SaveSettings(service.ShopSettings{
		Enable:            true,
		CardNumber:        "1234",
		CardHolder:        "Store",
		InboundIds:        []int{1},
		ChannelGateEnable: enable,
		ChannelGateID:     gate,
		ChannelGateLink:   link,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	return *plan
}

// newChannelTgbot points the bot at a recording server that answers the
// membership check with one status, and clears the cached verdicts.
func newChannelTgbot(t *testing.T, status string) (*Tgbot, func() []apiCall) {
	t.Helper()
	srv, calls := recordingServer(t, false, map[string]any{
		"getChatMember": channelMemberAnswer(status),
	})
	swapTestBot(t, srv.URL)
	t.Cleanup(srv.Close)
	clearShopChannelGateCache()
	t.Cleanup(clearShopChannelGateCache)
	return &Tgbot{}, calls
}

// A buyer who has not joined is stopped with the reason and a button that opens
// the invite link; the shop stays reachable from the same screen.
func TestShopChannelGateStopsANonMember(t *testing.T) {
	localizeWithRealBundle(t)
	plan := openChannelShop(t, true, "https://t.me/+invite")
	tb, calls := newChannelTgbot(t, "left")

	tb.shopBuy(778, 4242, plan.Id, "cb-1")

	all := joinedCalls(calls())
	if !strings.Contains(all, "https://t.me/+invite") {
		t.Fatalf("the gate screen has no join link:\n%s", all)
	}
	if !strings.Contains(all, "Join the channel") {
		t.Fatalf("the gate screen has no join button:\n%s", all)
	}
	if !strings.Contains(all, cbShop) {
		t.Fatalf("the gate screen has no way back into the shop:\n%s", all)
	}
	// No order may exist: the gate is in front of the purchase.
	if open, err := (&service.ShopService{}).OpenOrder(4242); err == nil && open != nil {
		t.Fatalf("a buyer who has not joined opened order %#v", open)
	}
}

// A member passes the gate and the order is created as usual.
func TestShopChannelGateLetsAMemberThrough(t *testing.T) {
	localizeWithRealBundle(t)
	plan := openChannelShop(t, true, "")
	tb, calls := newChannelTgbot(t, "member")

	tb.shopBuy(778, 4242, plan.Id, "cb-1")

	if open, err := (&service.ShopService{}).OpenOrder(4242); err != nil || open == nil {
		t.Fatalf("a member was refused: %v", err)
	}
	if all := joinedCalls(calls()); strings.Contains(all, "Join the channel") {
		t.Fatalf("a member was shown the gate:\n%s", all)
	}
}

// A check Telegram cannot answer lets the buyer through: a bot missing its admin
// right must not close the shop for everyone.
func TestShopChannelGateFailsOpen(t *testing.T) {
	localizeWithRealBundle(t)
	plan := openChannelShop(t, true, "")
	srv, _ := recordingServer(t, false, map[string]any{
		"getChatMember": map[string]any{
			"ok": false, "error_code": 400, "description": "Bad Request: chat not found",
		},
	})
	swapTestBot(t, srv.URL)
	t.Cleanup(srv.Close)
	clearShopChannelGateCache()
	t.Cleanup(clearShopChannelGateCache)

	tb := &Tgbot{}
	tb.shopBuy(778, 4242, plan.Id, "cb-1")
	if open, err := (&service.ShopService{}).OpenOrder(4242); err != nil || open == nil {
		t.Fatalf("an unanswerable check closed the shop: %v", err)
	}
}

// A switched-off gate asks Telegram nothing at all.
func TestShopChannelGateOffSkipsTheCheck(t *testing.T) {
	localizeWithRealBundle(t)
	plan := openChannelShop(t, false, "")
	tb, calls := newChannelTgbot(t, "left")

	tb.shopBuy(778, 4242, plan.Id, "cb-1")

	for _, call := range calls() {
		if call.Method == "getChatMember" {
			t.Fatal("a switched-off gate still asked Telegram")
		}
	}
	if open, err := (&service.ShopService{}).OpenOrder(4242); err != nil || open == nil {
		t.Fatalf("a switched-off gate blocked the order: %v", err)
	}
}
