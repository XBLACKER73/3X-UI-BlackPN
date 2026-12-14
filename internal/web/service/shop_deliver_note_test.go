package service

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// seedPendingShopOrder places one order and moves it into the admin queue with a
// receipt, which is the state an approval starts from.
func seedPendingShopOrder(t *testing.T, svc *ShopService, tgUserID int64) *model.ShopOrder {
	t.Helper()
	order, err := svc.CreateOrder(tgUserID, DefaultShopPlans()[0], []int{1})
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	if _, err := svc.AttachReceipt(order.Id, "receipt"); err != nil {
		t.Fatalf("attach receipt: %v", err)
	}
	return order
}

// The note is written in the same claim that delivers the order, so the message
// the buyer reads can never miss it and a second admin cannot overwrite it.
func TestDeliveryNoteIsStoredWithTheClaim(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	order := seedPendingShopOrder(t, svc, 9101)

	claimed, err := svc.claimOrder(order.Id, "tg9101-note", "  Use one device  ")
	if err != nil || !claimed {
		t.Fatalf("claim with note = %v, %v; want true, nil", claimed, err)
	}
	stored, err := svc.GetOrder(order.Id)
	if err != nil {
		t.Fatalf("get order: %v", err)
	}
	if stored.DeliverNote != "Use one device" {
		t.Fatalf("note = %q, want the trimmed note", stored.DeliverNote)
	}
	if stored.Status != model.ShopOrderApproved || stored.Email != "tg9101-note" {
		t.Fatalf("order = %#v, want the claim to stand", stored)
	}
	// A note-free claim leaves no stale note behind on a fresh row.
	other := seedPendingShopOrder(t, svc, 9102)
	if claimed, err := svc.ClaimOrder(other.Id, "tg9102-plain"); err != nil || !claimed {
		t.Fatalf("plain claim = %v, %v; want true, nil", claimed, err)
	}
	plain, err := svc.GetOrder(other.Id)
	if err != nil {
		t.Fatalf("get plain order: %v", err)
	}
	if plain.DeliverNote != "" {
		t.Fatalf("plain delivery kept a note: %q", plain.DeliverNote)
	}
}

// The service bounds a typed note even when the caller is not the panel, and a
// refused note leaves the order exactly as it was.
func TestDeliveryNoteIsBounded(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	order := seedPendingShopOrder(t, svc, 9103)

	if _, err := svc.ApproveOrderWithNote(order.Id, strings.Repeat("x", shopMaxDeliverNoteLen+1)); !errors.Is(err, ErrShopDeliverNote) {
		t.Fatalf("long note err = %v, want ErrShopDeliverNote", err)
	}
	stored, err := svc.GetOrder(order.Id)
	if err != nil {
		t.Fatalf("get order: %v", err)
	}
	if stored.Status != model.ShopOrderPending || stored.DeliverNote != "" {
		t.Fatalf("order = %#v, want it untouched by a refused note", stored)
	}
	// A note counted in runes may sit right on the limit.
	if _, err := svc.ApproveOrderWithNote(order.Id, strings.Repeat("ی", shopMaxDeliverNoteLen)); errors.Is(err, ErrShopDeliverNote) {
		t.Fatal("a note of exactly the limit was refused")
	}
}

// The quick picks are normalized, bounded and stored, so the panel and the bot
// read the same list back.
func TestDeliveryNotesSettingsRoundTrip(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	settings := ShopSettings{
		Enable: true, CardNumber: "1234", CardHolder: "Store", InboundIds: []int{1},
		DeliverNotes: []string{"  Use one device  ", "use ONE device", "", "Support: @store"},
	}
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	want := []string{"Use one device", "Support: @store"}
	if !slices.Equal(cfg.DeliverNotes, want) {
		t.Fatalf("notes = %v, want %v", cfg.DeliverNotes, want)
	}

	seven := ShopSettings{
		Enable: true, CardNumber: "1234", CardHolder: "Store", InboundIds: []int{1},
		DeliverNotes: []string{"1", "2", "3", "4", "5", "6", "7"},
	}
	if err := svc.SaveSettings(seven); !errors.Is(err, ErrShopDeliverNotes) {
		t.Fatalf("seven notes err = %v, want ErrShopDeliverNotes", err)
	}
	long := ShopSettings{
		Enable: true, CardNumber: "1234", CardHolder: "Store", InboundIds: []int{1},
		DeliverNotes: []string{strings.Repeat("ی", 61)},
	}
	if err := svc.SaveSettings(long); !errors.Is(err, ErrShopDeliverNotes) {
		t.Fatalf("long pick err = %v, want ErrShopDeliverNotes", err)
	}
	// The refused saves must not have wiped the good list.
	if cfg, err = svc.GetConfig(); err != nil {
		t.Fatalf("get config: %v", err)
	}
	if !slices.Equal(cfg.DeliverNotes, want) {
		t.Fatalf("notes after refused saves = %v, want %v", cfg.DeliverNotes, want)
	}
}
