package tgbot

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"

	"github.com/mymmrac/telego"
)

// walletTextMessage is one typed message from the buyer that the wallet input
// step reads.
func walletTextMessage(text string, actor chatUser) *telego.Message {
	return &telego.Message{
		MessageID: 10,
		Chat:      telego.Chat{ID: actor.chatID, Type: "private"},
		From:      &telego.User{ID: actor.userID},
		Text:      text,
	}
}

// seedWalletShop opens a wallet-enabled shop with one on-sale plan.
func seedWalletShop(t *testing.T) service.ShopPlan {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &service.ShopService{}
	plan, err := svc.CreatePlan(service.ShopPlan{TrafficGB: 30, Days: 30, Price: 120_000})
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	settings := service.ShopSettings{
		Enable:          true,
		CardNumber:      "1234-5678",
		CardHolder:      "Store",
		InboundIds:      []int{1},
		WalletEnable:    true,
		MinTopup:        50_000,
		CashbackPercent: 0,
	}
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	return *plan
}

// The wallet screen has to show the money and offer the charge, or a buyer
// cannot tell whether the balance is enough for the next plan.
func TestWalletScreenShowsTheBalanceAndTheCharge(t *testing.T) {
	localizeWithRealBundle(t)
	seedWalletShop(t)
	svc := &service.ShopService{}
	if err := svc.CreditWallet(4242, 75_000, model.ShopWalletTopup, 1); err != nil {
		t.Fatalf("credit: %v", err)
	}

	tb, calls := newScreenTgbot(t, false)
	tb.screenWallet(777, 4242)

	texts := make([]string, 0)
	for _, call := range calls() {
		texts = append(texts, call.text())
		// The keyboard rides in reply_markup, which text() does not read. It can
		// arrive decoded from a JSON body or as a string inside a multipart form.
		switch markup := call.Payload["reply_markup"].(type) {
		case map[string]any:
			if encoded, err := json.Marshal(markup); err == nil {
				texts = append(texts, string(encoded))
			}
		case string:
			texts = append(texts, markup)
		}
	}
	all := strings.Join(texts, "\n")
	if !strings.Contains(all, "75,000") {
		t.Fatalf("the wallet screen does not show the balance:\n%s", all)
	}
	if !strings.Contains(all, cbShopWalletCharge) {
		t.Fatalf("the wallet screen has no charge button:\n%s", all)
	}
}

// A buyer who cannot afford the plan must not be offered a wallet payment, and
// one who can must be.
func TestWalletPayButtonFollowsTheBalance(t *testing.T) {
	plan := seedWalletShop(t)
	svc := &service.ShopService{}
	tb := &Tgbot{}

	if rows := tb.walletPayRow(4243, plan, plan.Price); len(rows) != 0 {
		t.Fatalf("an empty wallet was offered a payment button: %#v", rows)
	}
	if err := svc.CreditWallet(4243, plan.Price, model.ShopWalletAdjust, 0); err != nil {
		t.Fatalf("credit: %v", err)
	}
	rows := tb.walletPayRow(4243, plan, plan.Price)
	if len(rows) != 1 || len(rows[0]) != 1 {
		t.Fatalf("a funded wallet was not offered a payment button: %#v", rows)
	}
	if data := rows[0][0].CallbackData; !strings.HasPrefix(data, shopCallbackWalletPay) {
		t.Fatalf("the payment button carries %q, want the wallet-pay callback", data)
	}
}

// Approving a top-up is an admin decision: a client's tap must never reach it,
// while the wallet screens themselves stay open to buyers.
func TestWalletCallbacksAreGatedByRole(t *testing.T) {
	for _, data := range []string{cbShopWallet, cbShopWalletCharge, shopCallbackWalletCancel} {
		if !isClientSelfCallback(data) {
			t.Errorf("%q is a buyer's own button but the gate refuses it", data)
		}
	}
	if isClientSelfCallback(shopCallbackTopupApprove + " 7") {
		t.Error("a top-up approval is admin-only but the buyer gate lets it through")
	}
	if isClientSelfCallback(shopCallbackTopupReject + " 7") {
		t.Error("a top-up rejection is admin-only but the buyer gate lets it through")
	}

	action, id, ok := splitTopupCallback(shopCallbackTopupApprove + " 12")
	if !ok || action != shopCallbackTopupApprove || id != 12 {
		t.Fatalf("splitTopupCallback = %q, %d, %v", action, id, ok)
	}
	for _, bad := range []string{"wtopup_approve", "wtopup_approve x", "wtopup_approve 0", "wtopup_approve -3"} {
		if _, _, ok := splitTopupCallback(bad); ok {
			t.Errorf("splitTopupCallback(%q) accepted a malformed callback", bad)
		}
	}
}

// The typed amount opens a request; a refused amount leaves no request behind.
func TestWalletAmountInputOpensOneRequest(t *testing.T) {
	localizeWithRealBundle(t)
	seedWalletShop(t)
	tb, _ := newScreenTgbot(t, false)
	actor := chatUser{userID: 4244, chatID: 778}

	// Below the minimum: nothing is created, and the buyer is told why.
	tb.saveWalletAmount(walletTextMessage("10", actor), actor)
	svc := &service.ShopService{}
	if topup, err := svc.OpenTopup(4244); err == nil && topup != nil {
		t.Fatalf("an amount under the minimum opened top-up %#v", topup)
	}

	tb.saveWalletAmount(walletTextMessage("60,000", actor), actor)
	topup, err := svc.OpenTopup(4244)
	if err != nil {
		t.Fatalf("a valid amount opened no request: %v", err)
	}
	if topup.Amount != 60_000 || topup.Status != model.ShopOrderAwaitingReceipt {
		t.Fatalf("top-up = %+v, want 60000 awaiting a receipt", topup)
	}
}
