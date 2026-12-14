package service

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// seedLoyaltyShop opens the shop with a 10% discount for buyers who already hold
// two approved orders.
func seedLoyaltyShop(t *testing.T, orders, percent int) {
	t.Helper()
	svc := &ShopService{}
	if _, err := svc.CreatePlan(ShopPlan{TrafficGB: 30, Days: 30, Price: 100_000}); err != nil {
		t.Fatalf("create plan: %v", err)
	}
	if err := svc.SaveSettings(ShopSettings{
		Enable:         true,
		CardNumber:     "1234",
		CardHolder:     "Store",
		InboundIds:     []int{1},
		WalletEnable:   true,
		LoyaltyEnable:  true,
		LoyaltyOrders:  orders,
		LoyaltyPercent: percent,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
}

// anApprovedOrder gives the buyer one more purchase history.
func anApprovedOrder(t *testing.T, tgUserID int64) {
	t.Helper()
	if err := database.GetDB().Create(&model.ShopOrder{
		TgUserID: tgUserID, PlanId: "any", Status: model.ShopOrderApproved, Email: "old",
	}).Error; err != nil {
		t.Fatalf("seed an approved order: %v", err)
	}
}

// The bounds the panel offers are enforced by the service, so a saved row can
// never promise a discount it cannot honour.
func TestLoyaltySettingsGuards(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	base := ShopSettings{Enable: true, CardNumber: "1", CardHolder: "S", InboundIds: []int{1}, WalletEnable: true}

	on := base
	on.LoyaltyEnable = true
	on.LoyaltyOrders = 3
	on.LoyaltyPercent = 0
	if err := svc.SaveSettings(on); !errors.Is(err, ErrShopLoyaltyPercent) {
		t.Fatalf("percent 0 err = %v, want ErrShopLoyaltyPercent", err)
	}

	wide := on
	wide.LoyaltyPercent = 91
	if err := svc.SaveSettings(wide); !errors.Is(err, ErrShopLoyaltyPercent) {
		t.Fatalf("percent 91 err = %v, want ErrShopLoyaltyPercent", err)
	}

	noOrders := on
	noOrders.LoyaltyPercent = 10
	noOrders.LoyaltyOrders = 0
	if err := svc.SaveSettings(noOrders); !errors.Is(err, ErrShopLoyaltyOrders) {
		t.Fatalf("orders 0 err = %v, want ErrShopLoyaltyOrders", err)
	}

	many := noOrders
	many.LoyaltyOrders = 1001
	if err := svc.SaveSettings(many); !errors.Is(err, ErrShopLoyaltyOrders) {
		t.Fatalf("orders 1001 err = %v, want ErrShopLoyaltyOrders", err)
	}

	// A disabled programme stores its knobs untouched, and they round-trip.
	off := base
	off.LoyaltyOrders = 5
	off.LoyaltyPercent = 15
	if err := svc.SaveSettings(off); err != nil {
		t.Fatalf("save while off: %v", err)
	}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if cfg.LoyaltyEnable || cfg.LoyaltyOrders != 5 || cfg.LoyaltyPercent != 15 {
		t.Fatalf("stored loyalty = %v/%d/%d; want off/5/15",
			cfg.LoyaltyEnable, cfg.LoyaltyOrders, cfg.LoyaltyPercent)
	}
}

// The discount starts only after the threshold, counts approved orders alone, and
// stacks with a coupon on the reduced price.
func TestLoyaltyDiscountAppliesAfterTheThreshold(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	seedLoyaltyShop(t, 2, 10)
	svc := &ShopService{}
	plan := ShopPlan{Id: "p100", TrafficGB: 10, Days: 30, Price: 100_000}

	if quote, err := svc.QuoteDiscount(8400, plan, ""); err != nil || quote.Final != 100_000 || quote.Auto != 0 {
		t.Fatalf("first quote = %#v, %v; want the plain price", quote, err)
	}
	anApprovedOrder(t, 8400)
	if quote, err := svc.QuoteDiscount(8400, plan, ""); err != nil || quote.Auto != 0 {
		t.Fatalf("quote after one order = %#v, %v; want no discount yet", quote, err)
	}
	anApprovedOrder(t, 8400)
	quote, err := svc.QuoteDiscount(8400, plan, "")
	if err != nil {
		t.Fatalf("quote after two orders: %v", err)
	}
	if quote.Final != 90_000 || quote.Auto != 10_000 || quote.Amount != 10_000 {
		t.Fatalf("loyal quote = %#v; want 10000 off => 90000", quote)
	}
	// A pending order is not a purchase yet, and neither is a rejected one.
	if err := database.GetDB().Create(&model.ShopOrder{
		TgUserID: 8500, PlanId: "any", Status: model.ShopOrderPending,
	}).Error; err != nil {
		t.Fatalf("seed a pending order: %v", err)
	}
	if err := database.GetDB().Create(&model.ShopOrder{
		TgUserID: 8500, PlanId: "any", Status: model.ShopOrderRejected,
	}).Error; err != nil {
		t.Fatalf("seed a rejected order: %v", err)
	}
	if quote, err := svc.QuoteDiscount(8500, plan, ""); err != nil || quote.Auto != 0 {
		t.Fatalf("quote for an unpaid buyer = %#v, %v; want no discount", quote, err)
	}

	// The coupon takes its share of the price after the loyalty discount.
	if _, err := svc.SaveDiscount(model.ShopDiscount{Code: "OFF20", Value: 20, Enable: true}); err != nil {
		t.Fatalf("save coupon: %v", err)
	}
	stacked, err := svc.QuoteDiscount(8400, plan, "off20")
	if err != nil {
		t.Fatalf("stacked quote: %v", err)
	}
	if stacked.Code != "OFF20" || stacked.Auto != 10_000 || stacked.Amount != 28_000 || stacked.Final != 72_000 {
		t.Fatalf("stacked quote = %#v; want 10000 loyalty + 18000 coupon => 72000", stacked)
	}
}

// The order stores what was actually charged, so the admin report and a refund
// both see the same two numbers the buyer saw.
func TestLoyaltyPriceIsStoredOnTheOrder(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	seedLoyaltyShop(t, 2, 10)
	svc := &ShopService{}
	if _, err := svc.SaveDiscount(model.ShopDiscount{Code: "OFF20", Value: 20, Enable: true}); err != nil {
		t.Fatalf("save coupon: %v", err)
	}
	anApprovedOrder(t, 8600)
	anApprovedOrder(t, 8600)

	plan, err := svc.CreatePlan(ShopPlan{TrafficGB: 10, Days: 30, Price: 100_000})
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	order, err := svc.CreateOrderWithDiscount(8600, *plan, []int{1}, "OFF20")
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	if order.Price != 72_000 || order.OriginalPrice != 100_000 || order.DiscountAmount != 28_000 {
		t.Fatalf("order = %#v; want 72000 from 100000 with 28000 off", order)
	}
}

// A balance payment uses the same quote, so a loyal buyer is charged the reduced
// price and no more.
func TestLoyaltyPriceOnTheWalletPath(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	seedLoyaltyShop(t, 2, 10)
	svc := &ShopService{}
	anApprovedOrder(t, 8700)
	anApprovedOrder(t, 8700)
	if err := svc.CreditWallet(8700, 100_000, model.ShopWalletTopup, 0); err != nil {
		t.Fatalf("credit wallet: %v", err)
	}
	plan, err := svc.CreatePlan(ShopPlan{TrafficGB: 10, Days: 30, Price: 100_000})
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	order, err := svc.PayOrderFromWallet(8700, *plan, []int{1})
	if err != nil {
		t.Fatalf("pay from wallet: %v", err)
	}
	if order.Price != 90_000 {
		t.Fatalf("wallet order price = %d; want 90000", order.Price)
	}
	if balance, err := svc.WalletBalance(8700); err != nil || balance != 10_000 {
		t.Fatalf("balance = %d, %v; want 10000", balance, err)
	}
}
