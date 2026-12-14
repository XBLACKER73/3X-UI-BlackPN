package tgbot

import (
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// saveRejectReasons stores the canned notes on the wallet shop.
func saveRejectReasons(t *testing.T, reasons []string) service.ShopPlan {
	t.Helper()
	plan := seedWalletShop(t)
	svc := &service.ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.RejectReasons = reasons
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	return plan
}

// pendingBotOrder places an order and attaches a receipt, so it waits for an
// admin like a paid order does.
func pendingBotOrder(t *testing.T, svc *service.ShopService, tgUserID int64, plan service.ShopPlan) *model.ShopOrder {
	t.Helper()
	order, err := svc.CreateOrder(tgUserID, plan, []int{1})
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	pending, err := svc.AttachReceipt(order.Id, "receipt-file")
	if err != nil {
		t.Fatalf("attach receipt: %v", err)
	}
	return pending
}

// A rejection with saved notes asks the admin which one, and the chosen note
// reaches the buyer in the same message that tells them the order is refused.
func TestRejectReasonsReachTheBuyer(t *testing.T) {
	localizeWithRealBundle(t)
	plan := saveRejectReasons(t, []string{"Card name mismatch", "Receipt unreadable"})
	sendAsRunning(t)
	svc := &service.ShopService{}
	order := pendingBotOrder(t, svc, 9911, plan)

	tb, calls := newScreenTgbot(t, false)
	tb.screenShopRejectReasons(555, order.Id, "cb-reject")
	picker := joinedCalls(calls())
	if !strings.Contains(picker, shopCallbackRejectReason) {
		t.Fatalf("the picker carries no reason callback:\n%s", picker)
	}
	for _, reason := range []string{"Card name mismatch", "Receipt unreadable"} {
		if !strings.Contains(picker, reason) {
			t.Fatalf("the picker is missing %q:\n%s", reason, picker)
		}
	}
	if !strings.Contains(picker, cbShopOrders) {
		t.Fatalf("the picker has no way back to the orders:\n%s", picker)
	}

	tb, calls = newScreenTgbot(t, false)
	tb.rejectShopOrderByPreset(555, order.Id, 1, "cb-pick")
	joined := joinedCalls(calls())
	if !strings.Contains(joined, "Receipt unreadable") {
		t.Fatalf("the buyer message carries no reason:\n%s", joined)
	}
	if !strings.Contains(joined, "rejected") {
		t.Fatalf("the buyer message is not a refusal:\n%s", joined)
	}

	stored, err := svc.GetOrder(order.Id)
	if err != nil {
		t.Fatalf("get order: %v", err)
	}
	if stored.Status != model.ShopOrderRejected {
		t.Fatalf("status = %q; want rejected", stored.Status)
	}
	if stored.RejectReason != "Receipt unreadable" {
		t.Fatalf("reason = %q; want the picked note", stored.RejectReason)
	}
}

// An index past the saved list is refused: a stale button cannot invent a note.
func TestRejectPresetIndexIsChecked(t *testing.T) {
	localizeWithRealBundle(t)
	plan := saveRejectReasons(t, []string{"Card name mismatch"})
	sendAsRunning(t)
	svc := &service.ShopService{}
	order := pendingBotOrder(t, svc, 9912, plan)

	tb, calls := newScreenTgbot(t, false)
	tb.rejectShopOrderByPreset(556, order.Id, 3, "cb-stale")
	if joined := joinedCalls(calls()); strings.Contains(joined, "rejected") {
		t.Fatalf("a stale index refused the order:\n%s", joined)
	}
	stored, err := svc.GetOrder(order.Id)
	if err != nil {
		t.Fatalf("get order: %v", err)
	}
	if stored.Status != model.ShopOrderPending {
		t.Fatalf("status = %q; want the order untouched", stored.Status)
	}
}

// A shop with no saved notes refuses straight away, and the buyer hears the
// plain cancellation with no empty reason line.
func TestRejectWithoutSavedReasonsIsImmediate(t *testing.T) {
	localizeWithRealBundle(t)
	plan := saveRejectReasons(t, nil)
	sendAsRunning(t)
	svc := &service.ShopService{}
	order := pendingBotOrder(t, svc, 9913, plan)

	tb, calls := newScreenTgbot(t, false)
	tb.screenShopRejectReasons(557, order.Id, "cb-reject")
	joined := joinedCalls(calls())
	if !strings.Contains(joined, "rejected") {
		t.Fatalf("the buyer was not told about the refusal:\n%s", joined)
	}
	if strings.Contains(joined, "💬") {
		t.Fatalf("a reason line appeared with no reason set:\n%s", joined)
	}
	stored, err := svc.GetOrder(order.Id)
	if err != nil {
		t.Fatalf("get order: %v", err)
	}
	if stored.Status != model.ShopOrderRejected || stored.RejectReason != "" {
		t.Fatalf("order = %+v; want a rejected order with no reason", stored)
	}
}
