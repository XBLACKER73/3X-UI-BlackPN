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

// A second pending order would let one buyer reserve two configs and ask for a
// single payment, so the shop refuses it.
func TestShopOrderPendingBlocksASecondOrder(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	plan := DefaultShopPlans()[0]

	if _, err := svc.CreateOrder(4242, plan, []int{1}); err != nil {
		t.Fatalf("first order: %v", err)
	}
	if _, err := svc.CreateOrder(4242, plan, []int{1}); !errors.Is(err, ErrShopOrderPending) {
		t.Fatalf("second order err = %v, want ErrShopOrderPending", err)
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
