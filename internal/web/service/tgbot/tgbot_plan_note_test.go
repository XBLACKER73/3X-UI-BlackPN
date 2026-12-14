package tgbot

import (
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// notePlan opens the wallet shop with one plan carrying a selling line, which
// is what the buyer reads on the payment screen.
func notePlan(t *testing.T, note string) service.ShopPlan {
	t.Helper()
	seedWalletShop(t)
	plan, err := (&service.ShopService{}).CreatePlan(service.ShopPlan{
		TrafficGB: 40, Days: 30, Price: 150_000, Note: note,
	})
	if err != nil {
		t.Fatalf("create noted plan: %v", err)
	}
	return *plan
}

// The selling line sits on the payment screen, escaped so an ampersand in the
// owner's text cannot break the HTML message.
func TestConfirmShowsThePlanNote(t *testing.T) {
	localizeWithRealBundle(t)
	plan := notePlan(t, "10 Gbps & up to 3 devices")
	shopDiscountCodeClear(8801)
	t.Cleanup(func() { shopDiscountCodeClear(8801) })

	tb, calls := newScreenTgbot(t, false)
	tb.screenShopConfirm(790, 8801, plan.Id)
	joined := joinedCalls(calls())
	if !strings.Contains(joined, "10 Gbps &amp; up to 3 devices") {
		t.Fatalf("the payment screen lost the plan note:\n%s", joined)
	}
	if strings.Contains(joined, "10 Gbps & up to 3 devices") {
		t.Fatalf("the plan note was not escaped:\n%s", joined)
	}
}

// A plan without a note keeps the payment screen exactly as it was, with no
// empty line where the line would be.
func TestConfirmWithoutAPlanNoteIsUnchanged(t *testing.T) {
	localizeWithRealBundle(t)
	plan := notePlan(t, "")
	shopDiscountCodeClear(8802)
	t.Cleanup(func() { shopDiscountCodeClear(8802) })

	tb, calls := newScreenTgbot(t, false)
	tb.screenShopConfirm(791, 8802, plan.Id)
	if joined := joinedCalls(calls()); strings.Contains(joined, "📝") {
		t.Fatalf("a note-free plan drew a note line:\n%s", joined)
	}
}

// A renewal is the same package at the same price, so it carries the same line.
func TestRenewConfirmShowsThePlanNote(t *testing.T) {
	localizeWithRealBundle(t)
	plan, order := seedRenewBot(t)
	plan.Note = "Keep your devices"
	if _, err := (&service.ShopService{}).UpdatePlan(plan.Id, plan); err != nil {
		t.Fatalf("save the note: %v", err)
	}

	tb, calls := newScreenTgbot(t, false)
	tb.screenShopRenewConfirm(792, order.TgUserID, order.Id, "cb-renew")
	if joined := joinedCalls(calls()); !strings.Contains(joined, "Keep your devices") {
		t.Fatalf("the renewal screen lost the plan note:\n%s", joined)
	}
}
