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

// openFeedbackShop opens the shop with the feedback question on and a two-hour
// wait, so a test can place an order either side of the cutoff.
func openFeedbackShop(t *testing.T, enable bool, delayHours int) {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	if err := svc.SaveSettings(ShopSettings{
		Enable:             true,
		CardNumber:         "6037-3333",
		CardHolder:         "Store",
		InboundIds:         []int{1},
		FeedbackEnable:     enable,
		FeedbackDelayHours: delayHours,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
}

// seedFeedbackOrder writes an order straight into the table with the status and
// age the test needs, which a delivery through xray cannot provide.
func seedFeedbackOrder(t *testing.T, tgUserID int64, status string, age time.Duration) model.ShopOrder {
	t.Helper()
	when := time.Now().Add(-age).UnixMilli()
	order := model.ShopOrder{
		TgUserID:  tgUserID,
		PlanTitle: "10 GB",
		Price:     99_000,
		Status:    status,
		CreatedAt: when,
		UpdatedAt: when,
	}
	db := database.GetDB()
	if err := db.Create(&order).Error; err != nil {
		t.Fatalf("create order: %v", err)
	}
	// Create may stamp updated_at, so pin it: the delay is measured from it.
	if err := db.Model(&model.ShopOrder{}).Where("id = ?", order.Id).
		UpdateColumn("updated_at", when).Error; err != nil {
		t.Fatalf("pin updated_at: %v", err)
	}
	return order
}

// Only a delivered order past the delay is asked, once; a fresh delivery and a
// refusal are both left alone.
func TestClaimFeedbackPromptsOnce(t *testing.T) {
	openFeedbackShop(t, true, 2)
	svc := &ShopService{}
	due := seedFeedbackOrder(t, 5001, model.ShopOrderApproved, 3*time.Hour)
	fresh := seedFeedbackOrder(t, 5002, model.ShopOrderApproved, time.Hour)
	refused := seedFeedbackOrder(t, 5003, model.ShopOrderRejected, 3*time.Hour)

	claimed, err := svc.ClaimFeedbackPrompts(time.Now())
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if len(claimed) != 1 || claimed[0].Id != due.Id {
		t.Fatalf("claimed = %+v; want only order %d", claimed, due.Id)
	}

	again, err := svc.ClaimFeedbackPrompts(time.Now())
	if err != nil {
		t.Fatalf("second claim: %v", err)
	}
	if len(again) != 0 {
		t.Fatalf("a second claim asked %+v; want nothing", again)
	}

	// The fresh delivery is unaffected: it becomes due later, and the refusal
	// never will.
	stored, err := svc.GetOrder(fresh.Id)
	if err != nil {
		t.Fatalf("get fresh order: %v", err)
	}
	if stored.FeedbackAskedAt != 0 {
		t.Fatalf("the fresh order was asked early: %+v", stored)
	}
	stored, err = svc.GetOrder(refused.Id)
	if err != nil {
		t.Fatalf("get refused order: %v", err)
	}
	if stored.FeedbackAskedAt != 0 {
		t.Fatalf("a refused order was asked: %+v", stored)
	}
}

// A switched-off question claims nothing at all.
func TestClaimFeedbackPromptsStaysQuietWhenOff(t *testing.T) {
	openFeedbackShop(t, false, 2)
	seedFeedbackOrder(t, 5010, model.ShopOrderApproved, 3*time.Hour)

	claimed, err := (&ShopService{}).ClaimFeedbackPrompts(time.Now())
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if len(claimed) != 0 {
		t.Fatalf("a switched-off question asked %+v; want nothing", claimed)
	}
}

// The answer is stored once, only by the buyer who paid, and only for the two
// values the buttons send.
func TestRateShopOrderOnceAndByBuyer(t *testing.T) {
	openFeedbackShop(t, true, 2)
	svc := &ShopService{}
	order := seedFeedbackOrder(t, 5020, model.ShopOrderApproved, 3*time.Hour)

	if _, err := svc.RateShopOrder(order.Id, 5020, "meh"); !errors.Is(err, ErrShopFeedbackRating) {
		t.Fatalf("a bad rating err = %v, want ErrShopFeedbackRating", err)
	}
	rated, err := svc.RateShopOrder(order.Id, 9999, model.ShopFeedbackUp)
	if err != nil || rated {
		t.Fatalf("another user rated = %v, %v; want false", rated, err)
	}
	rated, err = svc.RateShopOrder(order.Id, 5020, model.ShopFeedbackUp)
	if err != nil || !rated {
		t.Fatalf("the buyer rated = %v, %v; want true", rated, err)
	}
	rated, err = svc.RateShopOrder(order.Id, 5020, model.ShopFeedbackDown)
	if err != nil || rated {
		t.Fatalf("a second rating = %v, %v; want false", rated, err)
	}
	stored, err := svc.GetOrder(order.Id)
	if err != nil {
		t.Fatalf("get order: %v", err)
	}
	if stored.FeedbackRating != model.ShopFeedbackUp {
		t.Fatalf("rating = %q; want the first answer kept", stored.FeedbackRating)
	}
}

// A pending order has nothing to rate yet.
func TestRateShopOrderNeedsADelivery(t *testing.T) {
	openFeedbackShop(t, true, 2)
	svc := &ShopService{}
	order := seedFeedbackOrder(t, 5030, model.ShopOrderPending, time.Hour)

	rated, err := svc.RateShopOrder(order.Id, 5030, model.ShopFeedbackUp)
	if err != nil || rated {
		t.Fatalf("a pending order rated = %v, %v; want false", rated, err)
	}
}

// The wait is bounded, and a switched-off question may keep a zero delay.
func TestFeedbackDelayGuards(t *testing.T) {
	openFeedbackShop(t, false, 0)
	svc := &ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}

	noWait := cfg.ShopSettings
	noWait.FeedbackEnable = true
	noWait.FeedbackDelayHours = 0
	if err := svc.SaveSettings(noWait); !errors.Is(err, ErrShopFeedbackDelay) {
		t.Fatalf("an enabled question with no wait err = %v, want ErrShopFeedbackDelay", err)
	}

	tooLong := cfg.ShopSettings
	tooLong.FeedbackEnable = true
	tooLong.FeedbackDelayHours = shopMaxFeedbackDelayHours + 1
	if err := svc.SaveSettings(tooLong); !errors.Is(err, ErrShopFeedbackDelay) {
		t.Fatalf("a %d-hour wait err = %v, want ErrShopFeedbackDelay", tooLong.FeedbackDelayHours, err)
	}

	good := cfg.ShopSettings
	good.FeedbackEnable = true
	good.FeedbackDelayHours = 24
	if err := svc.SaveSettings(good); err != nil {
		t.Fatalf("save a real wait: %v", err)
	}
}
