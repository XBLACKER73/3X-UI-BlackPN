package tgbot

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/util/common"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// seedRenewBot leaves the wallet shop with renewal on and one delivered order for
// buyer 4242, which is what every renewal screen test acts on.
func seedRenewBot(t *testing.T) (service.ShopPlan, model.ShopOrder) {
	t.Helper()
	plan := seedWalletShop(t)
	svc := &service.ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.RenewEnable = true
	settings.RenewMode = service.ShopRenewAdd
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("save renewal settings: %v", err)
	}
	order := model.ShopOrder{
		TgUserID: 4242, PlanId: plan.Id, PlanTitle: plan.Title(), TrafficGB: plan.TrafficGB,
		Days: plan.Days, Price: plan.Price, Status: model.ShopOrderApproved, Email: "tg4242-old",
	}
	if err := database.GetDB().Create(&order).Error; err != nil {
		t.Fatalf("seed the delivered order: %v", err)
	}
	return plan, order
}

// The history offers the renewal only while the shop sells it, and it names the
// order so a buyer with two configs renews the right one.
func TestShopHistoryOffersRenewalOnlyWhenEnabled(t *testing.T) {
	localizeWithRealBundle(t)
	_, order := seedRenewBot(t)

	tb, calls := newScreenTgbot(t, false)
	tb.screenMyOrders(777, 4242)
	all := joinedCalls(calls())
	if !strings.Contains(all, shopCallbackRenew+" "+strconv.Itoa(order.Id)) {
		t.Fatalf("the delivered order has no renewal button:\n%s", all)
	}

	svc := &service.ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.RenewEnable = false
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("turn renewal off: %v", err)
	}
	tb, calls = newScreenTgbot(t, false)
	tb.screenMyOrders(777, 4242)
	if all := joinedCalls(calls()); strings.Contains(all, shopCallbackRenew+" ") {
		t.Fatalf("a closed renewal still shows its button:\n%s", all)
	}
}

// The history also answers the buyer's real question: how much is left and when
// the config ends.
func TestShopHistoryShowsTheConfigStatus(t *testing.T) {
	localizeWithRealBundle(t)
	_, order := seedRenewBot(t)
	expiry := time.Date(2031, 3, 14, 0, 0, 0, 0, time.UTC).UnixMilli()
	record := &model.ClientRecord{
		Email: order.Email, TotalGB: 10 * 1024 * 1024 * 1024, ExpiryTime: expiry, Enable: true,
		TgID: order.TgUserID,
	}
	if err := database.GetDB().Create(record).Error; err != nil {
		t.Fatalf("seed the delivered client: %v", err)
	}

	tb, calls := newScreenTgbot(t, false)
	tb.screenMyOrders(777, 4242)
	all := joinedCalls(calls())
	if want := common.JalaliDate(time.UnixMilli(expiry).In(time.Local)); !strings.Contains(all, want) {
		t.Fatalf("the history does not show the expiry %q:\n%s", want, all)
	}
	if !strings.Contains(all, "GB") {
		t.Fatalf("the history does not show the traffic left:\n%s", all)
	}
}

// The confirm screen quotes today's plan price and keeps both payment paths, so a
// renewal is paid exactly like a first purchase.
func TestShopRenewConfirmQuotesAndOffersPayment(t *testing.T) {
	localizeWithRealBundle(t)
	plan, order := seedRenewBot(t)
	// Give the buyer enough balance that the wallet row is offered too.
	if err := (&service.ShopService{}).CreditWallet(4242, plan.Price+1_000, model.ShopWalletTopup, 0); err != nil {
		t.Fatalf("credit the wallet: %v", err)
	}

	tb, calls := newScreenTgbot(t, false)
	tb.screenShopRenewConfirm(777, 4242, order.Id, "cb-1")
	all := joinedCalls(calls())
	if !strings.Contains(all, "renewal of order #"+strconv.Itoa(order.Id)) {
		t.Fatalf("the renewal screen does not name the order:\n%s", all)
	}
	if !strings.Contains(all, shopCallbackRenewPay+" "+strconv.Itoa(order.Id)) {
		t.Fatalf("the renewal screen has no receipt button:\n%s", all)
	}
	if !strings.Contains(all, shopCallbackRenewWallet+" "+strconv.Itoa(order.Id)) {
		t.Fatalf("a funded buyer is not offered the wallet:\n%s", all)
	}
}

// Somebody else's order reads as missing, and the renewal button belongs to the
// buyer, so the gate must let the tap through.
func TestShopRenewRefusesAForeignOrder(t *testing.T) {
	localizeWithRealBundle(t)
	_, order := seedRenewBot(t)

	tb, calls := newScreenTgbot(t, false)
	tb.screenShopRenewConfirm(777, 9999, order.Id, "cb-1")
	if all := joinedCalls(calls()); !strings.Contains(all, "This order was not found.") {
		t.Fatalf("another buyer's order was quoted:\n%s", all)
	}
}

func TestShopRenewCallbacksAreGatedByRole(t *testing.T) {
	for _, data := range []string{
		shopCallbackRenew + " 3",
		shopCallbackRenewPay + " 3",
		shopCallbackRenewWallet + " 3",
	} {
		if !isClientSelfCallback(data) {
			t.Errorf("%q is a buyer's own button but the gate refuses it", data)
		}
		if !strangerCallbackAllowed(data) {
			t.Errorf("%q is a store button but a stranger is refused", data)
		}
	}
}
