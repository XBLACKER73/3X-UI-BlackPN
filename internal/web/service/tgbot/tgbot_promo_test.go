package tgbot

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// joinedCalls flattens the texts and keyboards of one screen render, so a test
// can look for both the body and the button payloads.
func joinedCalls(calls []apiCall) string {
	var out strings.Builder
	for _, call := range calls {
		out.WriteString(call.text())
		out.WriteString("\n")
		if markup, err := json.Marshal(call.Payload["reply_markup"]); err == nil {
			out.WriteString(string(markup))
			out.WriteString("\n")
		}
	}
	return out.String()
}

// A stored coupon must show its price and its remove button on the confirm
// screen, and the wallet row must follow the discounted price.
func TestShopConfirmShowsTheDiscount(t *testing.T) {
	localizeWithRealBundle(t)
	plan := seedWalletShop(t)
	svc := &service.ShopService{}
	if _, err := svc.SaveDiscount(model.ShopDiscount{
		Code: "OFF20", Kind: model.ShopDiscountPercent, Value: 20, Enable: true, PerUserMax: 1,
	}); err != nil {
		t.Fatalf("save discount: %v", err)
	}
	shopDiscountCodeClear(4242)
	t.Cleanup(func() { shopDiscountCodeClear(4242) })
	shopDiscountCodeSet(4242, "OFF20")

	tb, calls := newScreenTgbot(t, false)
	tb.screenShopConfirm(777, 4242, plan.Id)

	all := joinedCalls(calls())
	if !strings.Contains(all, "96,000") {
		t.Fatalf("the confirm screen does not show the discounted price:\n%s", all)
	}
	if !strings.Contains(all, "OFF20") {
		t.Fatalf("the confirm screen does not name the code:\n%s", all)
	}
	if !strings.Contains(all, cbShopDiscount) || !strings.Contains(all, shopCallbackDiscountClear) {
		t.Fatalf("the confirm screen has no coupon buttons:\n%s", all)
	}
}

// The typed code is validated and remembered; "-" drops it.
func TestShopSaveDiscountCodeRemembersAndClears(t *testing.T) {
	localizeWithRealBundle(t)
	plan := seedWalletShop(t)
	svc := &service.ShopService{}
	if _, err := svc.SaveDiscount(model.ShopDiscount{
		Code: "OFF20", Kind: model.ShopDiscountPercent, Value: 20, Enable: true, PerUserMax: 1,
	}); err != nil {
		t.Fatalf("save discount: %v", err)
	}
	shopDiscountCodeClear(4242)
	t.Cleanup(func() { shopDiscountCodeClear(4242) })

	tb, calls := newScreenTgbot(t, false)
	actor := chatUser{userID: 4242, chatID: 777}
	tb.saveShopDiscountCode(walletTextMessage("off20", actor), actor, plan.Id)
	if got := shopDiscountCodeOf(4242); got != "OFF20" {
		t.Fatalf("stored code = %q, want OFF20", got)
	}
	if all := joinedCalls(calls()); !strings.Contains(all, "96,000") {
		t.Fatalf("the screen after applying does not show the new price:\n%s", all)
	}

	if _, err := svc.SaveDiscount(model.ShopDiscount{
		Code: "FIX", Kind: model.ShopDiscountAmount, Value: 30_000, Enable: true, PerUserMax: 1,
	}); err != nil {
		t.Fatalf("save amount discount: %v", err)
	}
	tb.saveShopDiscountCode(walletTextMessage("FIX", actor), actor, plan.Id)
	if got := shopDiscountCodeOf(4242); got != "FIX" {
		t.Fatalf("stored code = %q, want FIX", got)
	}
	tb.saveShopDiscountCode(walletTextMessage("-", actor), actor, plan.Id)
	if got := shopDiscountCodeOf(4242); got != "" {
		t.Fatalf("stored code after clear = %q, want empty", got)
	}
}

// Placing the order keeps the discount in the row and spends one use.
func TestShopBuyAppliesTheStoredDiscount(t *testing.T) {
	localizeWithRealBundle(t)
	plan := seedWalletShop(t)
	svc := &service.ShopService{}
	coupon, err := svc.SaveDiscount(model.ShopDiscount{
		Code: "OFF20", Kind: model.ShopDiscountPercent, Value: 20, Enable: true, PerUserMax: 1,
	})
	if err != nil {
		t.Fatalf("save discount: %v", err)
	}
	shopDiscountCodeClear(4242)
	shopDiscountCodeSet(4242, "OFF20")
	t.Cleanup(func() { shopDiscountCodeClear(4242) })

	tb, _ := newScreenTgbot(t, false)
	tb.shopBuy(777, 4242, plan.Id, "cb-1")

	order, err := svc.OpenOrder(4242)
	if err != nil || order == nil {
		t.Fatalf("order = %#v, %v; want one", order, err)
	}
	if order.Price != 96_000 || order.OriginalPrice != 120_000 || order.DiscountCode != "OFF20" {
		t.Fatalf("order = %#v, want 96000 from 120000 with OFF20", order)
	}
	stored, err := svc.GetDiscount(coupon.Id)
	if err != nil || stored.Used != 1 {
		t.Fatalf("used = %d, %v; want 1", stored.Used, err)
	}
	if shopDiscountCodeOf(4242) != "" {
		t.Fatal("the stored code must be cleared once the order is placed")
	}
}

// A limited plan's button carries the copies left, and an unlimited one does not.
func TestShopPlanButtonsShowTheRemainingStock(t *testing.T) {
	localizeWithRealBundle(t)
	plan := seedWalletShop(t)
	svc := &service.ShopService{}
	if _, err := svc.UpdatePlan(plan.Id, service.ShopPlan{
		TrafficGB: plan.TrafficGB, Days: plan.Days, Price: plan.Price, Stock: 5,
	}); err != nil {
		t.Fatalf("update plan: %v", err)
	}

	tb, calls := newScreenTgbot(t, false)
	tb.screenShop(777)
	if all := joinedCalls(calls()); !strings.Contains(all, "5 left") {
		t.Fatalf("the plan list does not show the remaining stock:\n%s", all)
	}
}

// The coupon buttons are a buyer's own, while the coupon admin screens are not.
func TestShopPromoCallbacksAreGatedByRole(t *testing.T) {
	for _, data := range []string{cbShopDiscount + " plan-1", shopCallbackDiscountClear + " plan-1"} {
		if !isClientSelfCallback(data) {
			t.Errorf("%q is a buyer's own button but the gate refuses it", data)
		}
		if !strangerCallbackAllowed(data) {
			t.Errorf("%q is a buyer's own button but a stranger is refused", data)
		}
	}
	for _, data := range []string{
		shopCallbackDiscountToggle + " 1",
		shopCallbackDiscountDelete + " 1",
		shopCallbackBlockRemove + " 8494425182",
	} {
		if isClientSelfCallback(data) {
			t.Errorf("%q is admin-only but the buyer gate lets it through", data)
		}
		if strangerCallbackAllowed(data) {
			t.Errorf("%q is admin-only but a stranger may reach it", data)
		}
	}
	if action, id, ok := splitShopPromoCallback(shopCallbackDiscountEdit + " 3"); !ok || action != shopCallbackDiscountEdit || id != 3 {
		t.Fatalf("split = %q, %d, %v; want the edit of 3", action, id, ok)
	}
	if _, _, ok := splitShopPromoCallback(shopCallbackDiscountEdit + " abc"); ok {
		t.Fatal("a non-numeric coupon id must be refused")
	}
}

func TestParseShopDiscountInput(t *testing.T) {
	discount, ok := parseShopDiscountInput("OFF20 | percent | 20 | 100 | 2 | 50000 | 7")
	if !ok {
		t.Fatal("a full coupon line was refused")
	}
	if discount.Code != "OFF20" || discount.Kind != model.ShopDiscountPercent || discount.Value != 20 ||
		discount.MaxUses != 100 || discount.PerUserMax != 2 || discount.MinPrice != 50_000 ||
		discount.ExpiresAt == 0 {
		t.Fatalf("parsed = %#v", discount)
	}
	if _, ok := parseShopDiscountInput("OFF20 | weird | 20"); ok {
		t.Fatal("an unknown kind must be refused")
	}
	if _, ok := parseShopDiscountInput("OFF20 | percent"); ok {
		t.Fatal("two fields must be refused")
	}
}
