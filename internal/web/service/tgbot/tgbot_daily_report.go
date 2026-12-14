package tgbot

import (
	"context"
	"strconv"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/logger"

	tu "github.com/mymmrac/telego/telegoutil"
)

// watchDailyReport sends the admins one shop summary a day. It ticks hourly and
// waits a few minutes after start, so a restart does not fire a burst, while a
// bot that was down at the configured hour still catches up the same day.
func (t *Tgbot) watchDailyReport(ctx context.Context) {
	defer botWG.Done()
	first := time.NewTimer(3 * time.Minute)
	defer first.Stop()
	select {
	case <-ctx.Done():
		return
	case <-first.C:
		t.sendDailyShopReport()
	}
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			t.sendDailyShopReport()
		}
	}
}

// sendDailyShopReport sends the summary when the service says this caller owns
// today's send, so the hourly tick cannot repeat it.
func (t *Tgbot) sendDailyShopReport() {
	now := time.Now()
	claimed, err := t.shopService.ClaimDailyReport(now)
	if err != nil {
		logger.Warning("tgbot: cannot claim the daily shop report:", err)
		return
	}
	if !claimed {
		return
	}
	report, err := t.shopService.DailyReport(now)
	if err != nil {
		logger.Warning("tgbot: cannot build the daily shop report:", err)
		return
	}
	body := t.I18nBot("tgbot.messages.shopDailyReport",
		"Orders=="+strconv.FormatInt(report.Orders, 10),
		"Approved=="+strconv.FormatInt(report.Approved, 10),
		"Revenue=="+formatShopPrice(report.Revenue),
		"Currency=="+t.I18nBot("tgbot.messages.shopCurrency"),
		"Awaiting=="+strconv.FormatInt(report.Awaiting, 10),
		"Pending=="+strconv.FormatInt(report.Pending, 10),
		"Topups=="+strconv.FormatInt(report.Topups, 10),
		"LowStock=="+strconv.Itoa(report.LowStock))
	t.SendMsgToTgbotAdmins(body, tu.InlineKeyboard(
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopOrdersOpen", cbShopOrders))))
}
