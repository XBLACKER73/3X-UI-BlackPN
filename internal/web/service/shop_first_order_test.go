package service

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// A first-order coupon is the welcome offer: it prices a buyer with no order and
// refuses anyone whose purchase history already exists in any live state.
func TestFirstOrderCouponOnlyForANewBuyer(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	plan := ShopPlan{Id: "p100", TrafficGB: 10, Days: 30, Price: 100_000}
	if _, err := svc.SaveDiscount(model.ShopDiscount{
		Code: "HELLO", Kind: model.ShopDiscountPercent, Value: 30, Enable: true, FirstOrder: true,
	}); err != nil {
		t.Fatalf("save coupon: %v", err)
	}

	quote, err := svc.QuoteDiscount(8801, plan, "hello")
	if err != nil {
		t.Fatalf("quote for a new buyer: %v", err)
	}
	if quote.Amount != 30_000 || quote.Final != 70_000 {
		t.Fatalf("quote = %#v; want 30000 off => 70000", quote)
	}

	// A rejected order is not a purchase, so the welcome offer still applies.
	if err := database.GetDB().Create(&model.ShopOrder{
		TgUserID: 8802, PlanId: "any", Status: model.ShopOrderRejected,
	}).Error; err != nil {
		t.Fatalf("seed a rejected order: %v", err)
	}
	if quote, err := svc.QuoteDiscount(8802, plan, "HELLO"); err != nil || quote.Final != 70_000 {
		t.Fatalf("quote after a rejected order = %#v, %v; want the welcome price", quote, err)
	}

	// An approved order ends the welcome offer.
	if err := database.GetDB().Create(&model.ShopOrder{
		TgUserID: 8803, PlanId: "any", Status: model.ShopOrderApproved, Email: "old",
	}).Error; err != nil {
		t.Fatalf("seed an approved order: %v", err)
	}
	if _, err := svc.QuoteDiscount(8803, plan, "HELLO"); !errors.Is(err, ErrShopDiscountFirstOrder) {
		t.Fatalf("quote after a purchase err = %v, want ErrShopDiscountFirstOrder", err)
	}

	// An order still waiting on its receipt holds the welcome offer, so a buyer
	// cannot open two checkouts and take the discount twice.
	if err := database.GetDB().Create(&model.ShopOrder{
		TgUserID: 8804, PlanId: "any", Status: model.ShopOrderAwaitingReceipt,
	}).Error; err != nil {
		t.Fatalf("seed an open order: %v", err)
	}
	if _, err := svc.QuoteDiscount(8804, plan, "HELLO"); !errors.Is(err, ErrShopDiscountFirstOrder) {
		t.Fatalf("quote with an open order err = %v, want ErrShopDiscountFirstOrder", err)
	}

	// The same buyer may still buy at the plain price without the code.
	if quote, err := svc.QuoteDiscount(8803, plan, ""); err != nil || quote.Final != 100_000 {
		t.Fatalf("plain quote = %#v, %v; want 100000", quote, err)
	}
}

// The welcome flag survives an edit, and a plain coupon keeps working for repeat
// buyers even when a first-order code is stored next to it.
func TestFirstOrderFlagEditsAndCoexists(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	coupon, err := svc.SaveDiscount(model.ShopDiscount{
		Code: "HELLO", Kind: model.ShopDiscountPercent, Value: 30, Enable: true, FirstOrder: true,
	})
	if err != nil {
		t.Fatalf("save coupon: %v", err)
	}
	saved, err := svc.GetDiscount(coupon.Id)
	if err != nil || !saved.FirstOrder {
		t.Fatalf("stored firstOrder = %v, %v; want true", saved.FirstOrder, err)
	}
	saved.FirstOrder = false
	saved.Value = 15
	if _, err := svc.SaveDiscount(*saved); err != nil {
		t.Fatalf("edit the coupon: %v", err)
	}
	plan := ShopPlan{Id: "p100", TrafficGB: 10, Days: 30, Price: 100_000}
	if err := database.GetDB().Create(&model.ShopOrder{
		TgUserID: 8901, PlanId: "any", Status: model.ShopOrderApproved,
	}).Error; err != nil {
		t.Fatalf("seed a purchase: %v", err)
	}
	if quote, err := svc.QuoteDiscount(8901, plan, "HELLO"); err != nil || quote.Final != 85_000 {
		t.Fatalf("quote after the flag was cleared = %#v, %v; want 85000", quote, err)
	}
}

// A first-order order stores the reduced price like any other, and its use is
// released when the checkout is cancelled, so a slip does not cost the welcome
// offer.
func TestFirstOrderOrderStoresThePriceAndReleases(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	coupon, err := svc.SaveDiscount(model.ShopDiscount{
		Code: "HELLO", Kind: model.ShopDiscountPercent, Value: 30, Enable: true, FirstOrder: true,
	})
	if err != nil {
		t.Fatalf("save coupon: %v", err)
	}
	plan, err := svc.CreatePlan(ShopPlan{TrafficGB: 10, Days: 30, Price: 100_000})
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	order, err := svc.CreateOrderWithDiscount(8902, *plan, []int{1}, "hello")
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	if order.Price != 70_000 || order.DiscountAmount != 30_000 || order.DiscountCode != "HELLO" {
		t.Fatalf("order = %#v; want 70000 with 30000 off", order)
	}
	if canceled, err := svc.CancelAwaitingOrder(order.Id); err != nil || !canceled {
		t.Fatalf("cancel = %v, %v; want true", canceled, err)
	}
	stored, err := svc.GetDiscount(coupon.Id)
	if err != nil || stored.Used != 0 {
		t.Fatalf("used after a cancel = %d, %v; want 0", stored.Used, err)
	}
	// With the checkout gone the buyer is new again and may use the welcome offer.
	if quote, err := svc.QuoteDiscount(8902, *plan, "HELLO"); err != nil || quote.Final != 70_000 {
		t.Fatalf("quote after the cancel = %#v, %v; want 70000", quote, err)
	}
}
