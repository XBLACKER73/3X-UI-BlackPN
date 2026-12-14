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

// seedDiscount creates one percent coupon and returns its stored row.
func seedDiscount(t *testing.T, svc *ShopService, discount model.ShopDiscount) *model.ShopDiscount {
	t.Helper()
	if discount.Kind == "" {
		discount.Kind = model.ShopDiscountPercent
	}
	if discount.PerUserMax == 0 {
		discount.PerUserMax = 1
	}
	discount.Enable = true
	saved, err := svc.SaveDiscount(discount)
	if err != nil {
		t.Fatalf("save discount: %v", err)
	}
	return saved
}

// A percent coupon lowers the price exactly once, and a cancelled checkout
// returns its use so the buyer is not robbed of one.
func TestDiscountPercentOrderAndCancelReleasesTheUse(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	plan := ShopPlan{Id: "p100", TrafficGB: 10, Days: 30, Price: 100_000}
	coupon := seedDiscount(t, svc, model.ShopDiscount{Code: "OFF20", Value: 20})

	quote, err := svc.QuoteDiscount(501, plan, " off-20 ")
	if err != nil {
		t.Fatalf("quote: %v", err)
	}
	if quote.Code != coupon.Code || quote.Amount != 20_000 || quote.Final != 80_000 {
		t.Fatalf("quote = %#v, want OFF20 -20000 => 80000", quote)
	}

	order, err := svc.CreateOrderWithDiscount(501, plan, []int{1}, "off20")
	if err != nil {
		t.Fatalf("create discounted order: %v", err)
	}
	if order.Price != 80_000 || order.OriginalPrice != 100_000 || order.DiscountAmount != 20_000 {
		t.Fatalf("order = %#v, want 80000 from 100000 with a 20000 discount", order)
	}
	stored, err := svc.GetDiscount(coupon.Id)
	if err != nil || stored.Used != 1 {
		t.Fatalf("used = %d, %v; want 1", stored.Used, err)
	}

	canceled, err := svc.CancelAwaitingOrder(order.Id)
	if err != nil || !canceled {
		t.Fatalf("cancel = %v, %v", canceled, err)
	}
	stored, err = svc.GetDiscount(coupon.Id)
	if err != nil || stored.Used != 0 {
		t.Fatalf("used after cancel = %d, %v; want 0", stored.Used, err)
	}
	// The buyer must be able to reuse the code after dropping the order.
	if _, err := svc.CreateOrderWithDiscount(501, plan, []int{1}, "off20"); err != nil {
		t.Fatalf("reuse after cancel: %v", err)
	}
}

// Every cap the shop advertises is enforced by the service, not by the screens.
func TestDiscountLimitsAreEnforced(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	plan := ShopPlan{Id: "p100", TrafficGB: 10, Days: 30, Price: 100_000}

	seedDiscount(t, svc, model.ShopDiscount{Code: "ONCE", Value: 10, MaxUses: 1})
	if _, err := svc.SaveDiscount(model.ShopDiscount{Code: "ONCE", Kind: model.ShopDiscountPercent, Value: 10}); !errors.Is(err, ErrShopDiscountExists) {
		t.Fatalf("duplicate code err = %v, want ErrShopDiscountExists", err)
	}
	if _, err := svc.CreateOrderWithDiscount(600, plan, []int{1}, "once"); err != nil {
		t.Fatalf("first use: %v", err)
	}
	if _, err := svc.QuoteDiscount(601, plan, "once"); !errors.Is(err, ErrShopDiscountExhausted) {
		t.Fatalf("second buyer err = %v, want ErrShopDiscountExhausted", err)
	}

	seedDiscount(t, svc, model.ShopDiscount{Code: "PER", Value: 10, PerUserMax: 1})
	if _, err := svc.CreateOrderWithDiscount(602, plan, []int{1}, "per"); err != nil {
		t.Fatalf("first use: %v", err)
	}
	if _, err := svc.QuoteDiscount(602, plan, "per"); !errors.Is(err, ErrShopDiscountPerUser) {
		t.Fatalf("same buyer err = %v, want ErrShopDiscountPerUser", err)
	}

	seedDiscount(t, svc, model.ShopDiscount{Code: "OLD", Value: 10, ExpiresAt: time.Now().Add(-time.Minute).UnixMilli()})
	if _, err := svc.QuoteDiscount(603, plan, "old"); !errors.Is(err, ErrShopDiscountExpired) {
		t.Fatalf("expired err = %v, want ErrShopDiscountExpired", err)
	}

	seedDiscount(t, svc, model.ShopDiscount{Code: "BIG", Value: 10, MinPrice: 200_000})
	if _, err := svc.QuoteDiscount(604, plan, "big"); !errors.Is(err, ErrShopDiscountMinPrice) {
		t.Fatalf("min price err = %v, want ErrShopDiscountMinPrice", err)
	}

	seedDiscount(t, svc, model.ShopDiscount{Code: "SCOPE", Value: 10, Plans: `["another"]`})
	if _, err := svc.QuoteDiscount(605, plan, "scope"); !errors.Is(err, ErrShopDiscountScope) {
		t.Fatalf("plan scope err = %v, want ErrShopDiscountScope", err)
	}

	seedDiscount(t, svc, model.ShopDiscount{Code: "CAT", Value: 10, Categories: `["Monthly"]`})
	monthly := ShopPlan{Id: "p101", Category: "Monthly", TrafficGB: 10, Days: 30, Price: 100_000}
	if _, err := svc.QuoteDiscount(606, monthly, "cat"); err != nil {
		t.Fatalf("category scope: %v", err)
	}

	if _, err := svc.QuoteDiscount(607, plan, ""); err != nil {
		t.Fatalf("an empty code must be the plain price: %v", err)
	}
}

// An amount coupon never charges less than zero, and the wallet pays, debits and
// counts the coupon in one transaction.
func TestDiscountAmountAndWalletPayment(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	seedWalletShop(t, 0, 0)
	svc := &ShopService{}
	plan := ShopPlan{Id: "pwallet", TrafficGB: 10, Days: 30, Price: 100_000}
	seedDiscount(t, svc, model.ShopDiscount{Code: "FIX", Kind: model.ShopDiscountAmount, Value: 30_000})
	if err := svc.CreditWallet(701, 200_000, model.ShopWalletAdjust, 0); err != nil {
		t.Fatalf("credit: %v", err)
	}

	order, err := svc.PayOrderFromWalletWithDiscount(701, plan, []int{1}, "FIX")
	if err != nil {
		t.Fatalf("wallet pay: %v", err)
	}
	if order.Price != 70_000 || order.DiscountAmount != 30_000 || !order.PaidFromWallet {
		t.Fatalf("order = %#v, want 70000 after a 30000 amount discount", order)
	}
	if balance, _ := svc.WalletBalance(701); balance != 130_000 {
		t.Fatalf("balance = %d, want 130000", balance)
	}
	coupon, _ := svc.GetDiscount(1)
	if coupon.Used != 1 {
		t.Fatalf("used = %d, want 1", coupon.Used)
	}

	// A fixed amount larger than the price caps at the price instead of going negative.
	clamped := discountAmount(model.ShopDiscount{Kind: model.ShopDiscountAmount, Value: 500_000}, plan.Price)
	if clamped != plan.Price {
		t.Fatalf("clamped amount = %d, want %d", clamped, plan.Price)
	}
}

// A limited plan cannot oversell: open orders reserve the copies, and a cancel
// gives the last one back.
func TestStockCapsTheCopiesOnSale(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	saved, err := svc.CreatePlan(ShopPlan{TrafficGB: 10, Days: 30, Price: 50_000, Stock: 2})
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	plan := *saved

	first, err := svc.CreateOrder(801, plan, []int{1})
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	if _, err := svc.CreateOrder(802, plan, []int{1}); err != nil {
		t.Fatalf("second: %v", err)
	}
	if _, err := svc.CreateOrder(803, plan, []int{1}); !errors.Is(err, ErrShopOutOfStock) {
		t.Fatalf("third err = %v, want ErrShopOutOfStock", err)
	}
	remaining, err := svc.StockRemaining(plan.Id)
	if err != nil || remaining != 0 {
		t.Fatalf("remaining = %d, %v; want 0", remaining, err)
	}
	if canceled, err := svc.CancelAwaitingOrder(first.Id); err != nil || !canceled {
		t.Fatalf("cancel = %v, %v", canceled, err)
	}
	if _, err := svc.CreateOrder(803, plan, []int{1}); err != nil {
		t.Fatalf("after a cancel: %v", err)
	}
	if remaining, err := svc.StockRemaining(plan.Id); err != nil || remaining != 0 {
		t.Fatalf("remaining = %d, %v; want 0", remaining, err)
	}
}

// The alert is based on the approved orders and the configured threshold.
func TestLowStockAlertFollowsApprovedOrders(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.LowStockThreshold = 1
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	saved, err := svc.CreatePlan(ShopPlan{TrafficGB: 10, Days: 30, Price: 50_000, Stock: 3})
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	plan := *saved
	for i := 0; i < 2; i++ {
		row := &model.ShopOrder{
			TgUserID: int64(900 + i),
			PlanId:   plan.Id,
			Price:    plan.Price,
			Status:   model.ShopOrderApproved,
		}
		if err := database.GetDB().Create(row).Error; err != nil {
			t.Fatalf("seed approved order: %v", err)
		}
	}
	alert, err := svc.CheckStockAlert(plan.Id)
	if err != nil || alert == nil {
		t.Fatalf("alert = %#v, %v; want one", alert, err)
	}
	if alert.Remaining != 1 || alert.Threshold != 1 {
		t.Fatalf("alert = %#v, want 1 left at threshold 1", alert)
	}
	// A generous stock has nothing to report.
	bigSaved, err := svc.CreatePlan(ShopPlan{TrafficGB: 50, Days: 30, Price: 50_000, Stock: 50})
	if err != nil {
		t.Fatalf("create big plan: %v", err)
	}
	if alert, err := svc.CheckStockAlert(bigSaved.Id); err != nil || alert != nil {
		t.Fatalf("alert for a full plan = %#v, %v; want nil", alert, err)
	}
}

// A blocked buyer cannot order or charge, and unblocking restores both.
func TestBlocklistRefusesOrdersAndTopups(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	seedWalletShop(t, 0, 0)
	svc := &ShopService{}
	plan := ShopPlan{Id: "blocked", TrafficGB: 10, Days: 30, Price: 50_000}

	if err := svc.BlockBuyer(1001); err != nil {
		t.Fatalf("block: %v", err)
	}
	if blocked, err := svc.IsBuyerBlocked(1001); err != nil || !blocked {
		t.Fatalf("is blocked = %v, %v; want true", blocked, err)
	}
	if _, err := svc.CreateOrder(1001, plan, []int{1}); !errors.Is(err, ErrShopBuyerBlocked) {
		t.Fatalf("order err = %v, want ErrShopBuyerBlocked", err)
	}
	if _, err := svc.CreateTopup(1001, 100_000); !errors.Is(err, ErrShopBuyerBlocked) {
		t.Fatalf("top-up err = %v, want ErrShopBuyerBlocked", err)
	}
	if err := svc.UnblockBuyer(1001); err != nil {
		t.Fatalf("unblock: %v", err)
	}
	if _, err := svc.CreateOrder(1001, plan, []int{1}); err != nil {
		t.Fatalf("order after unblock: %v", err)
	}
	// Blocking twice keeps one entry.
	if err := svc.BlockBuyer(1001); err != nil {
		t.Fatalf("re-block: %v", err)
	}
	if err := svc.BlockBuyer(1001); err != nil {
		t.Fatalf("block twice: %v", err)
	}
	blocked, _ := svc.BlockedBuyers()
	if len(blocked) != 1 {
		t.Fatalf("blocklist = %#v, want one entry", blocked)
	}
}
