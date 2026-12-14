package tgbot

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// openReportBotShop opens the shop with the daily summary at hour 0, so a test
// run at any time of day is past the configured hour.
func openReportBotShop(t *testing.T, enable bool) {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &service.ShopService{}
	if err := svc.SaveSettings(service.ShopSettings{
		Enable:       true,
		CardNumber:   "6037-2222",
		CardHolder:   "Store",
		InboundIds:   []int{1},
		ReportEnable: enable,
		ReportHour:   0,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
}

// The admins get one summary a day with the sales and the queues, and an hourly
// tick later the same day sends nothing more.
func TestDailyShopReportSendsOncePerDay(t *testing.T) {
	localizeWithRealBundle(t)
	openReportBotShop(t, true)
	sendAsRunning(t)
	setTestAdmins(t, 5151)
	now := time.Now().UnixMilli()
	seedShopOrder(t, 4242, "approved", now)
	seedShopOrder(t, 4243, "awaiting_receipt", now)

	tb, calls := newScreenTgbot(t, false)
	tb.sendDailyShopReport()
	texts := sentTexts(calls())
	if len(texts) != 1 {
		t.Fatalf("reports = %v; want one message", texts)
	}
	if !strings.Contains(texts[0], "Daily shop report") {
		t.Fatalf("the summary has no title:\n%s", texts[0])
	}
	// The approved order carries its price into the revenue and the open one is
	// counted as waiting for its receipt.
	if !strings.Contains(texts[0], "100,000") {
		t.Fatalf("the summary does not carry the revenue:\n%s", texts[0])
	}
	if !strings.Contains(texts[0], "Waiting receipt: 1") {
		t.Fatalf("the summary does not count the receipt queue:\n%s", texts[0])
	}
	if !strings.Contains(joinedCalls(calls()), cbShopOrders) {
		t.Fatalf("the summary has no way to the pending orders:\n%s", joinedCalls(calls()))
	}

	tb, calls = newScreenTgbot(t, false)
	tb.sendDailyShopReport()
	if texts := sentTexts(calls()); len(texts) != 0 {
		t.Fatalf("a second run the same day sent %v; want nothing", texts)
	}
}

// A switched-off summary sends nothing at all, even at the configured hour.
func TestDailyShopReportStaysQuietWhenOff(t *testing.T) {
	localizeWithRealBundle(t)
	openReportBotShop(t, false)
	sendAsRunning(t)
	setTestAdmins(t, 5152)

	tb, calls := newScreenTgbot(t, false)
	tb.sendDailyShopReport()
	if texts := sentTexts(calls()); len(texts) != 0 {
		t.Fatalf("a switched-off summary sent %v; want nothing", texts)
	}
}
