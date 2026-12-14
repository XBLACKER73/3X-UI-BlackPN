package service

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
)

// The saved list is the order the bot draws, so a move is one swap in that list
// and an edge tap leaves it alone instead of failing the owner's click.
func TestMovePlanReordersTheSavedList(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	ids := make([]string, 0, 3)
	for _, gb := range []int64{10, 20, 30} {
		plan, err := svc.CreatePlan(ShopPlan{TrafficGB: gb, Days: 30, Price: 1000})
		if err != nil {
			t.Fatalf("create plan: %v", err)
		}
		ids = append(ids, plan.Id)
	}
	order := func() []string {
		t.Helper()
		plans, err := svc.ListPlans()
		if err != nil {
			t.Fatalf("list plans: %v", err)
		}
		out := make([]string, 0, len(plans))
		for _, plan := range plans {
			out = append(out, plan.Id)
		}
		return out
	}
	if got := order(); !slices.Equal(got, ids) {
		t.Fatalf("initial order = %v, want %v", got, ids)
	}
	if err := svc.MovePlan(ids[2], true); err != nil {
		t.Fatalf("move up: %v", err)
	}
	if got, want := order(), []string{ids[0], ids[2], ids[1]}; !slices.Equal(got, want) {
		t.Fatalf("order after up = %v, want %v", got, want)
	}
	if err := svc.MovePlan(ids[0], false); err != nil {
		t.Fatalf("move down: %v", err)
	}
	if got, want := order(), []string{ids[2], ids[0], ids[1]}; !slices.Equal(got, want) {
		t.Fatalf("order after down = %v, want %v", got, want)
	}
	// The edges are a no-op, not an error, and the list is read back unchanged.
	for _, move := range []struct {
		id string
		up bool
	}{{ids[2], true}, {ids[1], false}} {
		if err := svc.MovePlan(move.id, move.up); err != nil {
			t.Fatalf("edge move: %v", err)
		}
	}
	if got, want := order(), []string{ids[2], ids[0], ids[1]}; !slices.Equal(got, want) {
		t.Fatalf("edge moves changed the order: %v, want %v", got, want)
	}
	if err := svc.MovePlan("missing", true); !errors.Is(err, ErrShopPlanNotFound) {
		t.Fatalf("unknown plan err = %v, want ErrShopPlanNotFound", err)
	}
}
