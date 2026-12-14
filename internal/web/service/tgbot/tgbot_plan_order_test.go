package tgbot

import (
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// The buyer's buttons follow the panel's saved order, so moving a plan in the
// panel is what decides which package a buyer sees first.
func TestBuyerButtonsFollowTheSavedPlanOrder(t *testing.T) {
	localizeWithRealBundle(t)
	seedWalletShop(t)
	svc := &service.ShopService{}
	plan, err := svc.CreatePlan(service.ShopPlan{TrafficGB: 10, Days: 30, Price: 80_000})
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	plans, err := svc.ListPlans()
	if err != nil {
		t.Fatalf("list plans: %v", err)
	}
	first := plans[0].Id
	if err := svc.MovePlan(plan.Id, true); err != nil {
		t.Fatalf("move the new plan up: %v", err)
	}

	tb, calls := newScreenTgbot(t, false)
	tb.screenShop(793)
	joined := joinedCalls(calls())
	newAt := strings.Index(joined, "shop_plan "+plan.Id)
	firstAt := strings.Index(joined, "shop_plan "+first)
	if newAt < 0 || firstAt < 0 {
		t.Fatalf("the shop does not list both plans:\n%s", joined)
	}
	if newAt > firstAt {
		t.Fatalf("the moved plan is drawn after the first one:\n%s", joined)
	}
}
