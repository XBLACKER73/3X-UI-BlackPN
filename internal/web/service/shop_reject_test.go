package service

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// openRejectShop opens the shop with one plan, so an order can be refused.
func openRejectShop(t *testing.T) (*ShopService, ShopPlan) {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	plan, err := svc.CreatePlan(ShopPlan{TrafficGB: 10, Days: 30, Price: 90_000})
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	if err := svc.SaveSettings(ShopSettings{
		Enable:     true,
		CardNumber: "1234",
		CardHolder: "Store",
		InboundIds: []int{1},
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	return svc, *plan
}

// pendingRejectOrder places an order and attaches a receipt, so it waits for an
// admin like a paid order does.
func pendingRejectOrder(t *testing.T, svc *ShopService, tgUserID int64, plan ShopPlan) *model.ShopOrder {
	t.Helper()
	order, err := svc.CreateOrder(tgUserID, plan, []int{1})
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	pending, err := svc.AttachReceipt(order.Id, "receipt-file")
	if err != nil {
		t.Fatalf("attach receipt: %v", err)
	}
	return pending
}

// The canned notes are bounded in both count and length, because each one
// becomes a button under a single order in the bot.
func TestShopRejectReasonsGuards(t *testing.T) {
	svc, _ := openRejectShop(t)
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}

	tooMany := cfg.ShopSettings
	tooMany.RejectReasons = []string{"a", "b", "c", "d", "e", "f", "g"}
	if err := svc.SaveSettings(tooMany); !errors.Is(err, ErrShopRejectReasons) {
		t.Fatalf("seven reasons err = %v, want ErrShopRejectReasons", err)
	}

	tooLong := cfg.ShopSettings
	tooLong.RejectReasons = []string{strings.Repeat("x", shopMaxRejectReasonText+1)}
	if err := svc.SaveSettings(tooLong); !errors.Is(err, ErrShopRejectReasons) {
		t.Fatalf("a %d-character reason err = %v, want ErrShopRejectReasons",
			shopMaxRejectReasonText+1, err)
	}

	// Blanks and repeats are normalized instead of refused: the panel's tag
	// field makes them easy to type, and they would eat one of the six slots.
	good := cfg.ShopSettings
	good.RejectReasons = []string{"  Card name mismatch ", "", "card name mismatch", "  "}
	if err := svc.SaveSettings(good); err != nil {
		t.Fatalf("save reasons: %v", err)
	}
	cfg, err = svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if len(cfg.RejectReasons) != 1 || cfg.RejectReasons[0] != "Card name mismatch" {
		t.Fatalf("stored reasons = %q; want one trimmed entry", cfg.RejectReasons)
	}
}

// A refusal keeps the admin's note, trimmed, and the next read sees it, which is
// what the buyer's message is built from.
func TestRejectOrderKeepsTheReason(t *testing.T) {
	svc, plan := openRejectShop(t)
	order := pendingRejectOrder(t, svc, 9701, plan)
	rejected, err := svc.RejectOrder(order.Id, "  The card name did not match  ")
	if err != nil || !rejected {
		t.Fatalf("reject = %v, %v", rejected, err)
	}
	stored, err := svc.GetOrder(order.Id)
	if err != nil {
		t.Fatalf("get order: %v", err)
	}
	if stored.RejectReason != "The card name did not match" {
		t.Fatalf("reason = %q; want it trimmed", stored.RejectReason)
	}
}

// A note longer than a paragraph is refused before the order is touched.
func TestRejectOrderRefusesALongReason(t *testing.T) {
	svc, plan := openRejectShop(t)
	order := pendingRejectOrder(t, svc, 9702, plan)
	rejected, err := svc.RejectOrder(order.Id, strings.Repeat("x", shopMaxRejectReasonLen+1))
	if !errors.Is(err, ErrShopRejectReason) || rejected {
		t.Fatalf("reject = %v, %v; want ErrShopRejectReason", rejected, err)
	}
	stored, err := svc.GetOrder(order.Id)
	if err != nil {
		t.Fatalf("get order: %v", err)
	}
	if stored.Status != model.ShopOrderPending {
		t.Fatalf("status = %q; want the order untouched", stored.Status)
	}
}
