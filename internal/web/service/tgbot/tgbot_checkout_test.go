package tgbot

import (
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// openCheckoutBotShop saves the optional checkout extras on the wallet shop.
func openCheckoutBotShop(t *testing.T, note, link string, presets []int64) service.ShopPlan {
	t.Helper()
	plan := seedWalletShop(t)
	svc := &service.ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.PaymentNote = note
	settings.SupportLink = link
	settings.TopupPresets = presets
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	return plan
}

// The owner's note rides under the card on both payment screens, escaped so a
// stray ampersand cannot break the HTML message.
func TestCheckoutScreensShowThePaymentNote(t *testing.T) {
	localizeWithRealBundle(t)
	plan := openCheckoutBotShop(t, "Pay the exact amount & keep the receipt", "", nil)
	shopDiscountCodeClear(8601)
	t.Cleanup(func() { shopDiscountCodeClear(8601) })

	tb, calls := newScreenTgbot(t, false)
	tb.screenShopConfirm(777, 8601, plan.Id)
	if joined := joinedCalls(calls()); !strings.Contains(joined, "Pay the exact amount &amp; keep the receipt") {
		t.Fatalf("the confirm card does not carry the note:\n%s", joined)
	}

	topup, err := (&service.ShopService{}).CreateTopup(8601, 50_000)
	if err != nil {
		t.Fatalf("create topup: %v", err)
	}
	tb, calls = newScreenTgbot(t, false)
	tb.sendWalletReceiptPrompt(777, topup)
	if joined := joinedCalls(calls()); !strings.Contains(joined, "keep the receipt") {
		t.Fatalf("the wallet prompt does not carry the note:\n%s", joined)
	}
}

// A shop without a note draws no note line at all.
func TestCheckoutScreenWithoutANote(t *testing.T) {
	localizeWithRealBundle(t)
	plan := openCheckoutBotShop(t, "", "", nil)
	shopDiscountCodeClear(8602)
	t.Cleanup(func() { shopDiscountCodeClear(8602) })

	tb, calls := newScreenTgbot(t, false)
	tb.screenShopConfirm(777, 8602, plan.Id)
	if joined := joinedCalls(calls()); strings.Contains(joined, "📝") {
		t.Fatalf("a note line appeared with no note set:\n%s", joined)
	}
}

// The quick amounts become buttons that open the charge for that exact sum, and
// an amount the owner never saved is refused before it reaches the wallet.
func TestWalletPresetsOpenACharge(t *testing.T) {
	localizeWithRealBundle(t)
	openCheckoutBotShop(t, "", "", []int64{50_000, 100_000})

	tb, calls := newScreenTgbot(t, false)
	tb.screenWallet(777, 8611)
	markup := joinedCalls(calls())
	if !strings.Contains(markup, "50,000") || !strings.Contains(markup, "100,000") {
		t.Fatalf("the wallet does not show the quick amounts:\n%s", markup)
	}
	if !strings.Contains(markup, cbShopWalletPreset+" 50000") {
		t.Fatalf("a quick amount carries no preset callback:\n%s", markup)
	}

	// A fresh bot and a fresh chat, so the prompt is a new screen rather than an
	// edit of the wallet screen asserted above.
	tb, calls = newScreenTgbot(t, false)
	tb.shopWalletPreset(780, 8611, 50_000, "cb-preset")
	prompt := joinedCalls(calls())
	if !strings.Contains(prompt, "Top-up request") || !strings.Contains(prompt, "1234-5678") {
		t.Fatalf("the quick amount did not open a charge:\n%s", prompt)
	}
	if !strings.Contains(prompt, "50,000") {
		t.Fatalf("the prompt does not name the chosen amount:\n%s", prompt)
	}

	// A sum the shop never offered is refused, and no charge is opened.
	tb, calls = newScreenTgbot(t, false)
	tb.shopWalletPreset(781, 8613, 70_000, "cb-bogus")
	if joined := joinedCalls(calls()); strings.Contains(joined, "Top-up request") {
		t.Fatalf("an unsaved amount opened a charge:\n%s", joined)
	}
}

// The support link becomes a URL button on the shop, the wallet and the confirm
// screen, and clearing it removes the button everywhere.
func TestShopScreensOfferTheSupportLink(t *testing.T) {
	localizeWithRealBundle(t)
	plan := openCheckoutBotShop(t, "", "https://t.me/store_help", nil)
	shopDiscountCodeClear(8615)
	t.Cleanup(func() { shopDiscountCodeClear(8615) })

	screens := []struct {
		name string
		show func(*Tgbot)
	}{
		{"support", func(tb *Tgbot) { tb.screenSupport(777, 8615) }},
		{"wallet", func(tb *Tgbot) { tb.screenWallet(777, 8615) }},
		{"confirm", func(tb *Tgbot) { tb.screenShopConfirm(777, 8615, plan.Id) }},
	}
	for _, screen := range screens {
		tb, calls := newScreenTgbot(t, false)
		screen.show(tb)
		markup := joinedCalls(calls())
		if !strings.Contains(markup, "https://t.me/store_help") {
			t.Fatalf("the %s screen has no support link:\n%s", screen.name, markup)
		}
	}

	svc := &service.ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.SupportLink = ""
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("clear the link: %v", err)
	}
	tb, calls := newScreenTgbot(t, false)
	tb.screenShop(777)
	if markup := joinedCalls(calls()); strings.Contains(markup, "t.me/store_help") {
		t.Fatalf("a cleared link still draws a button:\n%s", markup)
	}
}
