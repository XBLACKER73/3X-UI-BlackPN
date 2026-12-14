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
)

// openDeliverNoteShop saves the quick delivery notes on the wallet shop, which
// is what turns a one-tap approval into a picker.
func openDeliverNoteShop(t *testing.T, notes ...string) service.ShopPlan {
	t.Helper()
	plan := seedWalletShop(t)
	svc := &service.ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.DeliverNotes = notes
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	return plan
}

// The note travels inside the delivery message, so the buyer reads it next to
// the links instead of in a second message that can arrive out of order.
func TestDeliveredMessageCarriesTheNote(t *testing.T) {
	sent := recordingBotServer(t)
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	seedShopClient(t, "noted@example.test", "sub-note")
	seedShopSubSettings(t, "https://panel.example/sub/")
	localizeWithRealBundle(t)

	(&Tgbot{}).deliverShopOrder(&model.ShopOrder{
		Id:          21,
		TgUserID:    ownerTgID,
		Email:       "noted@example.test",
		DeliverNote: "Use one device",
	})

	messages := sent()
	if len(messages) != 1 {
		t.Fatalf("delivered %d messages, want one carrying the note with the QR", len(messages))
	}
	if !strings.Contains(messages[0], "Use one device") {
		t.Fatalf("delivery = %q, want the admin's note in it", messages[0])
	}
	if !strings.Contains(messages[0], "https://panel.example/sub/sub-note") {
		t.Fatalf("delivery = %q, want the link beside the note", messages[0])
	}
}

// An order without a note delivers exactly as before, with no empty line where
// the note would be.
func TestDeliveredMessageWithoutANoteIsUnchanged(t *testing.T) {
	localizeWithRealBundle(t)
	tb := &Tgbot{}
	body := "links"
	if got := tb.shopOrderDeliverNote(&model.ShopOrder{}, body); got != body {
		t.Fatalf("note-free delivery = %q, want it untouched", got)
	}
	withNote := tb.shopOrderDeliverNote(&model.ShopOrder{DeliverNote: "Use one device"}, body)
	if !strings.HasPrefix(withNote, body) || !strings.Contains(withNote, "Use one device") {
		t.Fatalf("noted delivery = %q, want the body plus the note", withNote)
	}
}

// The history keeps the note too, so a usage rule is readable months later.
func TestBuyerHistoryKeepsTheDeliveryNote(t *testing.T) {
	localizeWithRealBundle(t)
	seedWalletShop(t)
	order := seedShopOrder(t, 4242, model.ShopOrderApproved, time.Now().UnixMilli())
	if err := database.GetDB().Model(&model.ShopOrder{}).Where("id = ?", order.Id).
		Update("deliver_note", "Support: @store").Error; err != nil {
		t.Fatalf("seed the note: %v", err)
	}

	tb, calls := newScreenTgbot(t, false)
	tb.screenMyOrders(780, 4242)
	if joined := joinedCalls(calls()); !strings.Contains(joined, "Support: @store") {
		t.Fatalf("the history lost its delivery note:\n%s", joined)
	}
}

// A shop with saved notes asks which one to send, and the order stays in the
// queue until the admin picks; a shop without notes keeps the one-tap approval.
func TestApprovalPickerOffersTheSavedNotes(t *testing.T) {
	localizeWithRealBundle(t)
	openDeliverNoteShop(t, "Welcome", "Use one device")
	order := seedShopOrder(t, 4242, model.ShopOrderPending, time.Now().UnixMilli())
	id := strconv.Itoa(order.Id)

	tb, calls := newScreenTgbot(t, false)
	tb.approveShopOrder(781, order.Id, "cb-approve")
	joined := joinedCalls(calls())
	if !strings.Contains(joined, "Welcome") || !strings.Contains(joined, "Use one device") {
		t.Fatalf("the picker does not list the saved notes:\n%s", joined)
	}
	for _, want := range []string{
		shopCallbackDeliverNote + " " + id + " 0",
		shopCallbackDeliverNote + " " + id + " 1",
		shopCallbackDeliverNote + " " + id + " -1",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("the picker is missing %q:\n%s", want, joined)
		}
	}
	stored, err := (&service.ShopService{}).GetOrder(order.Id)
	if err != nil {
		t.Fatalf("get order: %v", err)
	}
	if stored.Status != model.ShopOrderPending {
		t.Fatalf("status = %s; want the order untouched until the note is picked", stored.Status)
	}

	// Without saved notes there is nothing to ask, so the approval is immediate.
	seedWalletShop(t)
	plain := seedShopOrder(t, 4242, model.ShopOrderPending, time.Now().UnixMilli())
	tb, _ = newScreenTgbot(t, false)
	if tb.screenShopDeliverNotes(782, plain.Id, "cb-plain") {
		t.Fatal("a shop without delivery notes opened a picker")
	}
}

// A button from an older list cannot invent a note or reach past the saved ones.
func TestApprovalPresetChecksTheSavedList(t *testing.T) {
	localizeWithRealBundle(t)
	openDeliverNoteShop(t, "Welcome")
	order := seedShopOrder(t, 4242, model.ShopOrderPending, time.Now().UnixMilli())

	tb, calls := newScreenTgbot(t, false)
	tb.approveShopOrderByPreset(783, order.Id, 4, "cb-bad")
	if answer := callbackAnswerText(calls()); answer == "" {
		t.Fatal("an out-of-range note was not answered with an error")
	}
	stored, err := (&service.ShopService{}).GetOrder(order.Id)
	if err != nil {
		t.Fatalf("get order: %v", err)
	}
	if stored.Status != model.ShopOrderPending || stored.DeliverNote != "" {
		t.Fatalf("order = %#v, want it untouched by a stale button", stored)
	}
}
