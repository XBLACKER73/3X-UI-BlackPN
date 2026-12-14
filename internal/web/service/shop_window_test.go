package service

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// A plan's sell window is open on both sides when zero, and each boundary is
// inclusive at the start and exclusive at the end so a closing time means the
// plan is already off the shelf at that minute.
func TestPlanOnSaleWindow(t *testing.T) {
	const now = int64(1_800_000_000_000)
	cases := []struct {
		name  string
		plan  ShopPlan
		onSle bool
		later bool
	}{
		{name: "no window sells always", plan: ShopPlan{}, onSle: true},
		{name: "before the start is off", plan: ShopPlan{SellFrom: now + 1000}, later: true},
		{name: "at the start is open", plan: ShopPlan{SellFrom: now}, onSle: true},
		{name: "after the start is open", plan: ShopPlan{SellFrom: now - 1000}, onSle: true},
		{name: "past the end is off", plan: ShopPlan{SellUntil: now - 1000}},
		{name: "at the end is off", plan: ShopPlan{SellUntil: now}},
		{name: "inside the window is open", plan: ShopPlan{SellFrom: now - 1000, SellUntil: now + 1000}, onSle: true},
		{name: "a paused plan never sells", plan: ShopPlan{Disabled: true}},
		{
			name:  "a paused plan with a future start is not scheduled",
			plan:  ShopPlan{Disabled: true, SellFrom: now + 1000},
			later: false,
		},
	}
	for _, tc := range cases {
		if got := tc.plan.OnSale(now); got != tc.onSle {
			t.Fatalf("%s: OnSale = %v, want %v", tc.name, got, tc.onSle)
		}
		if got := tc.plan.StartsLater(now); got != tc.later {
			t.Fatalf("%s: StartsLater = %v, want %v", tc.name, got, tc.later)
		}
	}
	// Ended is the mirror of StartsLater: it only speaks for an enabled plan
	// whose closing time has passed.
	if !(&ShopPlan{SellUntil: now}).Ended(now) {
		t.Fatal("a plan at its closing minute is not reported as ended")
	}
	if (&ShopPlan{SellUntil: now + 1}).Ended(now) {
		t.Fatal("a plan still inside its window is reported as ended")
	}
	if (&ShopPlan{SellUntil: now, Disabled: true}).Ended(now) {
		t.Fatal("a paused plan is already reported as paused, not ended")
	}
}

// The bot lists only what is on sale, and keeps the owner's order so the
// keyboard is stable from one refresh to the next.
func TestActivePlansKeepsOrderAndDropsClosed(t *testing.T) {
	const now = int64(1_800_000_000_000)
	plans := []ShopPlan{
		{Id: "a", TrafficGB: 10, Days: 30},
		{Id: "b", TrafficGB: 20, Days: 30, SellFrom: now + 1000},
		{Id: "c", TrafficGB: 30, Days: 30, SellUntil: now - 1000},
		{Id: "d", TrafficGB: 40, Days: 30},
		{Id: "e", TrafficGB: 50, Days: 30, Disabled: true},
	}
	got := ActivePlans(plans, now)
	if len(got) != 2 || got[0].Id != "a" || got[1].Id != "d" {
		t.Fatalf("ActivePlans = %#v, want a then d", got)
	}
}

// The panel sends epoch millis, so a negative or backwards window is a bug the
// service refuses rather than stores and silently never sells.
func TestPlanWindowIsValidated(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	if _, err := svc.CreatePlan(ShopPlan{TrafficGB: 10, Days: 30, Price: 1000, SellFrom: -1}); !errors.Is(err, ErrShopPlanWindow) {
		t.Fatalf("negative start err = %v, want ErrShopPlanWindow", err)
	}
	if _, err := svc.CreatePlan(ShopPlan{TrafficGB: 10, Days: 30, Price: 1000, SellFrom: 2000, SellUntil: 1000}); !errors.Is(err, ErrShopPlanWindow) {
		t.Fatalf("backwards window err = %v, want ErrShopPlanWindow", err)
	}
	if _, err := svc.CreatePlan(ShopPlan{TrafficGB: 10, Days: 30, Price: 1000, SellFrom: 1000, SellUntil: 2000}); err != nil {
		t.Fatalf("a closed window was refused: %v", err)
	}
	if _, err := svc.CreatePlan(ShopPlan{TrafficGB: 20, Days: 30, Price: 1000, SellUntil: 2000}); err != nil {
		t.Fatalf("an open start was refused: %v", err)
	}
	list, err := svc.ListPlans()
	if err != nil {
		t.Fatalf("list plans: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("plans = %d, want 2", len(list))
	}
	kept := list[0]
	if kept.SellFrom != 1000 || kept.SellUntil != 2000 {
		t.Fatalf("the saved window was lost: %#v", kept)
	}
	if list[1].SellFrom != 0 || list[1].SellUntil != 2000 {
		t.Fatalf("the open side was not stored as zero: %#v", list[1])
	}
}

// A checkout that sat past the deadline cannot still buy: the window is checked
// when the order is written, not when the keyboard was drawn.
func TestOrderRefusedOutsideWindow(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	open, err := svc.CreatePlan(ShopPlan{TrafficGB: 10, Days: 30, Price: 1000})
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	if _, err := svc.CreateOrder(7201, *open, nil); err != nil {
		t.Fatalf("a plan with no window was refused: %v", err)
	}
	pending, err := svc.CreatePlan(ShopPlan{TrafficGB: 20, Days: 30, Price: 1000, SellFrom: 4_000_000_000_000})
	if err != nil {
		t.Fatalf("create scheduled plan: %v", err)
	}
	if _, err := svc.CreateOrder(7202, *pending, nil); !errors.Is(err, ErrShopPlanOffSale) {
		t.Fatalf("scheduled plan order err = %v, want ErrShopPlanOffSale", err)
	}
	closed, err := svc.CreatePlan(ShopPlan{TrafficGB: 30, Days: 30, Price: 1000, SellUntil: 1000})
	if err != nil {
		t.Fatalf("create closed plan: %v", err)
	}
	if _, err := svc.CreateOrder(7203, *closed, nil); !errors.Is(err, ErrShopPlanOffSale) {
		t.Fatalf("closed plan order err = %v, want ErrShopPlanOffSale", err)
	}
}

// Renewal follows the same window: a plan the owner took off the shelf cannot be
// extended through an old order's button.
func TestRenewalRefusedOutsideWindow(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	normal, err := svc.CreatePlan(ShopPlan{TrafficGB: 10, Days: 30, Price: 1000})
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	scheduled, err := svc.CreatePlan(ShopPlan{TrafficGB: 20, Days: 30, Price: 1000, SellFrom: 4_000_000_000_000})
	if err != nil {
		t.Fatalf("create scheduled plan: %v", err)
	}
	closed, err := svc.CreatePlan(ShopPlan{TrafficGB: 30, Days: 30, Price: 1000, SellUntil: 1000})
	if err != nil {
		t.Fatalf("create closed plan: %v", err)
	}
	if err := svc.SaveSettings(ShopSettings{
		Enable: true, CardNumber: "1234", CardHolder: "Store", InboundIds: []int{1}, RenewEnable: true,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	if _, err := svc.RenewalPlan(&model.ShopOrder{PlanId: normal.Id}); err != nil {
		t.Fatalf("a plan with no window refused renewal: %v", err)
	}
	if _, err := svc.RenewalPlan(&model.ShopOrder{PlanId: scheduled.Id}); !errors.Is(err, ErrShopPlanOffSale) {
		t.Fatalf("scheduled plan renewal err = %v, want ErrShopPlanOffSale", err)
	}
	if _, err := svc.RenewalPlan(&model.ShopOrder{PlanId: closed.Id}); !errors.Is(err, ErrShopPlanOffSale) {
		t.Fatalf("closed plan renewal err = %v, want ErrShopPlanOffSale", err)
	}
}
