package tgbot

import (
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"

	"github.com/mymmrac/telego"
)

func conflictPhotoMessage(actor chatUser, fileID string) *telego.Message {
	return &telego.Message{
		MessageID: 21,
		Chat:      telego.Chat{ID: actor.chatID, Type: "private"},
		From:      &telego.User{ID: actor.userID},
		Photo:     []telego.PhotoSize{{FileID: fileID}},
	}
}

func adminReceiptNotices(calls []apiCall, marker string) int {
	count := 0
	for _, call := range calls {
		if call.Method != "sendPhoto" {
			continue
		}
		if caption, _ := call.Payload["caption"].(string); strings.Contains(caption, marker) {
			count++
		}
	}
	return count
}

// A stale plan button pressed while a top-up waits for its photo must not open
// an order, and the next receipt belongs to that top-up alone.
func TestStaleShopBuyCallbackCannotCreateAnOrderBesideAnAwaitingTopup(t *testing.T) {
	localizeWithRealBundle(t)
	plan := seedWalletShop(t)
	setTestAdmins(t, 9999)
	shopDiscountCodeClear(8801)
	t.Cleanup(func() { shopDiscountCodeClear(8801) })
	svc := &service.ShopService{}
	topup, err := svc.CreateTopup(8801, 50_000)
	if err != nil {
		t.Fatalf("create top-up: %v", err)
	}

	tb, calls := newScreenTgbot(t, false)
	tb.shopBuy(778, 8801, plan.Id, "cb-stale-buy")
	if got := callbackAnswerText(calls()); got != "You already have an open top-up. Finish or cancel it first." {
		t.Fatalf("stale buy answer = %q, want the open top-up notice", got)
	}
	orders, err := svc.OrdersOfUser(8801, 10)
	if err != nil {
		t.Fatalf("orders: %v", err)
	}
	if len(orders) != 0 {
		t.Fatalf("stale buy created orders = %#v, want none", orders)
	}

	actor := chatUser{chatID: 778, userID: 8801}
	if !tb.handleWalletReceipt(conflictPhotoMessage(actor, "topup-receipt"), actor) {
		t.Fatal("the receipt was not attached to the awaiting top-up")
	}
	updated, err := svc.GetTopup(topup.Id)
	if err != nil {
		t.Fatalf("read top-up: %v", err)
	}
	if updated.Status != model.ShopOrderPending || updated.ReceiptFileID != "topup-receipt" {
		t.Fatalf("top-up after receipt = %#v, want pending with the uploaded receipt", updated)
	}
	if orders, err := svc.OrdersOfUser(8801, 10); err != nil || len(orders) != 0 {
		t.Fatalf("orders after the top-up receipt = %#v, %v; want none", orders, err)
	}
}

// While an order awaits its receipt the wallet wizard must not start, and a
// quick-amount tap must not open a top-up beside it.
func TestAwaitingOrderBlocksWalletWizardAndPreset(t *testing.T) {
	localizeWithRealBundle(t)
	plan := openCheckoutBotShop(t, "", "", []int64{50_000})
	userStateMgr.reset()
	t.Cleanup(userStateMgr.reset)
	svc := &service.ShopService{}
	order, err := svc.CreateOrder(8802, plan, []int{1})
	if err != nil {
		t.Fatalf("create order: %v", err)
	}

	tb, calls := newScreenTgbot(t, false)
	actor := chatUser{chatID: 778, userID: 8802}
	tb.askWalletAmount(actor)
	if state, ok := userStateMgr.get(actor); ok {
		t.Fatalf("wallet wizard state = %q, want none while the order awaits its receipt", state)
	}
	if joined := joinedCalls(calls()); !strings.Contains(joined, "⏳ You already have a pending order. Wait for the admin to confirm it.") {
		t.Fatalf("starting the wallet wizard did not name the awaiting order:\n%s", joined)
	}

	tb, calls = newScreenTgbot(t, false)
	tb.shopWalletPreset(778, 8802, 50_000, "cb-preset")
	if joined := joinedCalls(calls()); !strings.Contains(joined, "⏳ You already have a pending order. Wait for the admin to confirm it.") {
		t.Fatalf("the quick amount did not name the awaiting order:\n%s", joined)
	}
	if topup, err := svc.OpenTopup(8802); err == nil && topup != nil {
		t.Fatalf("quick amount opened top-up %#v beside the awaiting order", topup)
	}
	orders, err := svc.OrdersOfUser(8802, 10)
	if err != nil {
		t.Fatalf("orders: %v", err)
	}
	if len(orders) != 1 || orders[0].Id != order.Id || orders[0].Status != model.ShopOrderAwaitingReceipt {
		t.Fatalf("orders = %#v, want only the untouched awaiting order %d", orders, order.Id)
	}
}

// A stale amount wizard left before the fix must still be cleared when the
// buyer types an amount while an order awaits its receipt.
func TestStaleWalletAmountStateIsDroppedWhenOrderAwaitsReceipt(t *testing.T) {
	localizeWithRealBundle(t)
	plan := seedWalletShop(t)
	userStateMgr.reset()
	t.Cleanup(userStateMgr.reset)
	svc := &service.ShopService{}
	order, err := svc.CreateOrder(8803, plan, []int{1})
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	actor := chatUser{chatID: 778, userID: 8803}
	userStateMgr.set(actor, shopStateWalletAmount)

	tb, calls := newScreenTgbot(t, false)
	tb.saveWalletAmount(walletTextMessage("60,000", actor), actor)
	if state, ok := userStateMgr.get(actor); ok {
		t.Fatalf("wallet wizard state = %q after a blocked amount, want none", state)
	}
	if joined := joinedCalls(calls()); !strings.Contains(joined, "⏳ You already have a pending order. Wait for the admin to confirm it.") {
		t.Fatalf("blocked amount did not name the awaiting order:\n%s", joined)
	}
	if topup, err := svc.OpenTopup(8803); err == nil && topup != nil {
		t.Fatalf("typed amount opened top-up %#v beside the awaiting order", topup)
	}
	updated, err := svc.GetOrder(order.Id)
	if err != nil {
		t.Fatalf("read order: %v", err)
	}
	if updated.Status != model.ShopOrderAwaitingReceipt {
		t.Fatalf("order status = %q, want %q", updated.Status, model.ShopOrderAwaitingReceipt)
	}
}

// A repeated receipt upload cannot overwrite the stored photo or send a second
// admin notice for the same request.
func TestRepeatedReceiptUploadsDoNotOverwriteOrRenotify(t *testing.T) {
	localizeWithRealBundle(t)

	t.Run("order", func(t *testing.T) {
		plan := seedWalletShop(t)
		setTestAdmins(t, 9999)
		svc := &service.ShopService{}
		order, err := svc.CreateOrder(8810, plan, []int{1})
		if err != nil {
			t.Fatalf("create order: %v", err)
		}
		tb, calls := newScreenTgbot(t, false)
		actor := chatUser{chatID: 779, userID: 8810}

		if !tb.handleShopReceipt(conflictPhotoMessage(actor, "order-receipt-1"), actor) {
			t.Fatal("first order receipt was not attached")
		}
		if got := adminReceiptNotices(calls(), "New shop order"); got != 1 {
			t.Fatalf("admin order notices after first receipt = %d, want 1", got)
		}
		if tb.handleShopReceipt(conflictPhotoMessage(actor, "order-receipt-2"), actor) {
			t.Fatal("second order receipt was accepted for a pending order")
		}
		updated, err := svc.GetOrder(order.Id)
		if err != nil {
			t.Fatalf("read order: %v", err)
		}
		if updated.Status != model.ShopOrderPending || updated.ReceiptFileID != "order-receipt-1" {
			t.Fatalf("order after second receipt = %#v, want pending with order-receipt-1", updated)
		}
		if got := adminReceiptNotices(calls(), "New shop order"); got != 1 {
			t.Fatalf("admin order notices after repeated receipt = %d, want 1", got)
		}
	})

	t.Run("topup", func(t *testing.T) {
		seedWalletShop(t)
		setTestAdmins(t, 9999)
		svc := &service.ShopService{}
		topup, err := svc.CreateTopup(8811, 50_000)
		if err != nil {
			t.Fatalf("create top-up: %v", err)
		}
		tb, calls := newScreenTgbot(t, false)
		actor := chatUser{chatID: 779, userID: 8811}

		if !tb.handleWalletReceipt(conflictPhotoMessage(actor, "topup-receipt-1"), actor) {
			t.Fatal("first top-up receipt was not attached")
		}
		if got := adminReceiptNotices(calls(), "Top-up request"); got != 1 {
			t.Fatalf("admin top-up notices after first receipt = %d, want 1", got)
		}
		if tb.handleWalletReceipt(conflictPhotoMessage(actor, "topup-receipt-2"), actor) {
			t.Fatal("second top-up receipt was accepted for a pending top-up")
		}
		updated, err := svc.GetTopup(topup.Id)
		if err != nil {
			t.Fatalf("read top-up: %v", err)
		}
		if updated.Status != model.ShopOrderPending || updated.ReceiptFileID != "topup-receipt-1" {
			t.Fatalf("top-up after second receipt = %#v, want pending with topup-receipt-1", updated)
		}
		if got := adminReceiptNotices(calls(), "Top-up request"); got != 1 {
			t.Fatalf("admin top-up notices after repeated receipt = %d, want 1", got)
		}
	})
}

// A pending top-up no longer waits for a photo, so the next receipt must reach
// the awaiting order and leave the top-up unchanged.
func TestReceiptRoutesToOrderWhenTopupIsAlreadyPending(t *testing.T) {
	localizeWithRealBundle(t)
	plan := seedWalletShop(t)
	setTestAdmins(t, 9999)
	svc := &service.ShopService{}
	topup, err := svc.CreateTopup(8812, 50_000)
	if err != nil {
		t.Fatalf("create top-up: %v", err)
	}
	if _, err := svc.AttachTopupReceipt(topup.Id, "topup-photo"); err != nil {
		t.Fatalf("attach top-up receipt: %v", err)
	}
	order, err := svc.CreateOrder(8812, plan, []int{1})
	if err != nil {
		t.Fatalf("create order beside pending top-up: %v", err)
	}

	tb, _ := newScreenTgbot(t, false)
	actor := chatUser{chatID: 779, userID: 8812}
	message := conflictPhotoMessage(actor, "order-photo")
	if tb.handleWalletReceipt(message, actor) {
		t.Fatal("pending top-up claimed the order's receipt")
	}
	if !tb.handleShopReceipt(message, actor) {
		t.Fatal("the order receipt was not attached while the top-up was pending")
	}
	updatedOrder, err := svc.GetOrder(order.Id)
	if err != nil {
		t.Fatalf("read order: %v", err)
	}
	if updatedOrder.Status != model.ShopOrderPending || updatedOrder.ReceiptFileID != "order-photo" {
		t.Fatalf("order after receipt = %#v, want pending with order-photo", updatedOrder)
	}
	updatedTopup, err := svc.GetTopup(topup.Id)
	if err != nil {
		t.Fatalf("read top-up: %v", err)
	}
	if updatedTopup.Status != model.ShopOrderPending || updatedTopup.ReceiptFileID != "topup-photo" {
		t.Fatalf("top-up after order receipt = %#v, want pending with topup-photo", updatedTopup)
	}
}

// The pay-as-you-go and renewal callbacks map an awaiting top-up to the open
// top-up notice instead of the generic operation error.
func TestReceiptOrderCallbacksNameTheAwaitingTopup(t *testing.T) {
	localizeWithRealBundle(t)

	t.Run("payg", func(t *testing.T) {
		seedPaygBotShop(t)
		resetPaygPick(t, 8820)
		shopDiscountCodeClear(8820)
		t.Cleanup(func() { shopDiscountCodeClear(8820) })
		paygPickSet(8820, 10, 30)
		svc := &service.ShopService{}
		if _, err := svc.CreateTopup(8820, 50_000); err != nil {
			t.Fatalf("create top-up: %v", err)
		}
		tb, calls := newScreenTgbot(t, false)
		tb.paygBuy(777, 8820, "cb-payg")
		if got := callbackAnswerText(calls()); got != "You already have an open top-up. Finish or cancel it first." {
			t.Fatalf("payg buy answer = %q, want the open top-up notice", got)
		}
		if orders, err := svc.OrdersOfUser(8820, 10); err != nil || len(orders) != 0 {
			t.Fatalf("payg orders = %#v, %v; want none", orders, err)
		}
	})

	t.Run("renewal", func(t *testing.T) {
		_, delivered := seedRenewBot(t)
		svc := &service.ShopService{}
		if _, err := svc.CreateTopup(4242, 50_000); err != nil {
			t.Fatalf("create top-up: %v", err)
		}
		tb, calls := newScreenTgbot(t, false)
		tb.shopRenewByReceipt(777, 4242, delivered.Id, "cb-renew")
		if got := callbackAnswerText(calls()); got != "You already have an open top-up. Finish or cancel it first." {
			t.Fatalf("renewal answer = %q, want the open top-up notice", got)
		}
		orders, err := svc.OrdersOfUser(4242, 10)
		if err != nil {
			t.Fatalf("orders: %v", err)
		}
		if len(orders) != 1 || orders[0].Id != delivered.Id {
			t.Fatalf("orders = %#v, want only the delivered order %d", orders, delivered.Id)
		}
	})
}

// Canceling an awaiting top-up frees the buyer to order, while a pending top-up
// cannot be canceled from the stale button.
func TestWalletCancelCallbackKeepsOnlyAwaitingTopupsCancelable(t *testing.T) {
	localizeWithRealBundle(t)

	t.Run("awaiting top-up cancels and frees an order", func(t *testing.T) {
		plan := seedWalletShop(t)
		svc := &service.ShopService{}
		topup, err := svc.CreateTopup(8830, 50_000)
		if err != nil {
			t.Fatalf("create top-up: %v", err)
		}
		tb, calls := newScreenTgbot(t, false)
		tb.cancelWalletTopup(778, 8830, "cb-cancel-awaiting")
		if got := callbackAnswerText(calls()); got != "The top-up request was canceled." {
			t.Fatalf("cancel answer = %q, want the canceled notice", got)
		}
		updated, err := svc.GetTopup(topup.Id)
		if err != nil {
			t.Fatalf("read top-up: %v", err)
		}
		if updated.Status != model.ShopOrderRejected {
			t.Fatalf("top-up status after cancel = %q, want %q", updated.Status, model.ShopOrderRejected)
		}
		if _, err := svc.CreateOrder(8830, plan, []int{1}); err != nil {
			t.Fatalf("order after canceling the top-up: %v", err)
		}
	})

	t.Run("pending top-up refuses cancel", func(t *testing.T) {
		seedWalletShop(t)
		svc := &service.ShopService{}
		topup, err := svc.CreateTopup(8831, 50_000)
		if err != nil {
			t.Fatalf("create top-up: %v", err)
		}
		if _, err := svc.AttachTopupReceipt(topup.Id, "topup-photo"); err != nil {
			t.Fatalf("attach top-up receipt: %v", err)
		}
		tb, calls := newScreenTgbot(t, false)
		tb.cancelWalletTopup(778, 8831, "cb-cancel-pending")
		if got := callbackAnswerText(calls()); got != "❗ Error in operation." {
			t.Fatalf("pending cancel answer = %q, want the operation error", got)
		}
		updated, err := svc.GetTopup(topup.Id)
		if err != nil {
			t.Fatalf("read top-up: %v", err)
		}
		if updated.Status != model.ShopOrderPending || updated.ReceiptFileID != "topup-photo" {
			t.Fatalf("top-up after refused cancel = %#v, want pending with its receipt", updated)
		}
	})
}
