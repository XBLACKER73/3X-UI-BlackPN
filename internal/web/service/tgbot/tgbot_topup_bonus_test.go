package tgbot

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// openBonusShop turns the wallet on with a 20% bonus on deposits of 100000 and
// more, capped at 30000.
func openBonusShop(t *testing.T) {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &service.ShopService{}
	if err := svc.SaveSettings(service.ShopSettings{
		Enable:            true,
		CardNumber:        "1234",
		CardHolder:        "Store",
		InboundIds:        []int{1},
		WalletEnable:      true,
		MinTopup:          10_000,
		TopupBonusPercent: 20,
		TopupBonusMin:     100_000,
		TopupBonusMax:     30_000,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
}

// sendAsRunning makes the outgoing paths that check the bot state actually send,
// the way a live panel does.
func sendAsRunning(t *testing.T) {
	t.Helper()
	origRunning := isRunning
	t.Cleanup(func() { isRunning = origRunning })
	isRunning = true
}

// A buyer typing an amount is told about the bonus and its cap, so a larger
// deposit is worth making.
func TestWalletAskAmountNamesTheBonus(t *testing.T) {
	localizeWithRealBundle(t)
	openBonusShop(t)
	tb, calls := newScreenTgbot(t, false)

	tb.askWalletAmount(chatUser{userID: 4242, chatID: 778})
	all := joinedCalls(calls())
	if !strings.Contains(all, "20%") {
		t.Fatalf("the prompt does not name the bonus share:\n%s", all)
	}
	if !strings.Contains(all, "100,000") || !strings.Contains(all, "30,000") {
		t.Fatalf("the prompt does not name the minimum and the cap:\n%s", all)
	}
}

// A shop without a bonus keeps the plain prompt, and a buyer below the minimum
// sees no bonus in the approval notice.
func TestWalletTopupBonusOnlyWhenEarned(t *testing.T) {
	localizeWithRealBundle(t)
	openBonusShop(t)
	sendAsRunning(t)
	svc := &service.ShopService{}

	// The approval tells the buyer the deposit and the gift apart.
	big, err := svc.CreateTopup(4242, 100_000)
	if err != nil {
		t.Fatalf("create top-up: %v", err)
	}
	if _, err := svc.AttachTopupReceipt(big.Id, "photo"); err != nil {
		t.Fatalf("attach receipt: %v", err)
	}
	tb, calls := newScreenTgbot(t, false)
	tb.approveTopup(778, big.Id, "cb-1")
	joined := joinedCalls(calls())
	if !strings.Contains(joined, "Deposit bonus") || !strings.Contains(joined, "20,000") {
		t.Fatalf("the approval does not name the bonus:\n%s", joined)
	}
	if !strings.Contains(joined, "120,000") {
		t.Fatalf("the approval does not show the balance with the bonus:\n%s", joined)
	}

	// A small deposit pays no bonus, so its notice has no bonus line.
	small, err := svc.CreateTopup(4243, 50_000)
	if err != nil {
		t.Fatalf("create a small top-up: %v", err)
	}
	if _, err := svc.AttachTopupReceipt(small.Id, "photo"); err != nil {
		t.Fatalf("attach receipt: %v", err)
	}
	tb, calls = newScreenTgbot(t, false)
	tb.approveTopup(778, small.Id, "cb-2")
	joined = joinedCalls(calls())
	if strings.Contains(joined, "Deposit bonus") {
		t.Fatalf("a deposit under the minimum was given a bonus line:\n%s", joined)
	}
	if !strings.Contains(joined, "50,000") {
		t.Fatalf("the approval does not name the deposit:\n%s", joined)
	}
}
