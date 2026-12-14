package tgbot

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// openNudgeShop opens a shop with a receipt reminder window.
func openNudgeShop(t *testing.T, minutes int) {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &service.ShopService{}
	if err := svc.SaveSettings(service.ShopSettings{
		Enable:              true,
		CardNumber:          "6037-1111",
		CardHolder:          "Store",
		InboundIds:          []int{1},
		ReceiptNudgeMinutes: minutes,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
}

// A buyer whose checkout stalled is reminded once with the amount and the card,
// and a second sweep says nothing more.
func TestShopReceiptNudgeRemindsOnce(t *testing.T) {
	localizeWithRealBundle(t)
	openNudgeShop(t, 30)
	old := time.Now().Add(-31 * time.Minute).UnixMilli()
	order := seedShopOrder(t, 4242, "awaiting_receipt", old)

	tb, calls := newScreenTgbot(t, false)
	tb.nudgeUnpaidOrders()

	texts := sentTexts(calls())
	if len(texts) != 1 {
		t.Fatalf("notices = %v; want one reminder", texts)
	}
	joined := joinedCalls(calls())
	if !strings.Contains(texts[0], "#"+strconv.Itoa(order.Id)) {
		t.Fatalf("the reminder does not name the order:\n%s", texts[0])
	}
	if !strings.Contains(joined, "6037-1111") {
		t.Fatalf("the reminder does not repeat the card:\n%s", joined)
	}
	if !strings.Contains(joined, "100,000") {
		t.Fatalf("the reminder does not repeat the amount:\n%s", joined)
	}
	if !strings.Contains(joined, cbShopOrders) {
		t.Fatalf("the reminder has no way to the buyer's orders:\n%s", joined)
	}

	tb, calls = newScreenTgbot(t, false)
	tb.nudgeUnpaidOrders()
	if texts := sentTexts(calls()); len(texts) != 0 {
		t.Fatalf("a second sweep sent %v; want nothing", texts)
	}
}

// A fresh checkout is not reminded yet, and a shop with the reminder off sends
// nothing at all.
func TestShopReceiptNudgeRespectsTheWindow(t *testing.T) {
	localizeWithRealBundle(t)
	openNudgeShop(t, 60)
	seedShopOrder(t, 4242, "awaiting_receipt", time.Now().Add(-5*time.Minute).UnixMilli())

	tb, calls := newScreenTgbot(t, false)
	tb.nudgeUnpaidOrders()
	if texts := sentTexts(calls()); len(texts) != 0 {
		t.Fatalf("a fresh checkout was reminded: %v", texts)
	}

	slow := seedShopOrder(t, 4343, "awaiting_receipt", time.Now().Add(-2*time.Hour).UnixMilli())
	svc := &service.ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.ReceiptNudgeMinutes = 0
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("turn the reminder off: %v", err)
	}
	tb, calls = newScreenTgbot(t, false)
	tb.nudgeUnpaidOrders()
	if texts := sentTexts(calls()); len(texts) != 0 {
		t.Fatalf("a switched-off reminder sent %v", texts)
	}
	if stored, err := svc.GetOrder(slow.Id); err != nil || stored.NudgedAt != 0 {
		t.Fatalf("a switched-off reminder marked the order: %d", stored.NudgedAt)
	}
}

// The sweep expires first and reminds after, so a checkout that reached its
// timeout is told it expired instead of being asked to pay.
func TestShopSweepExpiresBeforeItNudges(t *testing.T) {
	localizeWithRealBundle(t)
	openNudgeShop(t, 30)
	svc := &service.ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.UnpaidHours = 1
	settings.ReceiptNudgeMinutes = 30
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	order := seedShopOrder(t, 4242, "awaiting_receipt", time.Now().Add(-2*time.Hour).UnixMilli())

	tb, calls := newScreenTgbot(t, false)
	tb.sweepShopOrders()

	texts := sentTexts(calls())
	if len(texts) != 1 {
		t.Fatalf("notices = %v; want only the expiry notice", texts)
	}
	if !strings.Contains(texts[0], "expired") {
		t.Fatalf("a timed-out checkout was reminded instead of expired:\n%s", texts[0])
	}
	if stored, err := svc.GetOrder(order.Id); err != nil || stored.NudgedAt != 0 {
		t.Fatalf("the expired order was also nudged: %d", stored.NudgedAt)
	}
}
