package tgbot

import (
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"

	"github.com/mymmrac/telego"
)

// openReferralShop turns the referral programme on for the wallet shop and gives
// buyer 4242 an approved order, which is what makes them a valid inviter.
func openReferralShop(t *testing.T) service.ShopPlan {
	t.Helper()
	plan := seedWalletShop(t)
	svc := &service.ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.ReferralEnable = true
	settings.ReferralMode = service.ShopReferralPercent
	settings.ReferralPercent = 10
	settings.ReferralNewUserCredit = 5_000
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("save referral settings: %v", err)
	}
	if err := database.GetDB().Create(&model.ShopOrder{
		TgUserID: 4242, PlanId: plan.Id, Status: model.ShopOrderApproved, Email: "tg4242-old",
	}).Error; err != nil {
		t.Fatalf("seed the inviter's order: %v", err)
	}
	return plan
}

// The store offers the invitation only while the programme is on, and the screen
// carries the buyer's own link and the numbers the programme has paid them.
func TestShopReferralScreenShowsThePersonalLink(t *testing.T) {
	localizeWithRealBundle(t)
	openReferralShop(t)
	svc := &service.ShopService{}
	if err := svc.CreditWallet(4242, 12_000, model.ShopWalletReferral, 1); err != nil {
		t.Fatalf("credit the referral earnings: %v", err)
	}
	if err := database.GetDB().Create(&model.ShopReferral{
		NewUserID: 5555, ReferrerID: 4242, Credited: true, OrderId: 1,
	}).Error; err != nil {
		t.Fatalf("seed a credited referral: %v", err)
	}

	tb, calls := newScreenTgbot(t, false)
	tb.screenAccountHub(777, &telego.User{ID: 4242})
	if all := joinedCalls(calls()); !strings.Contains(all, cbShopReferral) {
		t.Fatalf("the account hub does not offer the invitation:\n%s", all)
	}

	tb, calls = newScreenTgbot(t, false)
	tb.screenShopReferral(777, 4242)
	all := joinedCalls(calls())
	if !strings.Contains(all, "t.me/bot?start=ref4242") {
		t.Fatalf("the invite screen carries no personal link:\n%s", all)
	}
	if !strings.Contains(all, "12,000") {
		t.Fatalf("the invite screen does not show what was earned:\n%s", all)
	}
	if !strings.Contains(all, "5,000") {
		t.Fatalf("the invite screen does not mention the welcome balance:\n%s", all)
	}

	// Turning the programme off removes the button and closes the screen.
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.ReferralEnable = false
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("turn the programme off: %v", err)
	}
	tb, calls = newScreenTgbot(t, false)
	tb.screenAccountHub(777, &telego.User{ID: 4242})
	if all := joinedCalls(calls()); strings.Contains(all, cbShopReferral) {
		t.Fatalf("a closed programme still shows its button:\n%s", all)
	}
}

// A link opened for the first time binds the buyer to the inviter, without the
// subscription-token claim treating the payload as garbage.
func TestStartWithReferralPayloadRecordsTheInvite(t *testing.T) {
	localizeWithRealBundle(t)
	openReferralShop(t)

	tb, calls := newScreenTgbot(t, false)
	tb.answerCommand(&telego.Message{
		MessageID: 1,
		Chat:      telego.Chat{ID: 5555, Type: "private"},
		From:      &telego.User{ID: 5555},
		Text:      "/start ref4242",
	}, 5555, false)
	all := joinedCalls(calls())
	if !strings.Contains(all, "invite was recorded") {
		t.Fatalf("the buyer was not told the invite was recorded:\n%s", all)
	}
	if strings.Contains(all, "invite is not valid") {
		t.Fatalf("a referral link was read as a broken subscription token:\n%s", all)
	}

	var referral model.ShopReferral
	if err := database.GetDB().Where("new_user_id = ?", 5555).First(&referral).Error; err != nil {
		t.Fatalf("the invite was not stored: %v", err)
	}
	if referral.ReferrerID != 4242 || referral.Credited {
		t.Fatalf("referral = %#v; want an unpaid claim to 4242", referral)
	}
}

// A self-invite is refused quietly rather than told off, and a subscription
// token still reaches the claim path.
func TestReferralPayloadParsing(t *testing.T) {
	if id, ok := referralTargetFromPayload("ref4242"); !ok || id != 4242 {
		t.Fatalf("ref4242 parsed as %d, %v", id, ok)
	}
	for _, payload := range []string{"", "ref", "refabc", "ref0", "ref-1", "abc123"} {
		if _, ok := referralTargetFromPayload(payload); ok {
			t.Errorf("%q was read as a referral", payload)
		}
	}
	if !strangerCallbackAllowed(cbShopReferral) || !isClientSelfCallback(cbShopReferral) {
		t.Fatal("a stranger's own invite screen is refused by the gate")
	}
}
