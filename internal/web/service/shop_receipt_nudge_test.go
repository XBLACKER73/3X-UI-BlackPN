package service

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// The reminder delay is a whole number of minutes from 0 to a day and it
// round-trips; a value outside the range is refused on save.
func TestReceiptNudgeSettingsGuards(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	base := ShopSettings{Enable: true, CardNumber: "1", CardHolder: "S", InboundIds: []int{1}}

	negative := base
	negative.ReceiptNudgeMinutes = -1
	if err := svc.SaveSettings(negative); !errors.Is(err, ErrShopReceiptNudge) {
		t.Fatalf("minutes -1 err = %v, want ErrShopReceiptNudge", err)
	}
	tooLong := base
	tooLong.ReceiptNudgeMinutes = 1441
	if err := svc.SaveSettings(tooLong); !errors.Is(err, ErrShopReceiptNudge) {
		t.Fatalf("minutes 1441 err = %v, want ErrShopReceiptNudge", err)
	}

	kept := base
	kept.ReceiptNudgeMinutes = 90
	if err := svc.SaveSettings(kept); err != nil {
		t.Fatalf("save 90 minutes: %v", err)
	}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if cfg.ReceiptNudgeMinutes != 90 {
		t.Fatalf("stored minutes = %d; want 90", cfg.ReceiptNudgeMinutes)
	}

	edge := base
	edge.ReceiptNudgeMinutes = 1440
	if err := svc.SaveSettings(edge); err != nil {
		t.Fatalf("save 1440 minutes: %v", err)
	}
}

// Only a checkout that has waited past the window and was never reminded is
// claimed, and each order is claimed once however often the scan runs.
func TestNudgeUnpaidOrdersClaimsEachOrderOnce(t *testing.T) {
	seedUnpaidShop(t, 0)
	svc := &ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.ReceiptNudgeMinutes = 30
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("save the reminder window: %v", err)
	}

	now := time.Now()
	old := now.Add(-31 * time.Minute).UnixMilli()
	young := now.Add(-10 * time.Minute).UnixMilli()
	stalled := aShopOrder(t, 9301, model.ShopOrderAwaitingReceipt, old, "")
	aShopOrder(t, 9302, model.ShopOrderAwaitingReceipt, young, "")
	aShopOrder(t, 9303, model.ShopOrderPending, old, "")

	claimed, err := svc.NudgeUnpaidOrders(now)
	if err != nil {
		t.Fatalf("nudge: %v", err)
	}
	if len(claimed) != 1 || claimed[0].Id != stalled.Id {
		t.Fatalf("claimed = %#v; want only order %d", claimed, stalled.Id)
	}
	stored, err := svc.GetOrder(stalled.Id)
	if err != nil {
		t.Fatalf("read the order: %v", err)
	}
	if stored.NudgedAt == 0 {
		t.Fatal("the reminder was sent without marking the order")
	}
	// The row stays awaiting its receipt: a reminder is not a decision.
	if stored.Status != model.ShopOrderAwaitingReceipt {
		t.Fatalf("status after a nudge = %q; want awaiting_receipt", stored.Status)
	}

	// A second scan finds nothing new, so the buyer is not reminded twice.
	if again, err := svc.NudgeUnpaidOrders(now); err != nil || len(again) != 0 {
		t.Fatalf("second scan = %#v, %v; want nothing", again, err)
	}
}

// A switched-off reminder claims nothing, and an order that already sent its
// receipt is never reminded.
func TestNudgeUnpaidOrdersRespectsTheWindow(t *testing.T) {
	seedUnpaidShop(t, 0)
	svc := &ShopService{}
	now := time.Now()
	old := now.Add(-3 * time.Hour).UnixMilli()
	aShopOrder(t, 9401, model.ShopOrderAwaitingReceipt, old, "")

	// Off by default, so nothing is claimed.
	if claimed, err := svc.NudgeUnpaidOrders(now); err != nil || len(claimed) != 0 {
		t.Fatalf("a switched-off reminder claimed %#v", claimed)
	}

	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.ReceiptNudgeMinutes = 15
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("turn the reminder on: %v", err)
	}
	// An order already past its receipt step is not waiting on the buyer.
	pending := aShopOrder(t, 9402, model.ShopOrderPending, old, "")
	claimed, err := svc.NudgeUnpaidOrders(now)
	if err != nil {
		t.Fatalf("nudge: %v", err)
	}
	for _, order := range claimed {
		if order.Id == pending.Id {
			t.Fatalf("a pending order was reminded: %#v", order)
		}
	}
	if len(claimed) != 1 {
		t.Fatalf("claimed = %#v; want only the unpaid order", claimed)
	}
	// The claim is a plain column write, so the stored timestamp is readable.
	var stored model.ShopOrder
	if err := database.GetDB().First(&stored, "id = ?", claimed[0].Id).Error; err != nil {
		t.Fatalf("read the claimed order: %v", err)
	}
	if stored.NudgedAt == 0 {
		t.Fatal("the claimed order was not marked")
	}
}
