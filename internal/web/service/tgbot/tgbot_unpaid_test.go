package tgbot

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// openUnpaidShop turns the shop on with an unpaid-order timeout.
func openUnpaidShop(t *testing.T, hours int) {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &service.ShopService{}
	if err := svc.SaveSettings(service.ShopSettings{
		Enable:      true,
		CardNumber:  "1234",
		CardHolder:  "Store",
		InboundIds:  []int{1},
		UnpaidHours: hours,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
}

// seedShopOrder stores one order in the state a test needs.
func seedShopOrder(t *testing.T, tgUserID int64, status string, createdAt int64) *model.ShopOrder {
	t.Helper()
	order := &model.ShopOrder{
		TgUserID: tgUserID, PlanId: "any", PlanTitle: "10 GB", Days: 30,
		Price: 100_000, Status: status, CreatedAt: createdAt,
	}
	if err := database.GetDB().Create(order).Error; err != nil {
		t.Fatalf("create order: %v", err)
	}
	return order
}

// The buyer's history carries a cancel button for each unpaid order, and the
// callback it sends is one the dispatcher recognises.
func TestShopHistoryOffersCancelForAnUnpaidOrder(t *testing.T) {
	localizeWithRealBundle(t)
	openUnpaidShop(t, 0)
	order := seedShopOrder(t, 4242, model.ShopOrderAwaitingReceipt, time.Now().UnixMilli())

	tb, calls := newScreenTgbot(t, false)
	tb.screenMyOrders(778, 4242)
	all := joinedCalls(calls())
	want := shopCallbackOrderCancel + " " + strconv.Itoa(order.Id)
	if !strings.Contains(all, want) {
		t.Fatalf("the history has no cancel button for the unpaid order:\n%s", all)
	}
	if action, rest, ok := splitShopCallback(want); !ok || action != shopCallbackOrderCancel || rest != strconv.Itoa(order.Id) {
		t.Fatalf("split = %q, %q, %v; want the cancel callback and its id", action, rest, ok)
	}
	if !strangerCallbackAllowed(want) {
		t.Fatal("a buyer with no client may not press their own cancel button")
	}
}

// Cancelling from the history drops the order, says so, and repaints the history
// with the new state so the button does not linger.
func TestShopCancelFromHistoryCancelsTheOrder(t *testing.T) {
	localizeWithRealBundle(t)
	openUnpaidShop(t, 0)
	order := seedShopOrder(t, 4242, model.ShopOrderAwaitingReceipt, time.Now().UnixMilli())

	tb, calls := newScreenTgbot(t, false)
	tb.cancelShopOrderByID(778, 4242, order.Id, "cb-1")

	stored, err := (&service.ShopService{}).GetOrder(order.Id)
	if err != nil || stored.Status != model.ShopOrderCanceled {
		t.Fatalf("status = %q, %v; want canceled", stored.Status, err)
	}
	all := joinedCalls(calls())
	if !strings.Contains(all, "cancelled") {
		t.Fatalf("the buyer was not told the order was dropped:\n%s", all)
	}
	if strings.Contains(all, shopCallbackOrderCancel+" "+strconv.Itoa(order.Id)) {
		t.Fatalf("the cancel button survived the cancel:\n%s", all)
	}
}

// A stale button on someone else's order reads as not found, and an order the
// admin already holds is refused with its own reason; neither changes the row.
func TestShopCancelFromHistoryRefusesOtherStates(t *testing.T) {
	localizeWithRealBundle(t)
	openUnpaidShop(t, 0)
	order := seedShopOrder(t, 4242, model.ShopOrderAwaitingReceipt, time.Now().UnixMilli())

	tb, calls := newScreenTgbot(t, false)
	tb.cancelShopOrderByID(778, 9999, order.Id, "cb-x")
	if all := joinedCalls(calls()); !strings.Contains(all, "not found") {
		t.Fatalf("a foreign cancel did not answer not found:\n%s", all)
	}

	pending := seedShopOrder(t, 4243, model.ShopOrderPending, time.Now().UnixMilli())
	tb, calls = newScreenTgbot(t, false)
	tb.cancelShopOrderByID(778, 4243, pending.Id, "cb-y")
	if all := joinedCalls(calls()); !strings.Contains(all, "no longer be cancelled") {
		t.Fatalf("a pending cancel did not answer its reason:\n%s", all)
	}
	if stored, err := (&service.ShopService{}).GetOrder(pending.Id); err != nil || stored.Status != model.ShopOrderPending {
		t.Fatalf("a refused cancel changed the row to %q", stored.Status)
	}
}

// The expiry scan tells each buyer their order was dropped, names it, and offers
// the way back into the shop.
func TestShopUnpaidExpiryNotifiesTheBuyer(t *testing.T) {
	localizeWithRealBundle(t)
	openUnpaidShop(t, 24)
	old := time.Now().Add(-25 * time.Hour).UnixMilli()
	order := seedShopOrder(t, 4242, model.ShopOrderAwaitingReceipt, old)

	tb, calls := newScreenTgbot(t, false)
	tb.expireUnpaidOrders()

	texts := sentTexts(calls())
	if len(texts) != 1 {
		t.Fatalf("notices = %v; want one for the expired order", texts)
	}
	if !strings.Contains(texts[0], "#"+strconv.Itoa(order.Id)) {
		t.Fatalf("the notice does not name the order:\n%s", texts[0])
	}
	if !strings.Contains(joinedCalls(calls()), cbShop) {
		t.Fatalf("the notice has no way back into the shop:\n%s", joinedCalls(calls()))
	}
	if stored, err := (&service.ShopService{}).GetOrder(order.Id); err != nil || stored.Status != model.ShopOrderCanceled {
		t.Fatalf("status = %q, %v; want canceled", stored.Status, err)
	}

	// Nothing left to expire means nothing sent.
	tb, calls = newScreenTgbot(t, false)
	tb.expireUnpaidOrders()
	if texts := sentTexts(calls()); len(texts) != 0 {
		t.Fatalf("a second scan sent %v; want nothing", texts)
	}
}
