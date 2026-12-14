package tgbot

import (
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// A buyer who already bought something is told plainly that the welcome code is
// not for them, and the code is not remembered for the next checkout.
func TestShopFirstOrderCouponRefusedToAReturningBuyer(t *testing.T) {
	localizeWithRealBundle(t)
	plan := seedWalletShop(t)
	svc := &service.ShopService{}
	if _, err := svc.SaveDiscount(model.ShopDiscount{
		Code: "HELLO", Kind: model.ShopDiscountPercent, Value: 30, Enable: true,
		PerUserMax: 1, FirstOrder: true,
	}); err != nil {
		t.Fatalf("save coupon: %v", err)
	}
	if err := database.GetDB().Create(&model.ShopOrder{
		TgUserID: 4242, PlanId: plan.Id, Status: model.ShopOrderApproved, Email: "tg4242-old",
	}).Error; err != nil {
		t.Fatalf("seed a purchase: %v", err)
	}
	shopDiscountCodeClear(4242)
	t.Cleanup(func() { shopDiscountCodeClear(4242) })

	tb, calls := newScreenTgbot(t, false)
	actor := chatUser{userID: 4242, chatID: 777}
	tb.saveShopDiscountCode(walletTextMessage("hello", actor), actor, plan.Id)

	if got := shopDiscountCodeOf(4242); got != "" {
		t.Fatalf("stored code = %q; a refused code must not be remembered", got)
	}
	if all := joinedCalls(calls()); !strings.Contains(all, "first purchase") {
		t.Fatalf("the refusal does not name the reason:\n%s", all)
	}

	// A new buyer still gets the welcome price.
	shopDiscountCodeClear(4343)
	t.Cleanup(func() { shopDiscountCodeClear(4343) })
	tb.saveShopDiscountCode(walletTextMessage("hello", chatUser{userID: 4343, chatID: 778}), chatUser{userID: 4343, chatID: 778}, plan.Id)
	if got := shopDiscountCodeOf(4343); got != "HELLO" {
		t.Fatalf("new buyer stored code = %q; want HELLO", got)
	}
}
