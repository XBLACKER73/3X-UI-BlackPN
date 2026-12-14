package service

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// The per-buyer cap is part of the plan, so it is validated and stored with the
// rest of the package instead of living in a side table.
func TestPlanPerBuyerIsBounded(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	if _, err := svc.CreatePlan(ShopPlan{TrafficGB: 10, Days: 30, Price: 1000, PerBuyer: 1001}); !errors.Is(err, ErrShopPlanPerBuyer) {
		t.Fatalf("per-buyer 1001 err = %v, want ErrShopPlanPerBuyer", err)
	}
	if _, err := svc.CreatePlan(ShopPlan{TrafficGB: 10, Days: 30, Price: 1000, PerBuyer: -1}); !errors.Is(err, ErrShopPlanPerBuyer) {
		t.Fatalf("per-buyer -1 err = %v, want ErrShopPlanPerBuyer", err)
	}
	plan, err := svc.CreatePlan(ShopPlan{TrafficGB: 10, Days: 30, Price: 1000, PerBuyer: 2})
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	list, err := svc.ListPlans()
	if err != nil {
		t.Fatalf("list plans: %v", err)
	}
	found := false
	for _, row := range list {
		if row.Id == plan.Id {
			found = row.PerBuyer == 2
		}
	}
	if !found {
		t.Fatalf("the saved plan lost its per-buyer cap: %#v", list)
	}
}

// Two delivered copies of a capped plan stop the third, while a rejected one
// never counted.
func TestBuyerLimitCountsDeliveredOrders(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	plan, err := svc.CreatePlan(ShopPlan{TrafficGB: 10, Days: 30, Price: 1000, PerBuyer: 2})
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	db := database.GetDB()
	for i := 0; i < 2; i++ {
		if err := db.Create(&model.ShopOrder{
			TgUserID: 7001, PlanId: plan.Id, Status: model.ShopOrderApproved, Email: "tg7001-x",
		}).Error; err != nil {
			t.Fatalf("seed an approved order: %v", err)
		}
	}
	if _, err := svc.CreateOrder(7001, *plan, nil); !errors.Is(err, ErrShopPerBuyerLimit) {
		t.Fatalf("third copy err = %v, want ErrShopPerBuyerLimit", err)
	}
	// Another buyer is unaffected.
	if _, err := svc.CreateOrder(7002, *plan, nil); err != nil {
		t.Fatalf("a fresh buyer was refused: %v", err)
	}
	// A rejected order frees the slot: one stands, so a second is allowed again.
	if err := db.Model(&model.ShopOrder{}).Where("tg_user_id = ? AND id = (SELECT MAX(id) FROM shop_orders WHERE tg_user_id = ?)", 7001, 7001).
		Update("status", model.ShopOrderRejected).Error; err != nil {
		t.Fatalf("reject one order: %v", err)
	}
	if _, err := svc.CreateOrder(7001, *plan, nil); err != nil {
		t.Fatalf("a rejected copy still counted: %v", err)
	}
}

// The wallet path enforces the same cap, so paying from the balance cannot slip
// past a limit the receipt path applies.
func TestBuyerLimitAppliesToTheWallet(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	plan, err := svc.CreatePlan(ShopPlan{TrafficGB: 10, Days: 30, Price: 5000, PerBuyer: 1})
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	if err := svc.SaveSettings(ShopSettings{
		Enable: true, WalletEnable: true, InboundIds: []int{1},
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	if err := svc.CreditWallet(7100, 50_000, model.ShopWalletTopup, 0); err != nil {
		t.Fatalf("credit: %v", err)
	}
	if err := database.GetDB().Create(&model.ShopOrder{
		TgUserID: 7100, PlanId: plan.Id, Status: model.ShopOrderApproved, Email: "tg7100-x",
	}).Error; err != nil {
		t.Fatalf("seed the delivered copy: %v", err)
	}
	if _, err := svc.PayOrderFromWallet(7100, *plan, []int{1}); !errors.Is(err, ErrShopPerBuyerLimit) {
		t.Fatalf("wallet copy past the cap err = %v, want ErrShopPerBuyerLimit", err)
	}
	// The refusal must not have taken any money.
	balance, err := svc.WalletBalance(7100)
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	if balance != 50_000 {
		t.Fatalf("balance = %d; want the cap refusal to cost nothing", balance)
	}
}

// Turning automatic delivery on is stored and read back, so the bot and the panel
// agree about what a wallet payment does.
func TestWalletAutoDeliverRoundTrip(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if cfg.WalletAutoDeliver {
		t.Fatal("a fresh shop must not deliver automatically")
	}
	settings := cfg.ShopSettings
	settings.WalletEnable = true
	settings.WalletAutoDeliver = true
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	if cfg, err = svc.GetConfig(); err != nil {
		t.Fatalf("get config: %v", err)
	}
	if !cfg.WalletAutoDeliver {
		t.Fatal("the automatic delivery switch did not survive the save")
	}
}
