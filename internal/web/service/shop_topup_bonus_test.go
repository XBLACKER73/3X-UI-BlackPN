package service

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// seedBonusShop opens a wallet shop whose deposits earn a bonus.
func seedBonusShop(t *testing.T, percent int, min, max int64) {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	if err := svc.SaveSettings(ShopSettings{
		Enable:            true,
		CardNumber:        "1234",
		CardHolder:        "Store",
		InboundIds:        []int{1},
		WalletEnable:      true,
		MinTopup:          10_000,
		TopupBonusPercent: percent,
		TopupBonusMin:     min,
		TopupBonusMax:     max,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
}

// aPendingTopup opens a charge and attaches its receipt, the state an admin
// approves from.
func aPendingTopup(t *testing.T, tgUserID, amount int64) *model.ShopTopup {
	t.Helper()
	svc := &ShopService{}
	topup, err := svc.CreateTopup(tgUserID, amount)
	if err != nil {
		t.Fatalf("create top-up: %v", err)
	}
	pending, err := svc.AttachTopupReceipt(topup.Id, "photo")
	if err != nil {
		t.Fatalf("attach receipt: %v", err)
	}
	return pending
}

// The bounds keep a saved bonus payable: a share from 0 to 100 percent and two
// amounts inside the same range as every other price.
func TestTopupBonusSettingsGuards(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	base := ShopSettings{Enable: true, CardNumber: "1", CardHolder: "S", InboundIds: []int{1}, WalletEnable: true}

	wide := base
	wide.TopupBonusPercent = 101
	if err := svc.SaveSettings(wide); !errors.Is(err, ErrShopTopupBonusPercent) {
		t.Fatalf("percent 101 err = %v, want ErrShopTopupBonusPercent", err)
	}

	negative := base
	negative.TopupBonusPercent = 10
	negative.TopupBonusMin = -1
	if err := svc.SaveSettings(negative); !errors.Is(err, ErrShopTopupBonusAmount) {
		t.Fatalf("min -1 err = %v, want ErrShopTopupBonusAmount", err)
	}

	huge := base
	huge.TopupBonusPercent = 10
	huge.TopupBonusMax = shopMaxReward + 1
	if err := svc.SaveSettings(huge); !errors.Is(err, ErrShopTopupBonusAmount) {
		t.Fatalf("max over the bound err = %v, want ErrShopTopupBonusAmount", err)
	}

	// A switched-off bonus stores its knobs untouched and they round-trip.
	off := base
	off.TopupBonusMin = 50_000
	off.TopupBonusMax = 20_000
	if err := svc.SaveSettings(off); err != nil {
		t.Fatalf("save while off: %v", err)
	}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if cfg.TopupBonusPercent != 0 || cfg.TopupBonusMin != 50_000 || cfg.TopupBonusMax != 20_000 {
		t.Fatalf("stored bonus = %d/%d/%d; want 0/50000/20000",
			cfg.TopupBonusPercent, cfg.TopupBonusMin, cfg.TopupBonusMax)
	}
}

// The payable bonus is a share of the deposit, only from the minimum up and never
// above the cap; every nonsense input pays nothing.
func TestTopupBonusAmount(t *testing.T) {
	cases := []struct {
		name   string
		cfg    ShopConfig
		amount int64
		want   int64
	}{
		{"disabled", ShopConfig{}, 100_000, 0},
		{"below minimum", ShopConfig{TopupBonusPercent: 10, TopupBonusMin: 100_000}, 99_999, 0},
		{"at the minimum", ShopConfig{TopupBonusPercent: 10, TopupBonusMin: 100_000}, 100_000, 10_000},
		{"above the minimum", ShopConfig{TopupBonusPercent: 10, TopupBonusMin: 100_000}, 250_000, 25_000},
		{"capped", ShopConfig{TopupBonusPercent: 50, TopupBonusMin: 0, TopupBonusMax: 30_000}, 100_000, 30_000},
		{"cap above the share", ShopConfig{TopupBonusPercent: 10, TopupBonusMax: 30_000}, 100_000, 10_000},
		{"zero deposit", ShopConfig{TopupBonusPercent: 10}, 0, 0},
		{"zero percent", ShopConfig{TopupBonusPercent: 0, TopupBonusMin: 0}, 100_000, 0},
	}
	for _, tc := range cases {
		if got := topupBonusAmount(&tc.cfg, tc.amount); got != tc.want {
			t.Errorf("%s: bonus = %d; want %d", tc.name, got, tc.want)
		}
	}
	if got := topupBonusAmount(nil, 100_000); got != 0 {
		t.Errorf("nil config bonus = %d; want 0", got)
	}
}

// Approving a deposit pays the amount and the bonus as two ledger entries and
// stores the bonus on the request, so a later settings change cannot rewrite what
// the buyer was told.
func TestTopupBonusIsCreditedOnceWithTheDeposit(t *testing.T) {
	seedBonusShop(t, 20, 100_000, 0)
	svc := &ShopService{}
	pending := aPendingTopup(t, 9101, 100_000)

	_, balance, err := svc.ApproveTopup(pending.Id)
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if balance != 120_000 {
		t.Fatalf("balance = %d; want 120000 (100000 deposit + 20000 bonus)", balance)
	}
	stored, err := svc.GetTopup(pending.Id)
	if err != nil {
		t.Fatalf("read the top-up: %v", err)
	}
	if stored.Bonus != 20_000 {
		t.Fatalf("stored bonus = %d; want 20000", stored.Bonus)
	}
	var entries []model.ShopWalletEntry
	if err := database.GetDB().Where("tg_user_id = ?", 9101).
		Order("id ASC").Find(&entries).Error; err != nil {
		t.Fatalf("read the entries: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %#v; want a deposit and a bonus", entries)
	}
	if entries[0].Kind != model.ShopWalletTopup || entries[0].Amount != 100_000 {
		t.Fatalf("deposit entry = %#v", entries[0])
	}
	if entries[1].Kind != model.ShopWalletTopupBonus || entries[1].Amount != 20_000 {
		t.Fatalf("bonus entry = %#v", entries[1])
	}
	// A second tap is refused, so the bonus cannot be paid twice.
	if _, _, err := svc.ApproveTopup(pending.Id); !errors.Is(err, ErrShopTopupNotPending) {
		t.Fatalf("second approve err = %v, want ErrShopTopupNotPending", err)
	}
	if balance, err := svc.WalletBalance(9101); err != nil || balance != 120_000 {
		t.Fatalf("balance after a repeat tap = %d, %v; want 120000", balance, err)
	}
}

// A deposit below the minimum and a refused request both leave the wallet alone,
// and a bonus switched off afterwards does not change an already paid one.
func TestTopupBonusRespectsTheMinimumAndRejection(t *testing.T) {
	seedBonusShop(t, 10, 500_000, 0)
	svc := &ShopService{}

	small := aPendingTopup(t, 9201, 200_000)
	approved, balance, err := svc.ApproveTopup(small.Id)
	if err != nil {
		t.Fatalf("approve a small deposit: %v", err)
	}
	if approved.Bonus != 0 || balance != 200_000 {
		t.Fatalf("small deposit = bonus %d, balance %d; want 0 and 200000", approved.Bonus, balance)
	}

	refused := aPendingTopup(t, 9202, 500_000)
	if ok, err := svc.RejectTopup(refused.Id); err != nil || !ok {
		t.Fatalf("reject = %v, %v; want true", ok, err)
	}
	if balance, err := svc.WalletBalance(9202); err != nil || balance != 0 {
		t.Fatalf("balance after a rejection = %d, %v; want 0", balance, err)
	}

	// The paid bonus stays on its request even when the shop later turns it off.
	paid := aPendingTopup(t, 9203, 1_000_000)
	if _, _, err := svc.ApproveTopup(paid.Id); err != nil {
		t.Fatalf("approve: %v", err)
	}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.TopupBonusPercent = 0
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("turn the bonus off: %v", err)
	}
	stored, err := svc.GetTopup(paid.Id)
	if err != nil {
		t.Fatalf("read the paid top-up: %v", err)
	}
	if stored.Bonus != 100_000 {
		t.Fatalf("paid bonus = %d; want 100000", stored.Bonus)
	}
}
