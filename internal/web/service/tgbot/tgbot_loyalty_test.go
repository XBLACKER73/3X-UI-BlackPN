package tgbot

import (
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// openLoyaltyShop turns on a 10% discount for a buyer who already holds one
// approved order, and gives buyer 4242 that order.
func openLoyaltyShop(t *testing.T) service.ShopPlan {
	t.Helper()
	plan := seedWalletShop(t)
	svc := &service.ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.LoyaltyEnable = true
	settings.LoyaltyOrders = 1
	settings.LoyaltyPercent = 10
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("save loyalty settings: %v", err)
	}
	if err := database.GetDB().Create(&model.ShopOrder{
		TgUserID: 4242, PlanId: plan.Id, Status: model.ShopOrderApproved, Email: "tg4242-old",
	}).Error; err != nil {
		t.Fatalf("seed the approved order: %v", err)
	}
	return plan
}

// The confirm card names the loyalty saving and hides the coupon clear button,
// because there is no code to clear. With a code the two lines stack.
func TestShopConfirmShowsTheLoyaltyPrice(t *testing.T) {
	localizeWithRealBundle(t)
	plan := openLoyaltyShop(t)
	svc := &service.ShopService{}
	shopDiscountCodeClear(4242)
	t.Cleanup(func() { shopDiscountCodeClear(4242) })

	tb, calls := newScreenTgbot(t, false)
	tb.screenShopConfirm(777, 4242, plan.Id)
	all := joinedCalls(calls())
	if !strings.Contains(all, "Loyal buyer") {
		t.Fatalf("the confirm card does not name the loyalty discount:\n%s", all)
	}
	if !strings.Contains(all, "12,000") || !strings.Contains(all, "108,000") {
		t.Fatalf("the loyalty saving or the reduced price is missing:\n%s", all)
	}
	if strings.Contains(all, shopCallbackDiscountClear) {
		t.Fatalf("a loyalty-only price still offers the coupon clear button:\n%s", all)
	}
	if !strings.Contains(all, "120,000") {
		t.Fatalf("the plan price is not shown before the discount:\n%s", all)
	}

	// A coupon applies to the already reduced price.
	if _, err := svc.SaveDiscount(model.ShopDiscount{
		Code: "OFF20", Kind: model.ShopDiscountPercent, Value: 20, Enable: true,
	}); err != nil {
		t.Fatalf("save coupon: %v", err)
	}
	shopDiscountCodeSet(4242, "OFF20")
	tb, calls = newScreenTgbot(t, false)
	tb.screenShopConfirm(777, 4242, plan.Id)
	all = joinedCalls(calls())
	if !strings.Contains(all, "86,400") {
		t.Fatalf("the stacked price is %v; want 86400 after 10%% loyalty and 20%% coupon:\n%s", all, all)
	}
	if !strings.Contains(all, shopCallbackDiscountClear) {
		t.Fatalf("a coupon'd price does not offer the clear button:\n%s", all)
	}
}

// A buyer below the threshold sees the plain price and no loyalty line.
func TestShopConfirmWithoutLoyalty(t *testing.T) {
	localizeWithRealBundle(t)
	openLoyaltyShop(t)
	svc := &service.ShopService{}
	plan, err := svc.CreatePlan(service.ShopPlan{TrafficGB: 5, Days: 30, Price: 50_000})
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	shopDiscountCodeClear(9999)
	t.Cleanup(func() { shopDiscountCodeClear(9999) })

	tb, calls := newScreenTgbot(t, false)
	tb.screenShopConfirm(777, 9999, plan.Id)
	all := joinedCalls(calls())
	if strings.Contains(all, "Loyal buyer") {
		t.Fatalf("a first-time buyer was offered the loyalty price:\n%s", all)
	}
	if !strings.Contains(all, "50,000") {
		t.Fatalf("the plain price is missing:\n%s", all)
	}
}
