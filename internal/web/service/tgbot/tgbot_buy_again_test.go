package tgbot

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// seedSettledOrder stores a refused or dropped order for a plan, with the note
// the admin left on it.
func seedSettledOrder(t *testing.T, tgUserID int64, planID, status, reason string) *model.ShopOrder {
	t.Helper()
	order := seedShopOrder(t, tgUserID, status, time.Now().UnixMilli())
	if err := database.GetDB().Model(&model.ShopOrder{}).Where("id = ?", order.Id).
		Updates(map[string]any{"plan_id": planID, "reject_reason": reason}).Error; err != nil {
		t.Fatalf("settle order: %v", err)
	}
	return order
}

// The buyer's history keeps the admin's note on a refused order and offers the
// same plan again, so the refusal is explained long after the one-off message.
func TestBuyerHistoryExplainsARefusalAndOffersAnotherTry(t *testing.T) {
	localizeWithRealBundle(t)
	plan := seedWalletShop(t)
	order := seedSettledOrder(t, 4242, plan.Id, model.ShopOrderRejected, "Card name mismatch")
	id := strconv.Itoa(order.Id)

	tb, calls := newScreenTgbot(t, false)
	tb.screenMyOrders(777, 4242)
	joined := joinedCalls(calls())
	if !strings.Contains(joined, "Card name mismatch") {
		t.Fatalf("the history lost the refusal note:\n%s", joined)
	}
	if !strings.Contains(joined, shopCallbackBuyAgain+" "+id) {
		t.Fatalf("the history has no buy-again button:\n%s", joined)
	}
}

// A dropped order offers the same retry, and the tap reopens its checkout.
func TestBuyAgainReopensThePlan(t *testing.T) {
	localizeWithRealBundle(t)
	plan := seedWalletShop(t)
	order := seedSettledOrder(t, 4242, plan.Id, model.ShopOrderCanceled, "")

	tb, calls := newScreenTgbot(t, false)
	tb.shopBuyAgain(780, 4242, order.Id, "cb-again")
	joined := joinedCalls(calls())
	if !strings.Contains(joined, "shop_pay "+plan.Id) {
		t.Fatalf("the retry did not open the checkout:\n%s", joined)
	}
	if !strings.Contains(joined, "1234-5678") {
		t.Fatalf("the checkout has no card:\n%s", joined)
	}
}

// Somebody else's order opens nothing: the button is the buyer's alone.
func TestBuyAgainRefusesAnothersOrder(t *testing.T) {
	localizeWithRealBundle(t)
	plan := seedWalletShop(t)
	order := seedSettledOrder(t, 4242, plan.Id, model.ShopOrderRejected, "Card name mismatch")

	tb, calls := newScreenTgbot(t, false)
	tb.shopBuyAgain(781, 9999, order.Id, "cb-stranger")
	if joined := joinedCalls(calls()); strings.Contains(joined, "shop_pay "+plan.Id) {
		t.Fatalf("a stranger opened the buyer's checkout:\n%s", joined)
	}
}

// A plan the shop stopped selling says so and leaves the history on screen.
func TestBuyAgainReportsAGonePlan(t *testing.T) {
	localizeWithRealBundle(t)
	seedWalletShop(t)
	order := seedSettledOrder(t, 4242, "deleted-plan", model.ShopOrderRejected, "")

	tb, calls := newScreenTgbot(t, false)
	tb.shopBuyAgain(782, 4242, order.Id, "cb-gone")
	joined := joinedCalls(calls())
	if strings.Contains(joined, "shop_pay ") {
		t.Fatalf("a gone plan opened a checkout:\n%s", joined)
	}
	if !strings.Contains(joined, "10 GB") {
		t.Fatalf("the history was not redrawn:\n%s", joined)
	}
}
