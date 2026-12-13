package service

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func TestShopGetConfigReturnsEmptyInboundIDsWithoutStoredConfig(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))

	cfg, err := (&ShopService{}).GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if cfg.InboundIds == nil || len(cfg.InboundIds) != 0 {
		t.Fatalf("inboundIds = %#v, want an empty array", cfg.InboundIds)
	}
}

func TestShopGetConfigNormalizesNullInboundIDs(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	if err := database.GetDB().Create(&model.ShopConfig{Id: shopConfigRowID, InboundIds: "null"}).Error; err != nil {
		t.Fatalf("create legacy shop config: %v", err)
	}

	cfg, err := (&ShopService{}).GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if cfg.InboundIds == nil || len(cfg.InboundIds) != 0 {
		t.Fatalf("inboundIds = %#v, want an empty array", cfg.InboundIds)
	}
}

// A second open order would let one buyer reserve two configs and ask for a
// single payment, so the shop refuses it — before or after the receipt.
func TestShopOrderOpenBlocksASecondOrder(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	plan := DefaultShopPlans()[0]

	first, err := svc.CreateOrder(4242, plan, []int{1})
	if err != nil {
		t.Fatalf("first order: %v", err)
	}
	if first.Status != model.ShopOrderAwaitingReceipt {
		t.Fatalf("new order status = %q, want %q", first.Status, model.ShopOrderAwaitingReceipt)
	}
	if _, err := svc.CreateOrder(4242, plan, []int{1}); !errors.Is(err, ErrShopOrderPending) {
		t.Fatalf("second order err = %v, want ErrShopOrderPending", err)
	}

	// Once the receipt is attached the order is pending, and the block stays.
	if _, err := svc.AttachReceipt(first.Id, "receipt-file"); err != nil {
		t.Fatalf("attach receipt: %v", err)
	}
	if _, err := svc.CreateOrder(4242, plan, []int{1}); !errors.Is(err, ErrShopOrderPending) {
		t.Fatalf("order after receipt err = %v, want ErrShopOrderPending", err)
	}
}

// A receipt is what moves an order into the admin's queue, and a second upload
// must not move it twice.
func TestShopAttachReceiptMovesOrderToPendingOnce(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}

	order, err := svc.CreateOrder(6262, DefaultShopPlans()[0], []int{1})
	if err != nil {
		t.Fatalf("create order: %v", err)
	}

	pending, err := svc.AttachReceipt(order.Id, "receipt-1")
	if err != nil || pending == nil {
		t.Fatalf("attach receipt = %v, %v", pending, err)
	}
	if pending.Status != model.ShopOrderPending || pending.ReceiptFileID != "receipt-1" {
		t.Fatalf("pending = %#v, want status pending with the receipt stored", pending)
	}
	if _, err := svc.AttachReceipt(order.Id, "receipt-2"); !errors.Is(err, ErrShopOrderNotPending) {
		t.Fatalf("second attach err = %v, want ErrShopOrderNotPending", err)
	}
}

// Approving still requires the receipt step, so an admin cannot claim an order
// the buyer never paid for.
func TestShopClaimRequiresAPendingOrder(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}

	order, err := svc.CreateOrder(7373, DefaultShopPlans()[0], []int{1})
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	if claimed, err := svc.ClaimOrder(order.Id, "tg7373-first"); err != nil || claimed {
		t.Fatalf("claim before receipt = %v, %v; want false, nil", claimed, err)
	}
	if _, err := svc.AttachReceipt(order.Id, "receipt"); err != nil {
		t.Fatalf("attach receipt: %v", err)
	}
	if claimed, err := svc.ClaimOrder(order.Id, "tg7373-second"); err != nil || !claimed {
		t.Fatalf("claim after receipt = %v, %v; want true, nil", claimed, err)
	}
}

// A buyer who never sends the receipt can withdraw the order and start again;
// once it is pending, the buyer's cancel no longer applies.
func TestShopCancelAwaitingOrderReleasesTheBuyer(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	plan := DefaultShopPlans()[0]

	order, err := svc.CreateOrder(8484, plan, []int{1})
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	canceled, err := svc.CancelAwaitingOrder(order.Id)
	if err != nil || !canceled {
		t.Fatalf("cancel = %v, %v; want true, nil", canceled, err)
	}
	if _, err := svc.CreateOrder(8484, plan, []int{1}); err != nil {
		t.Fatalf("order after cancel: %v", err)
	}

	pending, err := svc.CreateOrder(8485, plan, []int{1})
	if err != nil {
		t.Fatalf("create pending candidate: %v", err)
	}
	if _, err := svc.AttachReceipt(pending.Id, "receipt"); err != nil {
		t.Fatalf("attach receipt: %v", err)
	}
	if canceled, err := svc.CancelAwaitingOrder(pending.Id); err != nil || canceled {
		t.Fatalf("cancel pending = %v, %v; want false, nil", canceled, err)
	}
}

// Two admins can tap Approve on the same order; only the first tap may own the
// delivery, or the buyer gets two clients for one payment.
func TestShopOrderIsClaimedOnce(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}

	order, err := svc.CreateOrder(5252, DefaultShopPlans()[0], []int{1})
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	if _, err := svc.AttachReceipt(order.Id, "receipt"); err != nil {
		t.Fatalf("attach receipt: %v", err)
	}
	claimed, err := svc.ClaimOrder(order.Id, "tg5252-first")
	if err != nil || !claimed {
		t.Fatalf("first claim = %v, %v; want true, nil", claimed, err)
	}
	claimed, err = svc.ClaimOrder(order.Id, "tg5252-second")
	if err != nil {
		t.Fatalf("second claim: %v", err)
	}
	if claimed {
		t.Fatal("a second approve claimed an order that was already approved")
	}
}
