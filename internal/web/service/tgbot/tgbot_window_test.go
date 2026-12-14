package tgbot

import (
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

const windowStamp = "2006-01-02 15:04"

// seedWindowShop opens the wallet shop and adds a second plan carrying the
// window under test. It returns the plan and the stamp the bot should print.
func seedWindowShop(t *testing.T, window service.ShopPlan) (service.ShopPlan, string) {
	t.Helper()
	seedWalletShop(t)
	plan, err := (&service.ShopService{}).CreatePlan(window)
	if err != nil {
		t.Fatalf("create windowed plan: %v", err)
	}
	stamp := ""
	if plan.SellFrom > 0 {
		stamp = time.UnixMilli(plan.SellFrom).Format(windowStamp)
	} else if plan.SellUntil > 0 {
		stamp = time.UnixMilli(plan.SellUntil).Format(windowStamp)
	}
	return *plan, stamp
}

// callbackAnswerText is what a tapped button answers in the toast; joinedCalls
// only flattens message bodies, so callback replies need their own reader.
func callbackAnswerText(calls []apiCall) string {
	for _, call := range calls {
		if call.Method != "answerCallbackQuery" {
			continue
		}
		if text, ok := call.Payload["text"].(string); ok {
			return text
		}
	}
	return ""
}

// A package scheduled for later is not gone: the confirm screen names the day it
// opens instead of claiming the shop is closed.
func TestScheduledPlanSaysWhenItOpens(t *testing.T) {
	localizeWithRealBundle(t)
	opensAt := time.Now().Add(48 * time.Hour).Truncate(time.Minute)
	plan, stamp := seedWindowShop(t, service.ShopPlan{
		TrafficGB: 50, Days: 30, Price: 200_000, SellFrom: opensAt.UnixMilli(),
	})
	shopDiscountCodeClear(8701)
	t.Cleanup(func() { shopDiscountCodeClear(8701) })

	tb, calls := newScreenTgbot(t, false)
	tb.screenShopConfirm(777, 8701, plan.Id)
	if joined := joinedCalls(calls()); !strings.Contains(joined, "opens on "+stamp) {
		t.Fatalf("the confirm screen did not say when the plan opens:\n%s", joined)
	}
}

// The tap that arrives after the shelf was redrawn answers the same date rather
// than opening a checkout that would fail at the last step.
func TestScheduledPlanTapAnswersTheDate(t *testing.T) {
	localizeWithRealBundle(t)
	opensAt := time.Now().Add(24 * time.Hour).Truncate(time.Minute)
	plan, stamp := seedWindowShop(t, service.ShopPlan{
		TrafficGB: 60, Days: 30, Price: 200_000, SellFrom: opensAt.UnixMilli(),
	})

	tb, calls := newScreenTgbot(t, false)
	tb.shopBuy(778, 8702, plan.Id, "cb-scheduled")
	if answer := callbackAnswerText(calls()); !strings.Contains(answer, stamp) {
		t.Fatalf("the tap answered %q; want the opening date %s", answer, stamp)
	}
	if joined := joinedCalls(calls()); strings.Contains(joined, "shop_pay ") {
		t.Fatalf("a scheduled plan opened a checkout:\n%s", joined)
	}
}

// A window that has closed is not "starting soon": the same tap says the shop is
// unavailable instead of promising a date that never comes.
func TestClosedWindowPlanIsRefusedWithoutADate(t *testing.T) {
	localizeWithRealBundle(t)
	plan, _ := seedWindowShop(t, service.ShopPlan{
		TrafficGB: 80, Days: 30, Price: 200_000, SellUntil: time.Now().Add(-time.Hour).UnixMilli(),
	})

	tb, calls := newScreenTgbot(t, false)
	tb.screenShopConfirm(777, 8703, plan.Id)
	joined := joinedCalls(calls())
	if strings.Contains(joined, "opens on") {
		t.Fatalf("a closed window was described as upcoming:\n%s", joined)
	}
	if !strings.Contains(joined, "not available") {
		t.Fatalf("a closed window was not reported as unavailable:\n%s", joined)
	}
}

// The owner's list says which of three states a package is in, so a scheduled
// plan is not mistaken for one that sells right now.
func TestAdminPlanListShowsTheWindowState(t *testing.T) {
	localizeWithRealBundle(t)
	now := time.Now()
	plan, stamp := seedWindowShop(t, service.ShopPlan{
		TrafficGB: 50, Days: 30, Price: 200_000, SellFrom: now.Add(24 * time.Hour).UnixMilli(),
	})
	svc := &service.ShopService{}
	if _, err := svc.CreatePlan(service.ShopPlan{
		TrafficGB: 80, Days: 30, Price: 200_000, SellUntil: now.Add(-time.Hour).UnixMilli(),
	}); err != nil {
		t.Fatalf("create closed plan: %v", err)
	}

	tb, calls := newScreenTgbot(t, false)
	tb.screenShopPlans(777)
	joined := joinedCalls(calls())
	if !strings.Contains(joined, "from "+stamp) {
		t.Fatalf("the list does not show when %s opens:\n%s", plan.Id, joined)
	}
	if !strings.Contains(joined, "ended") {
		t.Fatalf("the list does not mark the closed window:\n%s", joined)
	}
	if !strings.Contains(joined, "on sale") {
		t.Fatalf("the list lost the plain on-sale status:\n%s", joined)
	}
}

// The retry button on an old order follows the window too, and says when the
// plan comes back instead of dropping the buyer with no explanation.
func TestBuyAgainOnAScheduledPlanSaysWhenItOpens(t *testing.T) {
	localizeWithRealBundle(t)
	plan, stamp := seedWindowShop(t, service.ShopPlan{
		TrafficGB: 70, Days: 30, Price: 200_000, SellFrom: time.Now().Add(36 * time.Hour).UnixMilli(),
	})
	order := seedSettledOrder(t, 4242, plan.Id, model.ShopOrderCanceled, "")

	tb, calls := newScreenTgbot(t, false)
	tb.shopBuyAgain(783, 4242, order.Id, "cb-again-later")
	if answer := callbackAnswerText(calls()); !strings.Contains(answer, stamp) {
		t.Fatalf("the retry answered %q; want the opening date %s", answer, stamp)
	}
}
