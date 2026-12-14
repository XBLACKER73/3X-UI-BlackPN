package tgbot

import (
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// openSaleBotShop opens the shop with a sale window over the wallet plan.
func openSaleBotShop(t *testing.T, percent int, startsAt, endsAt int64) service.ShopPlan {
	t.Helper()
	plan := seedWalletShop(t)
	svc := &service.ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.SaleEnable = percent > 0
	settings.SalePercent = percent
	settings.SaleStartsAt = startsAt
	settings.SaleEndsAt = endsAt
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("save the sale settings: %v", err)
	}
	return plan
}

// While the sale runs the plan list opens with it, so a buyer sees the offer
// before choosing; switching it off removes the banner.
func TestShopSaleBannerAppearsWhileLive(t *testing.T) {
	localizeWithRealBundle(t)
	openSaleBotShop(t, 20, 0, 0)

	tb, calls := newScreenTgbot(t, false)
	tb.screenShop(778)
	all := joinedCalls(calls())
	if !strings.Contains(all, "Sale:") || !strings.Contains(all, "20%") {
		t.Fatalf("the plan list does not announce the sale:\n%s", all)
	}

	svc := &service.ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.SaleEnable = false
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("switch the sale off: %v", err)
	}
	tb, calls = newScreenTgbot(t, false)
	tb.screenShop(778)
	if all := joinedCalls(calls()); strings.Contains(all, "Sale:") {
		t.Fatalf("a switched-off sale still shows a banner:\n%s", all)
	}
}

// The confirm card names the sale, shows the plan price, the saving and the
// reduced price before the buyer pays.
func TestShopConfirmShowsTheSaleLine(t *testing.T) {
	localizeWithRealBundle(t)
	plan := openSaleBotShop(t, 20, 0, 0)
	shopDiscountCodeClear(4242)
	t.Cleanup(func() { shopDiscountCodeClear(4242) })

	tb, calls := newScreenTgbot(t, false)
	tb.screenShopConfirm(777, 4242, plan.Id)
	all := joinedCalls(calls())
	if !strings.Contains(all, "Sale 20%") {
		t.Fatalf("the confirm card does not name the sale:\n%s", all)
	}
	if !strings.Contains(all, "24,000") || !strings.Contains(all, "96,000") {
		t.Fatalf("the sale saving or the reduced price is missing:\n%s", all)
	}
	if !strings.Contains(all, "120,000") {
		t.Fatalf("the plan price is not shown before the sale:\n%s", all)
	}
}

// A sale whose window has closed changes nothing: the full price is quoted and
// no sale line is drawn.
func TestShopConfirmHidesAnExpiredSale(t *testing.T) {
	localizeWithRealBundle(t)
	past := time.Now().Add(-time.Hour).UnixMilli()
	plan := openSaleBotShop(t, 20, 0, past)
	shopDiscountCodeClear(4243)
	t.Cleanup(func() { shopDiscountCodeClear(4243) })

	tb, calls := newScreenTgbot(t, false)
	tb.screenShopConfirm(777, 4243, plan.Id)
	all := joinedCalls(calls())
	if strings.Contains(all, "Sale 20%") {
		t.Fatalf("an expired sale still shows its line:\n%s", all)
	}
	if !strings.Contains(all, "120,000") {
		t.Fatalf("the full price is missing after the sale expired:\n%s", all)
	}
}
