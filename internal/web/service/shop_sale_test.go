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

// openSaleShop opens the shop with one plan and a sale window.
func openSaleShop(t *testing.T, percent int, startsAt, endsAt int64) ShopPlan {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	plan, err := svc.CreatePlan(ShopPlan{TrafficGB: 30, Days: 30, Price: 100_000})
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	if err := svc.SaveSettings(ShopSettings{
		Enable:       true,
		CardNumber:   "1234",
		CardHolder:   "Store",
		InboundIds:   []int{1},
		SaleEnable:   true,
		SalePercent:  percent,
		SaleStartsAt: startsAt,
		SaleEndsAt:   endsAt,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	return *plan
}

// SalePercentAt reads the window, including the open-ended boundaries.
func TestSalePercentAtWindow(t *testing.T) {
	now := time.Now()
	moment := now.UnixMilli()
	hour := int64(time.Hour / time.Millisecond)
	base := ShopSettings{SaleEnable: true, SalePercent: 25}

	cases := []struct {
		name   string
		mutate func(*ShopSettings)
		want   int
	}{
		{"always on", func(*ShopSettings) {}, 25},
		{"starts in the future", func(s *ShopSettings) { s.SaleStartsAt = moment + hour }, 0},
		{"started an hour ago", func(s *ShopSettings) { s.SaleStartsAt = moment - hour }, 25},
		{"ends later", func(s *ShopSettings) { s.SaleEndsAt = moment + hour }, 25},
		{"ended an hour ago", func(s *ShopSettings) { s.SaleEndsAt = moment - hour }, 0},
		{"switched off", func(s *ShopSettings) { s.SaleEnable = false }, 0},
		{"no rate", func(s *ShopSettings) { s.SalePercent = 0 }, 0},
	}
	for _, tc := range cases {
		settings := base
		tc.mutate(&settings)
		if got := SalePercentAt(&settings, now); got != tc.want {
			t.Errorf("%s = %d; want %d", tc.name, got, tc.want)
		}
	}
	if got := SalePercentAt(nil, now); got != 0 {
		t.Errorf("a missing settings pointer = %d; want 0", got)
	}
}

// The rate is bounded, a backwards window is refused and a switched-on sale
// needs a rate; a valid window round-trips.
func TestSaleSettingsGuards(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	base := ShopSettings{Enable: true, CardNumber: "1", CardHolder: "S", InboundIds: []int{1}}

	negative := base
	negative.SalePercent = -1
	if err := svc.SaveSettings(negative); !errors.Is(err, ErrShopSale) {
		t.Fatalf("percent -1 err = %v, want ErrShopSale", err)
	}
	tooHigh := base
	tooHigh.SalePercent = 91
	if err := svc.SaveSettings(tooHigh); !errors.Is(err, ErrShopSale) {
		t.Fatalf("percent 91 err = %v, want ErrShopSale", err)
	}
	enabledWithoutRate := base
	enabledWithoutRate.SaleEnable = true
	if err := svc.SaveSettings(enabledWithoutRate); !errors.Is(err, ErrShopSale) {
		t.Fatalf("enabled sale with no rate err = %v, want ErrShopSale", err)
	}
	backwards := base
	backwards.SaleEnable = true
	backwards.SalePercent = 10
	backwards.SaleStartsAt = 2_000
	backwards.SaleEndsAt = 1_000
	if err := svc.SaveSettings(backwards); !errors.Is(err, ErrShopSale) {
		t.Fatalf("backwards window err = %v, want ErrShopSale", err)
	}
	negativeWindow := base
	negativeWindow.SaleStartsAt = -5
	if err := svc.SaveSettings(negativeWindow); !errors.Is(err, ErrShopSale) {
		t.Fatalf("negative window err = %v, want ErrShopSale", err)
	}

	good := base
	good.SaleEnable = true
	good.SalePercent = 30
	good.SaleStartsAt = 1_000
	good.SaleEndsAt = 2_000
	if err := svc.SaveSettings(good); err != nil {
		t.Fatalf("save a valid sale: %v", err)
	}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if !cfg.SaleEnable || cfg.SalePercent != 30 || cfg.SaleStartsAt != 1_000 || cfg.SaleEndsAt != 2_000 {
		t.Fatalf("stored sale = %+v; want the saved window", cfg.ShopSettings)
	}
}

// The quote takes the sale off the plan price before the loyalty share and the
// coupon, and the order records the sale in its amount without a coupon code.
func TestSaleAppliesToTheQuoteAndTheOrder(t *testing.T) {
	plan := openSaleShop(t, 20, 0, 0)
	svc := &ShopService{}

	quote, err := svc.QuoteDiscount(9501, plan, "")
	if err != nil {
		t.Fatalf("quote: %v", err)
	}
	if quote.Sale != 20_000 || quote.Final != 80_000 || quote.Original != 100_000 ||
		quote.SalePercent != 20 || quote.Auto != 20_000 {
		t.Fatalf("quote = %+v; want a 20%% sale to 80,000", quote)
	}

	order, err := svc.CreateOrder(9501, plan, []int{1})
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	if order.Price != 80_000 || order.OriginalPrice != 100_000 ||
		order.DiscountAmount != 20_000 || order.DiscountCode != "" {
		t.Fatalf("order = %+v; want the sale price with no coupon code", order)
	}
}

// A coupon stacks on the sale: it takes its share of the already reduced price.
func TestSaleStacksWithACoupon(t *testing.T) {
	plan := openSaleShop(t, 20, 0, 0)
	svc := &ShopService{}
	if _, err := svc.SaveDiscount(model.ShopDiscount{
		Code: "TEN", Kind: model.ShopDiscountPercent, Value: 10, Enable: true, PerUserMax: 1,
	}); err != nil {
		t.Fatalf("save coupon: %v", err)
	}
	quote, err := svc.QuoteDiscount(9601, plan, "TEN")
	if err != nil {
		t.Fatalf("quote: %v", err)
	}
	// 10% of 80,000 is 8,000, so the buyer pays 72,000 and the coupon code is kept.
	if quote.Sale != 20_000 || quote.Amount != 28_000 || quote.Final != 72_000 || quote.Code != "TEN" {
		t.Fatalf("quote = %+v; want 20,000 sale plus 8,000 coupon", quote)
	}
}

// A sale outside its window leaves the price alone, and switching it off does not
// erase the configured rate.
func TestSaleOutsideItsWindowIsQuiet(t *testing.T) {
	past := time.Now().Add(-2 * time.Hour).UnixMilli()
	plan := openSaleShop(t, 40, 0, past)
	svc := &ShopService{}
	quote, err := svc.QuoteDiscount(9701, plan, "")
	if err != nil {
		t.Fatalf("quote: %v", err)
	}
	if quote.Sale != 0 || quote.Final != plan.Price || quote.SalePercent != 0 {
		t.Fatalf("quote after the window = %+v; want the full price", quote)
	}

	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.SaleEnable = false
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("switch the sale off: %v", err)
	}
	cfg, err = svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if cfg.SaleEnable || cfg.SalePercent != 40 || cfg.SaleEndsAt != past {
		t.Fatalf("stored sale = %+v; want it off but remembered", cfg.ShopSettings)
	}
}

// The sale applies before the loyalty share, so the two percentages compose on
// what the buyer actually pays.
func TestSaleComposesWithLoyalty(t *testing.T) {
	plan := openSaleShop(t, 20, 0, 0)
	svc := &ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.LoyaltyEnable = true
	settings.LoyaltyOrders = 1
	settings.LoyaltyPercent = 10
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("turn loyalty on: %v", err)
	}
	// One approved order is enough for the loyalty share to start.
	done := &model.ShopOrder{TgUserID: 9801, PlanId: plan.Id, Status: model.ShopOrderApproved}
	if err := database.GetDB().Create(done).Error; err != nil {
		t.Fatalf("seed an approved order: %v", err)
	}
	quote, err := svc.QuoteDiscount(9801, plan, "")
	if err != nil {
		t.Fatalf("quote: %v", err)
	}
	// 100,000 − 20% sale = 80,000, then − 10% loyalty = 72,000.
	if quote.Sale != 20_000 || quote.Auto != 28_000 || quote.Final != 72_000 {
		t.Fatalf("quote = %+v; want the sale then the loyalty share", quote)
	}
}
