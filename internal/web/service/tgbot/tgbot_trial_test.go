package tgbot

import (
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// seedTrialShop keeps the wallet shop's settings and turns the trial on, sized
// 2GB/3d, which is what every trial screen test reads.
func seedTrialShop(t *testing.T) service.ShopPlan {
	t.Helper()
	plan := seedWalletShop(t)
	svc := &service.ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.TrialEnable = true
	settings.TrialTrafficGB = 2
	settings.TrialDays = 3
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("save trial settings: %v", err)
	}
	return plan
}

// The trial button appears only when the admin offers one, and its label says
// what the buyer gets.
func TestShopShowsTheTrialButtonOnlyWhenOffered(t *testing.T) {
	localizeWithRealBundle(t)
	seedWalletShop(t)

	off, offCalls := newScreenTgbot(t, false)
	off.screenShop(777)
	if all := joinedCalls(offCalls()); strings.Contains(all, cbShopTrial) {
		t.Fatalf("a shop with no trial still shows its button:\n%s", all)
	}

	seedTrialShop(t)
	on, onCalls := newScreenTgbot(t, false)
	on.screenShop(777)
	all := joinedCalls(onCalls())
	if !strings.Contains(all, cbShopTrial) {
		t.Fatalf("the trial button is missing:\n%s", all)
	}
	if !strings.Contains(all, "2 GB") || !strings.Contains(all, "3d") {
		t.Fatalf("the trial button does not name its size:\n%s", all)
	}
}

// A buyer who already took the trial is told so, not handed a second package.
func TestShopTrialIsRefusedOnce(t *testing.T) {
	localizeWithRealBundle(t)
	seedTrialShop(t)
	if err := database.GetDB().Create(&model.ShopOrder{
		TgUserID: 4242, PlanId: service.ShopTrialPlanID, Status: model.ShopOrderApproved, Email: "tg4242-trial",
	}).Error; err != nil {
		t.Fatalf("seed the taken trial: %v", err)
	}

	tb, calls := newScreenTgbot(t, false)
	tb.startShopTrial(777, 4242, "cb-1")
	if all := joinedCalls(calls()); !strings.Contains(all, "already took the free trial") {
		t.Fatalf("a second trial is not refused on screen:\n%s", all)
	}
}

// A resend serves the buyer's own approved order only: another buyer's order and
// a still-pending one both read as not found.
func TestShopResendOnlyServesTheOwnersApprovedOrder(t *testing.T) {
	localizeWithRealBundle(t)
	seedTrialShop(t)
	db := database.GetDB()
	other := &model.ShopOrder{TgUserID: 9001, PlanId: "paid", Status: model.ShopOrderApproved, Email: "tg9001-abc"}
	mine := &model.ShopOrder{TgUserID: 4242, PlanId: "paid", Status: model.ShopOrderApproved, Email: "tg4242-abc"}
	pending := &model.ShopOrder{TgUserID: 4242, PlanId: "paid", Status: model.ShopOrderPending}
	for _, row := range []*model.ShopOrder{other, mine, pending} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed an order: %v", err)
		}
	}

	tb, calls := newScreenTgbot(t, false)
	tb.resendShopOrder(4242, other.Id, "cb-1")
	if all := joinedCalls(calls()); !strings.Contains(all, "This order was not found.") {
		t.Fatalf("another buyer's order was served:\n%s", all)
	}
	tb.resendShopOrder(4242, pending.Id, "cb-2")
	if all := joinedCalls(calls()); !strings.Contains(all, "This order was not found.") {
		t.Fatalf("a pending order was served as delivered:\n%s", all)
	}
	tb.resendShopOrder(4242, mine.Id, "cb-3")
	if all := joinedCalls(calls()); !strings.Contains(all, "sent again") {
		t.Fatalf("the owner's approved order was not re-sent:\n%s", all)
	}
}

// Both new buttons belong to the buyer, so the gate must let them through while
// the ownership checks above still run.
func TestShopTrialCallbacksAreGatedByRole(t *testing.T) {
	for _, data := range []string{cbShopTrial, shopCallbackResend + " 3"} {
		if !isClientSelfCallback(data) {
			t.Errorf("%q is a buyer's own button but the gate refuses it", data)
		}
		if !strangerCallbackAllowed(data) {
			t.Errorf("%q is a public store button but a stranger is refused", data)
		}
	}
}
