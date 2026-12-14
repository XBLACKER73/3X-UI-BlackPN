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

// seedUnpaidShop opens the shop with an unpaid timeout and no bonus noise.
func seedUnpaidShop(t *testing.T, hours int) {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	if err := svc.SaveSettings(ShopSettings{
		Enable:      true,
		CardNumber:  "1234",
		CardHolder:  "Store",
		InboundIds:  []int{1},
		UnpaidHours: hours,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
}

// aShopOrder stores one order row with the status and time a test needs.
func aShopOrder(t *testing.T, tgUserID int64, status string, createdAt int64, code string) *model.ShopOrder {
	t.Helper()
	order := &model.ShopOrder{
		TgUserID: tgUserID, PlanId: "any", PlanTitle: "10 GB", Status: status,
		DiscountCode: code, CreatedAt: createdAt,
	}
	if err := database.GetDB().Create(order).Error; err != nil {
		t.Fatalf("create order: %v", err)
	}
	return order
}

// The timeout is a whole number of hours from 0 to 720 and it round-trips; a
// value outside the range is refused on save.
func TestUnpaidHoursSettingsGuards(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	base := ShopSettings{Enable: true, CardNumber: "1", CardHolder: "S", InboundIds: []int{1}}

	negative := base
	negative.UnpaidHours = -1
	if err := svc.SaveSettings(negative); !errors.Is(err, ErrShopUnpaidHours) {
		t.Fatalf("hours -1 err = %v, want ErrShopUnpaidHours", err)
	}
	tooLong := base
	tooLong.UnpaidHours = 721
	if err := svc.SaveSettings(tooLong); !errors.Is(err, ErrShopUnpaidHours) {
		t.Fatalf("hours 721 err = %v, want ErrShopUnpaidHours", err)
	}

	kept := base
	kept.UnpaidHours = 48
	if err := svc.SaveSettings(kept); err != nil {
		t.Fatalf("save 48 hours: %v", err)
	}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if cfg.UnpaidHours != 48 {
		t.Fatalf("stored hours = %d; want 48", cfg.UnpaidHours)
	}

	// The upper bound itself is accepted.
	edge := base
	edge.UnpaidHours = 720
	if err := svc.SaveSettings(edge); err != nil {
		t.Fatalf("save 720 hours: %v", err)
	}
}

// A buyer may drop their own unpaid order; someone else's order reads as not
// found, and an order already with the admin is neither cancelled nor refilled.
func TestCancelOrderForBuyerStaysInsideTheBuyersOrders(t *testing.T) {
	seedUnpaidShop(t, 0)
	svc := &ShopService{}

	own := aShopOrder(t, 9001, model.ShopOrderAwaitingReceipt, time.Now().UnixMilli(), "")
	canceled, err := svc.CancelOrderForBuyer(9001, own.Id)
	if err != nil || !canceled {
		t.Fatalf("cancel own = %v, %v; want true", canceled, err)
	}
	stored, err := svc.GetOrder(own.Id)
	if err != nil || stored.Status != model.ShopOrderCanceled {
		t.Fatalf("status = %q, %v; want canceled", stored.Status, err)
	}

	foreign := aShopOrder(t, 9002, model.ShopOrderAwaitingReceipt, time.Now().UnixMilli(), "")
	if _, err := svc.CancelOrderForBuyer(9003, foreign.Id); !errors.Is(err, ErrShopOrderNotFound) {
		t.Fatalf("cancel a foreign order err = %v, want ErrShopOrderNotFound", err)
	}
	if stored, err := svc.GetOrder(foreign.Id); err != nil || stored.Status != model.ShopOrderAwaitingReceipt {
		t.Fatalf("a foreign cancel changed the row to %q", stored.Status)
	}

	pending := aShopOrder(t, 9004, model.ShopOrderPending, time.Now().UnixMilli(), "")
	if canceled, err := svc.CancelOrderForBuyer(9004, pending.Id); err != nil || canceled {
		t.Fatalf("cancel a pending order = %v, %v; want false and no error", canceled, err)
	}

	// The missing id is an error, not a silent success.
	if _, err := svc.CancelOrderForBuyer(9001, 999999); err == nil {
		t.Fatal("cancel of a missing id returned no error")
	}
}

// Dropping an order returns the coupon use it held, so an abandoned checkout
// does not cost the buyer the welcome offer.
func TestCancelOrderForBuyerReleasesTheCoupon(t *testing.T) {
	seedUnpaidShop(t, 0)
	svc := &ShopService{}
	if _, err := svc.SaveDiscount(model.ShopDiscount{
		Code: "HELLO", Kind: model.ShopDiscountPercent, Value: 30, Enable: true,
		PerUserMax: 1, FirstOrder: true,
	}); err != nil {
		t.Fatalf("save coupon: %v", err)
	}
	order := aShopOrder(t, 9101, model.ShopOrderAwaitingReceipt, time.Now().UnixMilli(), "HELLO")
	if err := database.GetDB().Model(&model.ShopDiscount{}).
		Where("code = ?", "HELLO").Update("used", 1).Error; err != nil {
		t.Fatalf("mark the coupon used: %v", err)
	}
	if canceled, err := svc.CancelOrderForBuyer(9101, order.Id); err != nil || !canceled {
		t.Fatalf("cancel = %v, %v; want true", canceled, err)
	}
	var coupon model.ShopDiscount
	if err := database.GetDB().Where("code = ?", "HELLO").First(&coupon).Error; err != nil {
		t.Fatalf("read the coupon: %v", err)
	}
	if coupon.Used != 0 {
		t.Fatalf("used after the cancel = %d; want 0", coupon.Used)
	}
}

// A disabled timeout leaves every order alone, and a configured one cancels only
// the unpaid orders older than it, returning them for the buyer notices.
func TestExpireUnpaidOrdersRespectsTheTimeout(t *testing.T) {
	seedUnpaidShop(t, 24)
	svc := &ShopService{}
	now := time.Now()
	old := now.Add(-25 * time.Hour).UnixMilli()
	fresh := now.Add(-time.Hour).UnixMilli()

	stale := aShopOrder(t, 9201, model.ShopOrderAwaitingReceipt, old, "")
	young := aShopOrder(t, 9202, model.ShopOrderAwaitingReceipt, fresh, "")
	pending := aShopOrder(t, 9203, model.ShopOrderPending, old, "")

	canceled, err := svc.ExpireUnpaidOrders(now)
	if err != nil {
		t.Fatalf("expire: %v", err)
	}
	if len(canceled) != 1 || canceled[0].Id != stale.Id {
		t.Fatalf("expired = %#v; want only order %d", canceled, stale.Id)
	}
	if stored, err := svc.GetOrder(stale.Id); err != nil || stored.Status != model.ShopOrderCanceled {
		t.Fatalf("stale status = %q, %v; want canceled", stored.Status, err)
	}
	if stored, err := svc.GetOrder(young.Id); err != nil || stored.Status != model.ShopOrderAwaitingReceipt {
		t.Fatalf("young order status = %q; want awaiting_receipt", stored.Status)
	}
	if stored, err := svc.GetOrder(pending.Id); err != nil || stored.Status != model.ShopOrderPending {
		t.Fatalf("pending order status = %q; want pending", stored.Status)
	}

	// A second scan is quiet because the stale row is gone.
	if again, err := svc.ExpireUnpaidOrders(now); err != nil || len(again) != 0 {
		t.Fatalf("second scan = %#v, %v; want nothing", again, err)
	}

	// Turning the timeout off stops the pruning entirely.
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.UnpaidHours = 0
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("turn the timeout off: %v", err)
	}
	another := aShopOrder(t, 9204, model.ShopOrderAwaitingReceipt, old, "")
	if canceled, err := svc.ExpireUnpaidOrders(now); err != nil || len(canceled) != 0 {
		t.Fatalf("disabled timeout expired %#v", canceled)
	}
	if stored, err := svc.GetOrder(another.Id); err != nil || stored.Status != model.ShopOrderAwaitingReceipt {
		t.Fatalf("disabled timeout changed the row to %q", stored.Status)
	}
}
