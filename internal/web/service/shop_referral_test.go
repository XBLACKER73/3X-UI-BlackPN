package service

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// seedReferralShop opens the shop with a reward of 20% and a 5,000 welcome
// balance, and gives buyer 8100 an approved order so they can invite.
func seedReferralShop(t *testing.T) {
	t.Helper()
	svc := &ShopService{}
	if _, err := svc.CreatePlan(ShopPlan{TrafficGB: 30, Days: 30, Price: 100_000}); err != nil {
		t.Fatalf("create plan: %v", err)
	}
	if err := svc.SaveSettings(ShopSettings{
		Enable:                true,
		CardNumber:            "1234",
		CardHolder:            "Store",
		InboundIds:            []int{1},
		WalletEnable:          true,
		ReferralEnable:        true,
		ReferralMode:          ShopReferralPercent,
		ReferralPercent:       20,
		ReferralNewUserCredit: 5_000,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	// The inviter has to have bought something; this is the order that proves it.
	if err := database.GetDB().Create(&model.ShopOrder{
		TgUserID: 8100, PlanId: "any", Status: model.ShopOrderApproved, Email: "tg8100-old",
	}).Error; err != nil {
		t.Fatalf("seed the inviter's order: %v", err)
	}
}

// The programme refuses to switch on with no wallet to hold the reward or no
// amount to pay, and rejects a mode or percent outside the form's range.
func TestReferralSettingsGuards(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}

	base := ShopSettings{Enable: true, CardNumber: "1", CardHolder: "S", InboundIds: []int{1}, WalletEnable: true}
	off := base
	off.ReferralEnable = true
	off.ReferralMode = ShopReferralPercent
	off.ReferralPercent = 0
	if err := svc.SaveSettings(off); !errors.Is(err, ErrShopReferralZero) {
		t.Fatalf("percent 0 err = %v, want ErrShopReferralZero", err)
	}

	noWallet := base
	noWallet.WalletEnable = false
	noWallet.ReferralEnable = true
	noWallet.ReferralMode = ShopReferralPercent
	noWallet.ReferralPercent = 10
	if err := svc.SaveSettings(noWallet); !errors.Is(err, ErrShopReferralWallet) {
		t.Fatalf("no-wallet err = %v, want ErrShopReferralWallet", err)
	}

	badMode := base
	badMode.ReferralEnable = true
	badMode.ReferralMode = "bogus"
	badMode.ReferralPercent = 10
	if err := svc.SaveSettings(badMode); !errors.Is(err, ErrShopReferralMode) {
		t.Fatalf("bad mode err = %v, want ErrShopReferralMode", err)
	}

	wide := badMode
	wide.ReferralMode = ShopReferralPercent
	wide.ReferralPercent = 101
	if err := svc.SaveSettings(wide); !errors.Is(err, ErrShopReferralPercent) {
		t.Fatalf("percent 101 err = %v, want ErrShopReferralPercent", err)
	}

	// A legacy row with no mode reads as percent, which is the default.
	ok := base
	ok.ReferralEnable = true
	ok.ReferralMode = ""
	ok.ReferralPercent = 10
	ok.ReferralFixed = 7_000
	if err := svc.SaveSettings(ok); err != nil {
		t.Fatalf("save with an empty mode: %v", err)
	}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if cfg.ReferralMode != ShopReferralPercent || cfg.ReferralFixed != 7_000 {
		t.Fatalf("stored referral = %q/%d; want percent/7000", cfg.ReferralMode, cfg.ReferralFixed)
	}
}

// A link binds once, only to an inviter who already bought, and only before the
// invited buyer's own first purchase.
func TestRecordReferralGuards(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	if err := svc.RecordReferral(9001, 9002); !errors.Is(err, ErrShopReferralOff) {
		t.Fatalf("claim with the switch off err = %v, want ErrShopReferralOff", err)
	}
	seedReferralShop(t)

	if err := svc.RecordReferral(8100, 8100); !errors.Is(err, ErrShopReferralSelf) {
		t.Fatalf("self-invite err = %v, want ErrShopReferralSelf", err)
	}
	if err := svc.RecordReferral(8201, 8200); !errors.Is(err, ErrShopReferralNoBuyer) {
		t.Fatalf("inviter without an order err = %v, want ErrShopReferralNoBuyer", err)
	}
	if err := svc.RecordReferral(8101, 8100); err != nil {
		t.Fatalf("claim a referral: %v", err)
	}
	// A second tap, from the same account or through another link, changes nothing.
	if err := svc.RecordReferral(8101, 8100); err != nil {
		t.Fatalf("repeat claim: %v", err)
	}
	var rows int64
	if err := database.GetDB().Model(&model.ShopReferral{}).Where("new_user_id = ?", 8101).Count(&rows).Error; err != nil {
		t.Fatalf("count referrals: %v", err)
	}
	if rows != 1 {
		t.Fatalf("referral rows = %d; want one claim per buyer", rows)
	}
	// Somebody who already bought cannot retroactively earn their inviter a reward.
	if err := database.GetDB().Create(&model.ShopOrder{
		TgUserID: 8401, PlanId: "any", Status: model.ShopOrderApproved, Email: "tg8401-old",
	}).Error; err != nil {
		t.Fatalf("seed a late buyer: %v", err)
	}
	if err := svc.RecordReferral(8401, 8100); err != nil {
		t.Fatalf("late claim: %v", err)
	}
	if err := database.GetDB().Model(&model.ShopReferral{}).Where("new_user_id = ?", 8401).Count(&rows).Error; err != nil {
		t.Fatalf("count late referrals: %v", err)
	}
	if rows != 0 {
		t.Fatalf("a late buyer was bound to an inviter: %d rows", rows)
	}
}

// The reward and the welcome balance land once, on the first delivered order,
// and a retry or a second order pays nothing more.
func TestReferralPaysOnceOnTheFirstOrder(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	seedReferralShop(t)
	svc := &ShopService{}
	if err := svc.RecordReferral(8101, 8100); err != nil {
		t.Fatalf("claim: %v", err)
	}
	order := &model.ShopOrder{Id: 9901, TgUserID: 8101, Price: 100_000, Status: model.ShopOrderApproved}
	if err := svc.payReferralReward(order); err != nil {
		t.Fatalf("pay the reward: %v", err)
	}
	referrer, err := svc.WalletBalance(8100)
	if err != nil {
		t.Fatalf("inviter balance: %v", err)
	}
	buyer, err := svc.WalletBalance(8101)
	if err != nil {
		t.Fatalf("buyer balance: %v", err)
	}
	if referrer != 20_000 || buyer != 5_000 {
		t.Fatalf("balances = %d/%d; want 20000 for the inviter and 5000 for the buyer", referrer, buyer)
	}

	// A retried approval and a second order must not pay again.
	if err := svc.payReferralReward(order); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if err := svc.payReferralReward(&model.ShopOrder{Id: 9902, TgUserID: 8101, Price: 100_000, Status: model.ShopOrderApproved}); err != nil {
		t.Fatalf("second order: %v", err)
	}
	if referrer, err = svc.WalletBalance(8100); err != nil || referrer != 20_000 {
		t.Fatalf("inviter balance after retries = %d, %v; want 20000", referrer, err)
	}

	stats, err := svc.ReferralStats(8100)
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if stats.Invited != 1 || stats.Credited != 1 || stats.Earned != 20_000 {
		t.Fatalf("stats = %#v; want one invited, one paid, 20000 earned", stats)
	}
	payout, err := svc.ReferralPayoutFor(order)
	if err != nil || payout == nil {
		t.Fatalf("payout of the paid order = %#v, %v", payout, err)
	}
	if payout.Reward != 20_000 || payout.Bonus != 5_000 || payout.ReferrerID != 8100 {
		t.Fatalf("payout = %#v; want 20000/5000 to 8100", payout)
	}
	// A manual wallet adjustment never counts as referral earnings.
	if err := svc.CreditWallet(8100, 50_000, model.ShopWalletAdjust, 0); err != nil {
		t.Fatalf("adjust: %v", err)
	}
	if stats, err = svc.ReferralStats(8100); err != nil || stats.Earned != 20_000 {
		t.Fatalf("earned after an adjustment = %d, %v; want only the referral line", stats.Earned, err)
	}
}

// A fixed reward pays the same whatever the first order cost, and a buyer whose
// first order was rejected is paid on the next delivered one.
func TestReferralFixedReward(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	seedReferralShop(t)
	svc := &ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.ReferralMode = ShopReferralFixed
	settings.ReferralFixed = 7_000
	settings.ReferralNewUserCredit = 0
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("switch to a fixed reward: %v", err)
	}
	if err := svc.RecordReferral(8301, 8100); err != nil {
		t.Fatalf("claim: %v", err)
	}
	// A rejected order pays nothing, so the referral stays uncredited.
	rejected := &model.ShopOrder{Id: 9911, TgUserID: 8301, Price: 50_000, Status: model.ShopOrderRejected}
	if err := svc.payReferralReward(rejected); err != nil {
		t.Fatalf("rejected order: %v", err)
	}
	if balance, err := svc.WalletBalance(8100); err != nil || balance != 0 {
		t.Fatalf("inviter balance after a rejected order = %d, %v; want 0", balance, err)
	}
	if err := svc.payReferralReward(&model.ShopOrder{Id: 9912, TgUserID: 8301, Price: 50_000, Status: model.ShopOrderApproved}); err != nil {
		t.Fatalf("deliver the second order: %v", err)
	}
	if balance, err := svc.WalletBalance(8100); err != nil || balance != 7_000 {
		t.Fatalf("inviter balance = %d, %v; want the fixed 7000", balance, err)
	}
	if balance, err := svc.WalletBalance(8301); err != nil || balance != 0 {
		t.Fatalf("buyer balance = %d, %v; want no bonus this time", balance, err)
	}
}
