package service

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
)

// The selling line is part of the plan, so it is trimmed, bounded and stored
// with the rest of the package rather than in a side table.
func TestPlanNoteIsTrimmedAndBounded(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	if _, err := svc.CreatePlan(ShopPlan{
		TrafficGB: 10, Days: 30, Price: 1000,
		Note: strings.Repeat("ی", shopMaxPlanNoteLen+1),
	}); !errors.Is(err, ErrShopPlanNote) {
		t.Fatalf("long note err = %v, want ErrShopPlanNote", err)
	}
	plan, err := svc.CreatePlan(ShopPlan{
		TrafficGB: 10, Days: 30, Price: 1000,
		Note: "  Up to 3 devices, 10 Gbps  ",
	})
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	if plan.Note != "Up to 3 devices, 10 Gbps" {
		t.Fatalf("note = %q, want the trimmed line", plan.Note)
	}
	list, err := svc.ListPlans()
	if err != nil {
		t.Fatalf("list plans: %v", err)
	}
	if len(list) != 1 || list[0].Note != plan.Note {
		t.Fatalf("plans = %#v, want the note to round-trip", list)
	}
	// A note counted in runes may sit right on the limit.
	if _, err := svc.CreatePlan(ShopPlan{
		TrafficGB: 20, Days: 30, Price: 1000,
		Note: strings.Repeat("ی", shopMaxPlanNoteLen),
	}); err != nil {
		t.Fatalf("a note of exactly the limit was refused: %v", err)
	}
	// An update keeps whatever the owner leaves in the field.
	plan.Note = ""
	updated, err := svc.UpdatePlan(plan.Id, *plan)
	if err != nil {
		t.Fatalf("update plan: %v", err)
	}
	if updated.Note != "" {
		t.Fatalf("cleared note = %q, want empty", updated.Note)
	}
}
