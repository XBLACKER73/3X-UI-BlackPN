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

	"github.com/mymmrac/telego"
)

// seedPaygBotShop opens a shop that sells pay-as-you-go only: base 10,000,
// 5,000 per GB and 2,000 per day, 1..50 GB and 1..60 days, with two presets.
func seedPaygBotShop(t *testing.T) *service.ShopConfig {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &service.ShopService{}
	if err := svc.SaveSettings(service.ShopSettings{
		Enable:          true,
		CardNumber:      "1234-5678",
		CardHolder:      "Store",
		InboundIds:      []int{1},
		WalletEnable:    true,
		MinTopup:        50_000,
		PaygEnable:      true,
		PaygBasePrice:   10_000,
		PaygPricePerGB:  5_000,
		PaygPricePerDay: 2_000,
		PaygMinGB:       1,
		PaygMaxGB:       50,
		PaygGBStep:      1,
		PaygMinDays:     1,
		PaygMaxDays:     60,
		PaygDayStep:     1,
		PaygPresets:     []service.ShopPaygPreset{{GB: 10, Days: 30}, {GB: 5, Days: 7}},
		PaygNote:        "Flexible plan",
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	return cfg
}

// resetPaygPick keeps one test's draft selection from leaking into the next.
func resetPaygPick(t *testing.T, userID int64) {
	t.Helper()
	clear := func() {
		paygPicks.Lock()
		delete(paygPicks.picks, userID)
		paygPicks.Unlock()
	}
	clear()
	t.Cleanup(clear)
}

// A shop that only sells pay-as-you-go is open and reachable, and its entry
// button sits on the shop screen; turning the service off closes the whole shop.
func TestPaygOnlyShopIsOpenAndListed(t *testing.T) {
	localizeWithRealBundle(t)
	seedPaygBotShop(t)
	tb, calls := newScreenTgbot(t, false)

	if !tb.shopEnabled() {
		t.Fatal("a pay-as-you-go-only shop is not reachable from the menu")
	}
	tb.screenShop(777)
	all := joinedCalls(calls())
	if !strings.Contains(all, cbPayg) {
		t.Fatalf("the shop screen has no pay-as-you-go entry:\n%s", all)
	}
	if strings.Contains(all, "sold out") {
		t.Fatalf("a pay-as-you-go-only shop claims to be sold out:\n%s", all)
	}

	svc := &service.ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.PaygEnable = false
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("turn pay-as-you-go off: %v", err)
	}
	if tb.shopEnabled() {
		t.Fatal("the shop stayed open with no plans and pay-as-you-go off")
	}
	tb, calls = newScreenTgbot(t, false)
	tb.screenShop(777)
	if joined := joinedCalls(calls()); !strings.Contains(joined, "not available") {
		t.Fatalf("a closed shop did not say it is unavailable:\n%s", joined)
	}
}

// The entry screen quotes the owner's rates, lists each preset with its price
// and offers the custom builder.
func TestPaygScreenQuotesTheRatesAndPresets(t *testing.T) {
	localizeWithRealBundle(t)
	seedPaygBotShop(t)
	tb, calls := newScreenTgbot(t, false)

	tb.screenPayg(777, 4242)
	all := joinedCalls(calls())
	if !strings.Contains(all, "120,000") {
		t.Fatalf("the preset price is missing:\n%s", all)
	}
	if !strings.Contains(all, "10 GB · 30 days") {
		t.Fatalf("the first preset label is missing:\n%s", all)
	}
	if !strings.Contains(all, cbPaygPreset+"0") || !strings.Contains(all, cbPaygBuilder) {
		t.Fatalf("the preset and builder buttons are missing:\n%s", all)
	}
	if !strings.Contains(all, "Flexible plan") {
		t.Fatalf("the owner's note is missing:\n%s", all)
	}

	// Switched off, the screen says so instead of quoting a dead service.
	svc := &service.ShopService{}
	cfg, _ := svc.GetConfig()
	settings := cfg.ShopSettings
	settings.PaygEnable = false
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("turn pay-as-you-go off: %v", err)
	}
	tb, calls = newScreenTgbot(t, false)
	tb.screenPayg(777, 4242)
	if joined := joinedCalls(calls()); !strings.Contains(joined, "not available") {
		t.Fatalf("a switched-off service did not explain itself:\n%s", joined)
	}
}

// The builder defaults to the first preset, shows the live price and final
// total, and moves and clamps by the owner's step.
func TestPaygBuilderQuotesAndStepsWithinTheRange(t *testing.T) {
	localizeWithRealBundle(t)
	seedPaygBotShop(t)
	resetPaygPick(t, 4242)

	tb, calls := newScreenTgbot(t, false)
	tb.screenPaygBuilder(777, 4242)
	all := joinedCalls(calls())
	if !strings.Contains(all, "<b>10 GB</b>") || !strings.Contains(all, "<b>30 days</b>") {
		t.Fatalf("the builder did not default to the first preset:\n%s", all)
	}
	if !strings.Contains(all, "Pay: 120,000 Toman") {
		t.Fatalf("the live total is missing:\n%s", all)
	}
	if !strings.Contains(all, cbPaygBuy) {
		t.Fatalf("the builder has no pay button:\n%s", all)
	}
	// An empty wallet is not offered a wallet payment.
	if strings.Contains(all, cbPaygWallet) {
		t.Fatalf("an empty wallet was offered a wallet payment:\n%s", all)
	}

	// One step up moves both numbers.
	tb, calls = newScreenTgbot(t, false)
	tb.paygStep(777, 4242, true, 1, "cb-gb-plus")
	if pick, _ := paygPickRaw(4242); pick.GB != 11 || pick.Days != 30 {
		t.Fatalf("pick after +1 GB = %+v, want 11/30", pick)
	}
	if joined := joinedCalls(calls()); !strings.Contains(joined, "<b>11 GB</b>") {
		t.Fatalf("the builder did not repaint at 11 GB:\n%s", joined)
	}

	// Clamp at the ceiling: the pick stays at 50 and the tap says why.
	paygPickSet(4242, 50, 60)
	tb, calls = newScreenTgbot(t, false)
	tb.paygStep(777, 4242, true, 1, "cb-gb-max")
	if pick, _ := paygPickRaw(4242); pick.GB != 50 {
		t.Fatalf("pick past the ceiling = %+v, want 50 GB", pick)
	}
	if answer := callbackAnswerText(calls()); !strings.Contains(answer, "reached the limit") {
		t.Fatalf("answer at the ceiling = %q, want the range limit", answer)
	}
	tb, _ = newScreenTgbot(t, false)
	tb.paygStep(777, 4242, false, -1, "cb-days-minus")
	if pick, _ := paygPickRaw(4242); pick.Days != 59 || pick.GB != 50 {
		t.Fatalf("pick after -1 day = %+v, want 50/59", pick)
	}
}

// Typed traffic and days are checked against the range: a bad value keeps the
// prompt open and changes nothing, a good one updates the builder.
func TestPaygTypedInputIsChecked(t *testing.T) {
	localizeWithRealBundle(t)
	seedPaygBotShop(t)
	resetPaygPick(t, 4242)
	actor := chatUser{userID: 4242, chatID: 777}

	tb, calls := newScreenTgbot(t, false)
	if handled := tb.handleShopInput(walletTextMessage("200", actor), actor, shopStatePaygGB); !handled {
		t.Fatal("the pay-as-you-go traffic state was not handled")
	}
	if joined := joinedCalls(calls()); !strings.Contains(joined, "Traffic must be a whole number from 1 to 50 GB") {
		t.Fatalf("an oversized traffic value was not explained:\n%s", joined)
	}
	if _, ok := paygPickRaw(4242); ok {
		t.Fatal("an invalid typed value changed the pick")
	}

	tb, calls = newScreenTgbot(t, false)
	tb.handleShopInput(walletTextMessage("25", actor), actor, shopStatePaygGB)
	if pick, _ := paygPickRaw(4242); pick.GB != 25 || pick.Days != 30 {
		t.Fatalf("pick after typed traffic = %+v, want 25/30", pick)
	}
	if joined := joinedCalls(calls()); !strings.Contains(joined, "<b>25 GB</b>") {
		t.Fatalf("the builder did not open at the typed traffic:\n%s", joined)
	}

	tb, calls = newScreenTgbot(t, false)
	tb.handleShopInput(walletTextMessage("0", actor), actor, shopStatePaygDays)
	if joined := joinedCalls(calls()); !strings.Contains(joined, "Days must be a whole number from 1 to 60") {
		t.Fatalf("a zero-day value was not explained:\n%s", joined)
	}
	tb, _ = newScreenTgbot(t, false)
	tb.handleShopInput(walletTextMessage("45", actor), actor, shopStatePaygDays)
	if pick, _ := paygPickRaw(4242); pick.GB != 25 || pick.Days != 45 {
		t.Fatalf("pick after typed days = %+v, want 25/45", pick)
	}
}

// A preset button loads its package into the builder; a stale index falls back
// to the presets screen instead of failing.
func TestPaygPresetButtonLoadsItsPackage(t *testing.T) {
	localizeWithRealBundle(t)
	seedPaygBotShop(t)
	resetPaygPick(t, 4242)

	if index, ok := paygPresetIndex(cbPaygPreset + "1"); !ok || index != 1 {
		t.Fatalf("paygPresetIndex(payg_p1) = %d, %v; want 1, true", index, ok)
	}
	for _, bad := range []string{cbPaygPreset, "payg_px", "payg_p-1", cbPaygBuy} {
		if _, ok := paygPresetIndex(bad); ok {
			t.Errorf("paygPresetIndex(%q) accepted a malformed callback", bad)
		}
	}

	tb, calls := newScreenTgbot(t, false)
	tb.paygPreset(777, 4242, 1)
	if pick, _ := paygPickRaw(4242); pick.GB != 5 || pick.Days != 7 {
		t.Fatalf("pick after tapping preset 1 = %+v, want 5/7", pick)
	}
	if joined := joinedCalls(calls()); !strings.Contains(joined, "<b>5 GB</b>") {
		t.Fatalf("the builder did not open at the chosen preset:\n%s", joined)
	}

	tb, calls = newScreenTgbot(t, false)
	tb.paygPreset(777, 4242, 9)
	if joined := joinedCalls(calls()); !strings.Contains(joined, cbPaygBuilder) {
		t.Fatalf("a stale preset button did not land on the presets screen:\n%s", joined)
	}
}

// Buying by receipt creates a normal awaiting-receipt order carrying the chosen
// traffic, days and price, and shows the card and amount for the transfer.
func TestPaygBuyCreatesAReceiptOrder(t *testing.T) {
	localizeWithRealBundle(t)
	seedPaygBotShop(t)
	resetPaygPick(t, 4242)
	shopDiscountCodeClear(4242)
	t.Cleanup(func() { shopDiscountCodeClear(4242) })
	paygPickSet(4242, 10, 30)

	tb, calls := newScreenTgbot(t, false)
	tb.paygBuy(777, 4242, "cb-buy")

	order, err := (&service.ShopService{}).OpenOrder(4242)
	if err != nil {
		t.Fatalf("no order was opened: %v", err)
	}
	if order.PlanId != service.ShopPaygPlanID || order.Status != model.ShopOrderAwaitingReceipt {
		t.Fatalf("order = %#v, want an awaiting-receipt pay-as-you-go order", order)
	}
	if order.TrafficGB != 10 || order.Days != 30 || order.Price != 120_000 {
		t.Fatalf("order = %#v, want 10GB/30d for 120000", order)
	}
	if order.PlanTitle != "10GB/30d" {
		t.Fatalf("order title = %q, want 10GB/30d", order.PlanTitle)
	}
	all := joinedCalls(calls())
	if !strings.Contains(all, "120,000") || !strings.Contains(all, "1234-5678") {
		t.Fatalf("the receipt prompt is missing the amount or the card:\n%s", all)
	}
	if answer := callbackAnswerText(calls()); answer == "" {
		t.Fatal("the buy tap was left unanswered")
	}
}

// A funded buyer can pay the pay-as-you-go order straight from the wallet; the
// balance is debited and the order waits for delivery.
func TestPaygWalletPayDebitsTheBalance(t *testing.T) {
	localizeWithRealBundle(t)
	seedPaygBotShop(t)
	resetPaygPick(t, 4242)
	shopDiscountCodeClear(4242)
	t.Cleanup(func() { shopDiscountCodeClear(4242) })
	paygPickSet(4242, 10, 30)
	svc := &service.ShopService{}
	if err := svc.CreditWallet(4242, 500_000, model.ShopWalletTopup, 0); err != nil {
		t.Fatalf("credit wallet: %v", err)
	}

	tb, calls := newScreenTgbot(t, false)
	tb.screenPaygBuilder(777, 4242)
	if all := joinedCalls(calls()); !strings.Contains(all, cbPaygWallet) {
		t.Fatalf("a funded wallet was not offered a wallet payment:\n%s", all)
	}

	tb, calls = newScreenTgbot(t, false)
	tb.paygWalletPay(777, 4242, "cb-wallet")
	order, err := svc.OpenOrder(4242)
	if err != nil {
		t.Fatalf("no order was opened: %v", err)
	}
	if order.Status != model.ShopOrderPending || !order.PaidFromWallet || order.Price != 120_000 {
		t.Fatalf("order = %#v, want a pending wallet-paid order for 120000", order)
	}
	if balance, _ := svc.WalletBalance(4242); balance != 380_000 {
		t.Fatalf("balance after payment = %d, want 380000", balance)
	}
	if all := joinedCalls(calls()); !strings.Contains(all, "paid from your wallet") {
		t.Fatalf("the wallet order confirmation is missing:\n%s", all)
	}
}

// A coupon typed for the pay-as-you-go builder is validated against the live
// selection, repaints the builder with the new price, and "-" drops it.
func TestPaygCouponRepaintsTheBuilder(t *testing.T) {
	localizeWithRealBundle(t)
	seedPaygBotShop(t)
	resetPaygPick(t, 4242)
	shopDiscountCodeClear(4242)
	t.Cleanup(func() { shopDiscountCodeClear(4242) })
	paygPickSet(4242, 10, 30)
	svc := &service.ShopService{}
	if _, err := svc.SaveDiscount(model.ShopDiscount{
		Code: "OFF20", Kind: model.ShopDiscountPercent, Value: 20, Enable: true, PerUserMax: 1,
	}); err != nil {
		t.Fatalf("save discount: %v", err)
	}
	actor := chatUser{userID: 4242, chatID: 777}

	tb, calls := newScreenTgbot(t, false)
	if handled := tb.handleShopInput(walletTextMessage("off20", actor), actor,
		shopStateDiscount+service.ShopPaygPlanID); !handled {
		t.Fatal("the pay-as-you-go coupon state was not handled")
	}
	if got := shopDiscountCodeOf(4242); got != "OFF20" {
		t.Fatalf("stored code = %q, want OFF20", got)
	}
	if all := joinedCalls(calls()); !strings.Contains(all, "96,000") || !strings.Contains(all, "OFF20") {
		t.Fatalf("the builder after the coupon does not show the discounted price:\n%s", all)
	}

	// Clearing the code brings the list price back.
	tb, calls = newScreenTgbot(t, false)
	tb.paygClearDiscount(777, 4242, "cb-clear")
	if got := shopDiscountCodeOf(4242); got != "" {
		t.Fatalf("stored code after clearing = %q, want empty", got)
	}
	if all := joinedCalls(calls()); !strings.Contains(all, "Pay: 120,000") {
		t.Fatalf("the builder did not return to the list price:\n%s", all)
	}
}

// A refused pay-as-you-go order offers a retry that reopens the builder with
// the same package; with the service off it says so instead.
func TestPaygBuyAgainReopensTheBuilder(t *testing.T) {
	localizeWithRealBundle(t)
	seedPaygBotShop(t)
	resetPaygPick(t, 4242)
	order := seedShopOrder(t, 4242, model.ShopOrderRejected, time.Now().UnixMilli())
	if err := database.GetDB().Model(&model.ShopOrder{}).Where("id = ?", order.Id).
		Updates(map[string]any{
			"plan_id": service.ShopPaygPlanID, "plan_title": "15GB/20d",
			"traffic_gb": 15, "days": 20,
		}).Error; err != nil {
		t.Fatalf("mark order as pay-as-you-go: %v", err)
	}

	tb, calls := newScreenTgbot(t, false)
	tb.screenMyOrders(777, 4242)
	if all := joinedCalls(calls()); !strings.Contains(all, shopCallbackBuyAgain+" "+strconv.Itoa(order.Id)) {
		t.Fatalf("the refused pay-as-you-go order has no retry button:\n%s", all)
	}

	tb, calls = newScreenTgbot(t, false)
	tb.shopBuyAgain(777, 4242, order.Id, "cb-again")
	all := joinedCalls(calls())
	if !strings.Contains(all, "<b>15 GB</b>") || !strings.Contains(all, "<b>20 days</b>") {
		t.Fatalf("the retry did not reopen the builder with the same package:\n%s", all)
	}
	if !strings.Contains(all, cbPaygBuy) {
		t.Fatalf("the reopened builder cannot be paid:\n%s", all)
	}

	svc := &service.ShopService{}
	cfg, _ := svc.GetConfig()
	settings := cfg.ShopSettings
	settings.PaygEnable = false
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("turn pay-as-you-go off: %v", err)
	}
	tb, calls = newScreenTgbot(t, false)
	tb.shopBuyAgain(777, 4242, order.Id, "cb-again-off")
	if answer := callbackAnswerText(calls()); !strings.Contains(answer, "not available") {
		t.Fatalf("retry with the service off answered %q, want it unavailable", answer)
	}
}

// Pay-as-you-go callbacks are a buyer's own; the admin settings buttons stay
// behind the admin gate.
func TestPaygCallbacksAreGatedByRole(t *testing.T) {
	buyer := []string{
		cbPayg, cbPaygBuilder, cbPaygGbMinus, cbPaygGbPlus, cbPaygDaysMinus,
		cbPaygDaysPlus, cbPaygTypeGb, cbPaygTypeDays, cbPaygBuy, cbPaygWallet,
		cbPaygDiscount, cbPaygDiscountClear, cbPaygPreset + "0", cbPaygPreset + "5",
	}
	for _, data := range buyer {
		if !isClientSelfCallback(data) {
			t.Errorf("%q is a buyer button but the gate refuses it", data)
		}
		if !strangerCallbackAllowed(data) {
			t.Errorf("%q is a buyer button but a buyer with no client cannot reach it", data)
		}
	}
	admin := []string{cbShopPaygSettings, paygAdminToggle, paygAdminEdit + paygFieldPerGB}
	for _, data := range admin {
		if isClientSelfCallback(data) {
			t.Errorf("%q is admin-only but the buyer gate lets it through", data)
		}
		if strangerCallbackAllowed(data) {
			t.Errorf("%q is admin-only but a stranger callback check lets it through", data)
		}
	}
}

// The admin screen edits every field: enabling without a price is refused, a
// price saves, presets parse and clear, and the screen carries every button.
func TestPaygAdminSettingsFlow(t *testing.T) {
	localizeWithRealBundle(t)
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &service.ShopService{}
	if err := svc.SaveSettings(service.ShopSettings{
		Enable: true, CardNumber: "1234-5678", CardHolder: "Store", InboundIds: []int{1},
	}); err != nil {
		t.Fatalf("save base settings: %v", err)
	}
	setTestAdmins(t, 1)
	tb, calls := newScreenTgbot(t, false)
	admin := chatUser{userID: 1, chatID: 777}

	// Enabling with no price at all is refused and names the reason.
	tb.toggleShopPayg(777, "cb-toggle-off")
	if answer := callbackAnswerText(calls()); !strings.Contains(answer, "above zero before enabling") {
		t.Fatalf("toggle without a price answered %q, want the price rule", answer)
	}
	cfg, _ := svc.GetConfig()
	if cfg.PaygEnable {
		t.Fatal("pay-as-you-go stayed enabled without a price")
	}

	// Typing a per-GB price saves and repaints the settings screen.
	tb, calls = newScreenTgbot(t, false)
	tb.handleShopInput(walletTextMessage("5000", admin), admin, shopStatePaygEdit+paygFieldPerGB)
	if joined := joinedCalls(calls()); !strings.Contains(joined, "Pay as you go settings") {
		t.Fatalf("saving a field did not return to the settings screen:\n%s", joined)
	}
	cfg, _ = svc.GetConfig()
	if cfg.PaygPricePerGB != 5_000 {
		t.Fatalf("per-GB price = %d, want 5000", cfg.PaygPricePerGB)
	}

	// Typing an invalid number is refused and changes nothing.
	tb, calls = newScreenTgbot(t, false)
	tb.handleShopInput(walletTextMessage("abc", admin), admin, shopStatePaygEdit+paygFieldBase)
	if joined := joinedCalls(calls()); !strings.Contains(joined, "Invalid value") {
		t.Fatalf("a non-numeric amount was not refused:\n%s", joined)
	}
	cfg, _ = svc.GetConfig()
	if cfg.PaygBasePrice != 0 {
		t.Fatalf("base price = %d after a refused input, want 0", cfg.PaygBasePrice)
	}

	// The settings screen lists the package button the buyer side reads.
	tb, calls = newScreenTgbot(t, false)
	tb.screenShopSettings(777)
	if all := joinedCalls(calls()); !strings.Contains(all, cbShopPaygSettings) {
		t.Fatalf("the shop settings screen has no pay-as-you-go row:\n%s", all)
	}

	// Presets parse from the common separators and "-" clears them.
	tb, _ = newScreenTgbot(t, false)
	tb.handleShopInput(walletTextMessage("10:30, 5x7", admin), admin, shopStatePaygEdit+paygFieldPresets)
	cfg, _ = svc.GetConfig()
	if len(cfg.PaygPresets) != 2 || cfg.PaygPresets[0] != (service.ShopPaygPreset{GB: 10, Days: 30}) ||
		cfg.PaygPresets[1] != (service.ShopPaygPreset{GB: 5, Days: 7}) {
		t.Fatalf("presets = %#v, want 10/30 then 5/7", cfg.PaygPresets)
	}
	tb, calls = newScreenTgbot(t, false)
	tb.handleShopInput(walletTextMessage("10:30, broken", admin), admin, shopStatePaygEdit+paygFieldPresets)
	if joined := joinedCalls(calls()); !strings.Contains(joined, "Invalid value") {
		t.Fatalf("a malformed preset list was not refused:\n%s", joined)
	}
	cfg, _ = svc.GetConfig()
	if len(cfg.PaygPresets) != 2 {
		t.Fatalf("presets = %#v, want the refused list to change nothing", cfg.PaygPresets)
	}
	tb, _ = newScreenTgbot(t, false)
	tb.handleShopInput(walletTextMessage("-", admin), admin, shopStatePaygEdit+paygFieldPresets)
	cfg, _ = svc.GetConfig()
	if len(cfg.PaygPresets) != 0 {
		t.Fatalf("presets after - = %#v, want none", cfg.PaygPresets)
	}

	// A note saves and "-" removes it again.
	tb, _ = newScreenTgbot(t, false)
	tb.handleShopInput(walletTextMessage("Fair use applies", admin), admin, shopStatePaygEdit+paygFieldNote)
	cfg, _ = svc.GetConfig()
	if cfg.PaygNote != "Fair use applies" {
		t.Fatalf("note = %q, want the typed text", cfg.PaygNote)
	}
	tb, _ = newScreenTgbot(t, false)
	tb.handleShopInput(walletTextMessage("-", admin), admin, shopStatePaygEdit+paygFieldNote)
	cfg, _ = svc.GetConfig()
	if cfg.PaygNote != "" {
		t.Fatalf("note after - = %q, want empty", cfg.PaygNote)
	}

	// With a price saved the toggle succeeds, and the settings screen shows it.
	tb, calls = newScreenTgbot(t, false)
	tb.toggleShopPayg(777, "cb-toggle-on")
	cfg, _ = svc.GetConfig()
	if !cfg.PaygEnable {
		t.Fatal("pay-as-you-go did not turn on after saving a price")
	}
	all := joinedCalls(calls())
	if !strings.Contains(all, "Enabled") && !strings.Contains(all, "enabled") {
		t.Fatalf("the settings screen does not show the enabled status:\n%s", all)
	}
	for _, want := range []string{
		paygAdminToggle, paygAdminEdit + paygFieldBase, paygAdminEdit + paygFieldGBStep,
		paygAdminEdit + paygFieldPresets, paygAdminEdit + paygFieldNote,
	} {
		if !strings.Contains(all, want) {
			t.Errorf("the settings screen is missing the %q button", want)
		}
	}

	// A field button puts the admin in that field's input state.
	tb, calls = newScreenTgbot(t, false)
	tb.handleShopPaygAdminCallback(777, admin, &telego.CallbackQuery{
		ID: "cb-field", From: telego.User{ID: 1}, Data: paygAdminEdit + paygFieldPerDay,
		Message: &telego.Message{Chat: telego.Chat{ID: 777}},
	})
	if joined := joinedCalls(calls()); !strings.Contains(joined, "price per day") {
		t.Fatalf("the per-day field button did not ask for the price:\n%s", joined)
	}
	if state, ok := userStateMgr.get(admin); !ok || state != shopStatePaygEdit+paygFieldPerDay {
		t.Fatalf("state after the field button = %q, %v; want the per-day input state", state, ok)
	}
}
