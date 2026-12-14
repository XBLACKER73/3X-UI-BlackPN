package service

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// seedTrialShop opens the shop with the trial configured and no inbound, which
// is enough for every guard but delivery.
func seedTrialShop(t *testing.T, trafficGB int64, days int) {
	t.Helper()
	svc := &ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.Enable = true
	settings.TrialEnable = true
	settings.TrialTrafficGB = trafficGB
	settings.TrialDays = days
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("save settings: %v", err)
	}
}

// A trial is offered only when the admin sized it, and its size is refused when
// the switch is on but a field is empty.
func TestTrialNeedsASizeWhenEnabled(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if _, ok := svc.TrialPlan(cfg); ok {
		t.Fatal("a fresh shop must not offer a trial")
	}
	settings := cfg.ShopSettings
	settings.TrialEnable = true
	if err := svc.SaveSettings(settings); !errors.Is(err, ErrShopTrialOff) {
		t.Fatalf("save an empty trial err = %v, want ErrShopTrialOff", err)
	}
	settings.TrialTrafficGB = 2
	settings.TrialDays = 3
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("save a sized trial: %v", err)
	}
	cfg, err = svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	plan, ok := svc.TrialPlan(cfg)
	if !ok || plan.TrafficGB != 2 || plan.Days != 3 || plan.Price != 0 || plan.Id != ShopTrialPlanID {
		t.Fatalf("trial plan = %#v, %v; want the free 2GB/3d package", plan, ok)
	}
	// Turning the switch off hides the offer without losing its size.
	settings.TrialEnable = false
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("turn the trial off: %v", err)
	}
	if cfg, err = svc.GetConfig(); err != nil {
		t.Fatalf("get config: %v", err)
	}
	if _, ok := svc.TrialPlan(cfg); ok || cfg.TrialTrafficGB != 2 || cfg.TrialDays != 3 {
		t.Fatalf("a switched-off trial = %#v; want no offer but the size kept", cfg.ShopSettings)
	}
}

// Without a sale inbound nothing can be delivered, so the trial is refused
// instead of leaving an approved order with no client.
func TestTrialRefusesWithoutAnInbound(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	seedTrialShop(t, 2, 3)
	svc := &ShopService{}
	if _, err := svc.CreateTrialOrder(4100); !errors.Is(err, ErrShopNoInbound) {
		t.Fatalf("trial without an inbound err = %v, want ErrShopNoInbound", err)
	}
}

// A closed shop grants nothing even with a valid trial, and a blocked buyer is
// refused before any delivery is attempted.
func TestTrialRefusesAClosedShopAndABlockedBuyer(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	seedTrialShop(t, 2, 3)
	svc := &ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.Enable = false
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("close the shop: %v", err)
	}
	if _, err := svc.CreateTrialOrder(4200); !errors.Is(err, ErrShopClosed) {
		t.Fatalf("trial of a closed shop err = %v, want ErrShopClosed", err)
	}
	settings.Enable = true
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("reopen the shop: %v", err)
	}
	if err := svc.BlockBuyer(4200); err != nil {
		t.Fatalf("block: %v", err)
	}
	if _, err := svc.CreateTrialOrder(4200); !errors.Is(err, ErrShopBuyerBlocked) {
		t.Fatalf("blocked trial err = %v, want ErrShopBuyerBlocked", err)
	}
}

// The trial is once per buyer: a row that still stands blocks a second one, while
// a rejected delivery leaves the buyer free to try again.
func TestTrialIsOncePerBuyer(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	seedTrialShop(t, 2, 3)
	svc := &ShopService{}
	db := database.GetDB()
	approved := &model.ShopOrder{
		TgUserID: 4300, PlanId: ShopTrialPlanID, PlanTitle: "2GB/3d",
		TrafficGB: 2, Days: 3, Status: model.ShopOrderApproved, Email: "tg4300-trial",
	}
	if err := db.Create(approved).Error; err != nil {
		t.Fatalf("seed the trial: %v", err)
	}
	if _, err := svc.CreateTrialOrder(4300); !errors.Is(err, ErrShopTrialUsed) {
		t.Fatalf("second trial err = %v, want ErrShopTrialUsed", err)
	}
	// A rejected row is not a trial the buyer took.
	rejected := &model.ShopOrder{
		TgUserID: 4301, PlanId: ShopTrialPlanID, Status: model.ShopOrderRejected,
	}
	if err := db.Create(rejected).Error; err != nil {
		t.Fatalf("seed a rejected trial: %v", err)
	}
	if _, err := svc.CreateTrialOrder(4301); errors.Is(err, ErrShopTrialUsed) {
		t.Fatal("a rejected delivery must not use up the buyer's trial")
	}
	// A buyer holding an open order is told to finish it first.
	open := &model.ShopOrder{TgUserID: 4302, PlanId: "paid", Status: model.ShopOrderAwaitingReceipt}
	if err := db.Create(open).Error; err != nil {
		t.Fatalf("seed an open order: %v", err)
	}
	if _, err := svc.CreateTrialOrder(4302); !errors.Is(err, ErrShopOrderPending) {
		t.Fatalf("trial with an open order err = %v, want ErrShopOrderPending", err)
	}
}
