package tgbot

import (
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// openAutoDeliverShop turns automatic delivery on for the wallet shop, leaving the
// inbound the seed names missing so delivery has to fail on purpose.
func openAutoDeliverShop(t *testing.T) service.ShopPlan {
	t.Helper()
	plan := seedWalletShop(t)
	svc := &service.ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.WalletAutoDeliver = true
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	if err := svc.CreditWallet(4242, plan.Price*2, model.ShopWalletTopup, 0); err != nil {
		t.Fatalf("credit the wallet: %v", err)
	}
	return plan
}

// The per-buyer cap reads on screen like any other refusal, so a buyer knows why
// the plan they already own cannot be bought again.
func TestShopWalletPayNamesThePerBuyerLimit(t *testing.T) {
	localizeWithRealBundle(t)
	plan := seedWalletShop(t)
	svc := &service.ShopService{}
	if _, err := svc.UpdatePlan(plan.Id, service.ShopPlan{
		TrafficGB: plan.TrafficGB, Days: plan.Days, Price: plan.Price, PerBuyer: 1,
	}); err != nil {
		t.Fatalf("cap the plan: %v", err)
	}
	if err := svc.CreditWallet(4242, plan.Price*2, model.ShopWalletTopup, 0); err != nil {
		t.Fatalf("credit the wallet: %v", err)
	}
	if err := database.GetDB().Create(&model.ShopOrder{
		TgUserID: 4242, PlanId: plan.Id, Status: model.ShopOrderApproved, Email: "tg4242-x",
	}).Error; err != nil {
		t.Fatalf("seed the delivered copy: %v", err)
	}

	tb, calls := newScreenTgbot(t, false)
	tb.shopWalletPay(777, 4242, plan.Id, "cb-1")
	if all := joinedCalls(calls()); !strings.Contains(all, "reached the limit for this plan") {
		t.Fatalf("the per-buyer cap is not named on screen:\n%s", all)
	}
}

// Automatic delivery is a convenience, never a way to lose a paid order: when the
// delivery fails the order stays in the admin queue with the money already taken.
func TestShopWalletAutoDeliverFallsBackToTheQueue(t *testing.T) {
	localizeWithRealBundle(t)
	plan := openAutoDeliverShop(t)

	tb, _ := newScreenTgbot(t, false)
	tb.shopWalletPay(777, 4242, plan.Id, "cb-1")

	order, err := (&service.ShopService{}).OpenOrder(4242)
	if err != nil || order == nil {
		t.Fatalf("the paid order disappeared: %v", err)
	}
	if order.Status != model.ShopOrderPending {
		t.Fatalf("status = %s; want the failed delivery to leave it pending", order.Status)
	}
	if order.Email != "" {
		t.Fatalf("email = %q; want no delivered client on a failed delivery", order.Email)
	}
}
