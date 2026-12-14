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

// seedReportShop opens the shop with the daily report and a low-stock threshold.
func seedReportShop(t *testing.T, hour int, enable bool) {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	if err := svc.SaveSettings(ShopSettings{
		Enable:            true,
		CardNumber:        "1234",
		CardHolder:        "Store",
		InboundIds:        []int{1},
		ReportEnable:      enable,
		ReportHour:        hour,
		LowStockThreshold: 1,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
}

// The send hour is a real hour of the day and it round-trips.
func TestReportHourGuards(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	base := ShopSettings{Enable: true, CardNumber: "1", CardHolder: "S", InboundIds: []int{1}}

	negative := base
	negative.ReportHour = -1
	if err := svc.SaveSettings(negative); !errors.Is(err, ErrShopReportHour) {
		t.Fatalf("hour -1 err = %v, want ErrShopReportHour", err)
	}
	tooLate := base
	tooLate.ReportHour = 24
	if err := svc.SaveSettings(tooLate); !errors.Is(err, ErrShopReportHour) {
		t.Fatalf("hour 24 err = %v, want ErrShopReportHour", err)
	}

	kept := base
	kept.ReportHour = 23
	if err := svc.SaveSettings(kept); err != nil {
		t.Fatalf("save hour 23: %v", err)
	}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if cfg.ReportHour != 23 {
		t.Fatalf("stored hour = %d; want 23", cfg.ReportHour)
	}
	// The last send is not part of the settings, so it survives a save.
	if cfg.ReportLastAt != 0 {
		t.Fatalf("reportLastAt = %d; want 0 before any send", cfg.ReportLastAt)
	}
}

// The claim waits for the hour, owns one send a day, remembers it, and lets the
// next day send again; a switched-off report never claims.
func TestClaimDailyReportOncePerDay(t *testing.T) {
	seedReportShop(t, 9, true)
	svc := &ShopService{}
	morning := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	if claimed, err := svc.ClaimDailyReport(morning); err != nil || claimed {
		t.Fatalf("08:00 claimed = %v, %v; want false", claimed, err)
	}

	atHour := time.Date(2026, 12, 14, 9, 30, 0, 0, time.Local)
	if claimed, err := svc.ClaimDailyReport(atHour); err != nil || !claimed {
		t.Fatalf("09:30 claimed = %v, %v; want true", claimed, err)
	}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if cfg.ReportLastAt == 0 {
		t.Fatal("the send was not remembered")
	}

	later := time.Date(2026, 12, 14, 23, 0, 0, 0, time.Local)
	if claimed, err := svc.ClaimDailyReport(later); err != nil || claimed {
		t.Fatalf("a second claim the same day = %v, %v; want false", claimed, err)
	}
	tomorrow := time.Date(2026, 12, 15, 9, 5, 0, 0, time.Local)
	if claimed, err := svc.ClaimDailyReport(tomorrow); err != nil || !claimed {
		t.Fatalf("next day claimed = %v, %v; want true", claimed, err)
	}

	// A bot that was down at the hour catches up the same day.
	seedReportShop(t, 9, true)
	svc = &ShopService{}
	late := time.Date(2026, 12, 16, 21, 0, 0, 0, time.Local)
	if claimed, err := svc.ClaimDailyReport(late); err != nil || !claimed {
		t.Fatalf("catch-up claim = %v, %v; want true", claimed, err)
	}

	// A switched-off report claims nothing even at the right hour.
	seedReportShop(t, 9, false)
	svc = &ShopService{}
	if claimed, err := svc.ClaimDailyReport(atHour); err != nil || claimed {
		t.Fatalf("a switched-off report claimed = %v, %v; want false", claimed, err)
	}
}

// The report counts the last 24 hours of orders, the money approved in it, the
// live queues, and the plans at or under the low-stock threshold.
func TestDailyReportCounts(t *testing.T) {
	seedReportShop(t, 9, true)
	svc := &ShopService{}
	plan, err := svc.CreatePlan(ShopPlan{TrafficGB: 10, Days: 30, Price: 50_000, Stock: 2})
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	db := database.GetDB()
	now := time.Now()
	old := now.Add(-48 * time.Hour).UnixMilli()
	rows := []model.ShopOrder{
		{TgUserID: 1, PlanId: plan.Id, PlanTitle: "10", Price: 50_000, Status: model.ShopOrderApproved},
		{TgUserID: 2, PlanId: plan.Id, PlanTitle: "10", Price: 40_000, Status: model.ShopOrderPending},
		{TgUserID: 3, PlanId: plan.Id, PlanTitle: "10", Price: 30_000, Status: model.ShopOrderAwaitingReceipt},
		// Yesterday's sale is outside the window, so it must not inflate the money.
		{TgUserID: 4, PlanId: plan.Id, PlanTitle: "10", Price: 99_000, Status: model.ShopOrderApproved, CreatedAt: old},
	}
	for index := range rows {
		if err := db.Create(&rows[index]).Error; err != nil {
			t.Fatalf("create order %d: %v", index, err)
		}
	}
	if err := db.Create(&model.ShopTopup{
		TgUserID: 5, Amount: 100_000, Status: model.ShopOrderPending,
	}).Error; err != nil {
		t.Fatalf("create topup: %v", err)
	}

	report, err := svc.DailyReport(now)
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	if report.Orders != 3 || report.Approved != 1 || report.Revenue != 50_000 {
		t.Fatalf("sales = %+v; want 3 orders, 1 approved and 50,000", report)
	}
	if report.Awaiting != 1 || report.Pending != 1 || report.Topups != 1 {
		t.Fatalf("queues = %+v; want one of each", report)
	}
	// The plan holds two copies, one approved and one open, so none are left.
	if report.LowStock != 1 {
		t.Fatalf("low stock = %d; want 1", report.LowStock)
	}
}

// A shop with no threshold stays quiet about stock instead of reporting zeroes
// for every plan.
func TestDailyReportWithoutAThreshold(t *testing.T) {
	seedReportShop(t, 9, true)
	svc := &ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.LowStockThreshold = 0
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("clear the threshold: %v", err)
	}
	if _, err := svc.CreatePlan(ShopPlan{TrafficGB: 5, Days: 7, Price: 10_000, Stock: 1}); err != nil {
		t.Fatalf("create plan: %v", err)
	}
	report, err := svc.DailyReport(time.Now())
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	if report.LowStock != 0 {
		t.Fatalf("low stock without a threshold = %d; want 0", report.LowStock)
	}
}
