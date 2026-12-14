package service

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

const shopTestGB = int64(1024 * 1024 * 1024)

// seedRenewShop opens the shop with renewal on and one 30GB/30d plan.
func seedRenewShop(t *testing.T) ShopPlan {
	t.Helper()
	svc := &ShopService{}
	plan, err := svc.CreatePlan(ShopPlan{TrafficGB: 30, Days: 30, Price: 120_000})
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	if err := svc.SaveSettings(ShopSettings{
		Enable:      true,
		CardNumber:  "1234",
		CardHolder:  "Store",
		InboundIds:  []int{1},
		RenewEnable: true,
		RenewMode:   ShopRenewAdd,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	return *plan
}

// The renewal arithmetic is where a mistake costs a buyer their paid traffic, so
// every mode and every edge of the stored limits is pinned here.
func TestRenewShopLimits(t *testing.T) {
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	day := shopDayMillis
	future := now + 10*day
	past := now - 10*day

	cases := []struct {
		name   string
		record model.ClientRecord
		used   int64
		mode   string
		wantGB int64
		wantEx int64
	}{
		{
			name:   "add keeps the remainder",
			record: model.ClientRecord{TotalGB: 30 * shopTestGB, ExpiryTime: future},
			used:   10 * shopTestGB,
			mode:   ShopRenewAdd,
			wantGB: 50 * shopTestGB,
			wantEx: future + 30*day,
		},
		{
			name:   "reset starts the plan over",
			record: model.ClientRecord{TotalGB: 30 * shopTestGB, ExpiryTime: future},
			used:   10 * shopTestGB,
			mode:   ShopRenewReset,
			wantGB: 30 * shopTestGB,
			wantEx: future + 30*day,
		},
		{
			name:   "a spent config adds nothing but the plan",
			record: model.ClientRecord{TotalGB: 30 * shopTestGB, ExpiryTime: future},
			used:   45 * shopTestGB,
			mode:   ShopRenewAdd,
			wantGB: 30 * shopTestGB,
			wantEx: future + 30*day,
		},
		{
			name:   "an unlimited cap stays unlimited",
			record: model.ClientRecord{TotalGB: 0, ExpiryTime: future},
			used:   10 * shopTestGB,
			mode:   ShopRenewAdd,
			wantGB: 0,
			wantEx: future + 30*day,
		},
		{
			name:   "a lapsed config restarts from now",
			record: model.ClientRecord{TotalGB: 30 * shopTestGB, ExpiryTime: past},
			used:   0,
			mode:   ShopRenewAdd,
			wantGB: 60 * shopTestGB,
			wantEx: now + 30*day,
		},
		{
			name:   "a config with no expiry stays open",
			record: model.ClientRecord{TotalGB: 30 * shopTestGB, ExpiryTime: 0},
			used:   0,
			mode:   ShopRenewAdd,
			wantGB: 60 * shopTestGB,
			wantEx: 0,
		},
		{
			name:   "a first-use expiry grows its window",
			record: model.ClientRecord{TotalGB: 30 * shopTestGB, ExpiryTime: -3 * day},
			used:   0,
			mode:   ShopRenewAdd,
			wantGB: 60 * shopTestGB,
			wantEx: -33 * day,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotGB, gotEx := renewShopLimits(&tc.record, tc.used, 30*shopTestGB, 30, tc.mode, now)
			if gotGB != tc.wantGB || gotEx != tc.wantEx {
				t.Fatalf("limits = %d bytes, %d; want %d, %d", gotGB, gotEx, tc.wantGB, tc.wantEx)
			}
		})
	}
}

// A renewal is sold at today's price of the same plan, and only while the plan is
// on sale and the switch is on.
func TestRenewalPlanNeedsALivePlanAndTheSwitch(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	plan := seedRenewShop(t)
	svc := &ShopService{}
	order := &model.ShopOrder{PlanId: plan.Id, Status: model.ShopOrderApproved, Email: "tg1-abc"}

	got, err := svc.RenewalPlan(order)
	if err != nil {
		t.Fatalf("renewal plan: %v", err)
	}
	if got.Id != plan.Id || got.Price != plan.Price {
		t.Fatalf("renewal plan = %#v; want the stored plan", got)
	}

	// A price change reaches the renewal, so the buyer is never charged the old
	// amount after the admin raised it.
	if _, err := svc.UpdatePlan(plan.Id, ShopPlan{TrafficGB: 30, Days: 30, Price: 200_000}); err != nil {
		t.Fatalf("update plan: %v", err)
	}
	if got, err = svc.RenewalPlan(order); err != nil || got.Price != 200_000 {
		t.Fatalf("renewal price = %d, %v; want the new 200000", got.Price, err)
	}

	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.RenewEnable = false
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("turn renewal off: %v", err)
	}
	if _, err := svc.RenewalPlan(order); !errors.Is(err, ErrShopRenewOff) {
		t.Fatalf("renewal with the switch off err = %v, want ErrShopRenewOff", err)
	}
	settings.RenewEnable = true
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("turn renewal on: %v", err)
	}
	if err := svc.DeletePlan(plan.Id); err != nil {
		t.Fatalf("delete plan: %v", err)
	}
	if _, err := svc.RenewalPlan(order); !errors.Is(err, ErrShopPlanNotFound) {
		t.Fatalf("renewal of a deleted plan err = %v, want ErrShopPlanNotFound", err)
	}
	// The free trial is not a package somebody can renew for money.
	if _, err := svc.RenewalPlan(&model.ShopOrder{PlanId: ShopTrialPlanID}); !errors.Is(err, ErrShopPlanNotFound) {
		t.Fatalf("renewal of a trial err = %v, want ErrShopPlanNotFound", err)
	}
}

// A buyer keeps the leftover of their traffic unless the shop resets it, and the
// cap on how many copies a limited plan has still applies to a renewal.
func TestCreateRenewalOrderCopiesTheTargetAndThePlan(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	plan := seedRenewShop(t)
	svc := &ShopService{}
	db := database.GetDB()

	mine := &model.ShopOrder{
		TgUserID: 5001, PlanId: plan.Id, PlanTitle: plan.Title(), TrafficGB: 30,
		Days: 30, Price: 120_000, Status: model.ShopOrderApproved, Email: "tg5001-old",
	}
	other := &model.ShopOrder{
		TgUserID: 5002, PlanId: plan.Id, Status: model.ShopOrderApproved, Email: "tg5002-old",
	}
	pending := &model.ShopOrder{TgUserID: 5001, PlanId: plan.Id, Status: model.ShopOrderPending}
	for _, row := range []*model.ShopOrder{mine, other, pending} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed an order: %v", err)
		}
	}
	// The pending row blocks the buyer, which is the guard a renewal also obeys.
	if _, err := svc.CreateRenewalOrder(5001, mine.Id); !errors.Is(err, ErrShopOrderPending) {
		t.Fatalf("renewal with an open order err = %v, want ErrShopOrderPending", err)
	}
	if err := db.Model(&model.ShopOrder{}).Where("id = ?", pending.Id).
		Update("status", model.ShopOrderRejected).Error; err != nil {
		t.Fatalf("clear the open order: %v", err)
	}
	if _, err := svc.CreateRenewalOrder(5001, other.Id); !errors.Is(err, ErrShopOrderNotFound) {
		t.Fatalf("renewal of another buyer's order err = %v, want ErrShopOrderNotFound", err)
	}

	renewal, err := svc.CreateRenewalOrder(5001, mine.Id)
	if err != nil {
		t.Fatalf("create the renewal: %v", err)
	}
	if renewal.RenewOf != "tg5001-old" || renewal.PlanId != plan.Id {
		t.Fatalf("renewal = %#v; want it to extend tg5001-old on the same plan", renewal)
	}
	if renewal.Status != model.ShopOrderAwaitingReceipt || renewal.Price != plan.Price {
		t.Fatalf("renewal status/price = %s/%d; want awaiting_receipt/%d",
			renewal.Status, renewal.Price, plan.Price)
	}
	// The buyer holds one open order now, so a second renewal waits.
	if _, err := svc.CreateRenewalOrder(5001, mine.Id); !errors.Is(err, ErrShopOrderPending) {
		t.Fatalf("second renewal err = %v, want ErrShopOrderPending", err)
	}
}

// The status a buyer sees counts the traffic of the delivered client and reports
// what is left against its cap.
func TestClientStatusReportsTheRemainingTraffic(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	db := database.GetDB()
	record := &model.ClientRecord{
		Email: "tg6001-status", TotalGB: 10 * shopTestGB, ExpiryTime: 1_900_000_000_000, Enable: true,
	}
	if err := db.Create(record).Error; err != nil {
		t.Fatalf("seed the client: %v", err)
	}
	status, err := svc.ClientStatus(record.Email)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.RemainingBytes != 10*shopTestGB || status.UnlimitedTraffic {
		t.Fatalf("status = %#v; want the full cap unused", status)
	}
	if _, err := svc.ClientStatus("nobody"); !errors.Is(err, ErrShopOrderNotFound) {
		t.Fatalf("status of a missing client err = %v, want ErrShopOrderNotFound", err)
	}
}
