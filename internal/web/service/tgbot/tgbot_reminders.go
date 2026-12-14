package tgbot

import (
	"context"
	"html"
	"strconv"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/util/common"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
)

const shopReminderDayMillis = int64(24 * 60 * 60 * 1000)

// watchShopReminders warns buyers whose config is nearly used up or close to
// expiring. It runs beside the poll loop and stops with it; the first scan waits
// a couple of minutes so a restart does not delay a notice by a whole hour.
func (t *Tgbot) watchShopReminders(ctx context.Context) {
	defer botWG.Done()
	first := time.NewTimer(2 * time.Minute)
	defer first.Stop()
	select {
	case <-ctx.Done():
		return
	case <-first.C:
		t.sendShopReminders()
	}
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			t.sendShopReminders()
		}
	}
}

// sendShopReminders is one scan. Each notice is claimed before it is sent, so a
// second tick and a second panel process cannot double a message.
func (t *Tgbot) sendShopReminders() {
	cfg, err := t.shopService.GetConfig()
	if err != nil || !cfg.ReminderEnable {
		return
	}
	targets, err := t.shopService.ReminderTargets()
	if err != nil {
		logger.Warning("tgbot: cannot read the configs to remind:", err)
		return
	}
	now := time.Now().UnixMilli()
	for _, target := range targets {
		t.remindOne(target, cfg, now)
	}
}

// remindOne handles the two thresholds of a single config independently: a
// buyer can be warned about traffic, about expiry, or about both.
func (t *Tgbot) remindOne(target service.ShopReminderTarget, cfg *service.ShopConfig, now int64) {
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopMyOrders", cbShopOrders)),
	}
	if cfg.ReminderTrafficPercent > 0 && target.TotalGB > 0 {
		remaining := target.TotalGB - target.UsedBytes
		if remaining < 0 {
			remaining = 0
		}
		usedPercent := int((target.TotalGB - remaining) * 100 / target.TotalGB)
		if usedPercent >= 100-cfg.ReminderTrafficPercent {
			// The cap and the expiry name the period; a renewal changes them and
			// therefore arms a fresh reminder for the new term.
			signature := strconv.FormatInt(target.TotalGB, 10) + ":" +
				strconv.FormatInt(target.ExpiryTime, 10)
			if ok, err := t.shopService.ClaimShopReminder(target.Email,
				service.ShopReminderTraffic, signature); err == nil && ok {
				t.sendShopReminder(target.TgUserID, t.I18nBot("tgbot.messages.shopReminderTraffic",
					"Email=="+html.EscapeString(target.Email),
					"Remaining=="+common.FormatTraffic(remaining),
					"Percent=="+strconv.Itoa(usedPercent)), rows)
			}
		}
	}
	if cfg.ReminderExpiryDays > 0 && target.ExpiryTime > 0 {
		left := target.ExpiryTime - now
		if left > 0 && left <= int64(cfg.ReminderExpiryDays)*shopReminderDayMillis {
			signature := strconv.FormatInt(target.ExpiryTime, 10)
			if ok, err := t.shopService.ClaimShopReminder(target.Email,
				service.ShopReminderExpiry, signature); err == nil && ok {
				t.sendShopReminder(target.TgUserID, t.I18nBot("tgbot.messages.shopReminderExpiry",
					"Email=="+html.EscapeString(target.Email),
					"Date=="+time.UnixMilli(target.ExpiryTime).Format("2006-01-02"),
					"Days=="+strconv.Itoa(cfg.ReminderExpiryDays)), rows)
			}
		}
	}
}

// sendShopReminder posts one notice with the buyer's way into their orders, so
// the renewal is one tap away. It does not reuse the tracked screen, because a
// notice must not replace whatever the buyer is looking at.
func (t *Tgbot) sendShopReminder(chatID int64, text string, rows [][]telego.InlineKeyboardButton) {
	if liveBot() == nil || text == "" || chatID <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := liveBot().SendMessage(ctx, &telego.SendMessageParams{
		ChatID:          tu.ID(chatID),
		MessageThreadID: adminTopic(chatID),
		Text:            text,
		ParseMode:       "HTML",
		ReplyMarkup:     tu.InlineKeyboard(rows...),
	})
	if err != nil {
		logger.Warning("tgbot: cannot send a shop reminder:", err)
	}
}

// watchUnpaidOrders expires abandoned checkouts and reminds the buyers who have
// not sent a receipt yet. It runs beside the poll loop and stops with it. The
// intervals are measured in minutes, so a few minutes between scans is close
// enough, and the first scan waits so a restart does not open with a burst.
func (t *Tgbot) watchUnpaidOrders(ctx context.Context) {
	defer botWG.Done()
	first := time.NewTimer(2 * time.Minute)
	defer first.Stop()
	select {
	case <-ctx.Done():
		return
	case <-first.C:
		t.sweepShopOrders()
	}
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			t.sweepShopOrders()
		}
	}
}

// sweepShopOrders expires first and reminds afterwards, so an order that reached
// its timeout is told it expired rather than nudged to pay.
func (t *Tgbot) sweepShopOrders() {
	t.expireUnpaidOrders()
	t.nudgeUnpaidOrders()
}

// expireUnpaidOrders is one scan: the service cancels the stale rows and each
// buyer is told why, with a way back into the shop to start again.
func (t *Tgbot) expireUnpaidOrders() {
	canceled, err := t.shopService.ExpireUnpaidOrders(time.Now())
	if err != nil {
		logger.Warning("tgbot: cannot expire unpaid shop orders:", err)
		return
	}
	if len(canceled) == 0 {
		return
	}
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shop", cbShop)),
	}
	for _, order := range canceled {
		t.sendShopReminder(order.TgUserID, t.I18nBot("tgbot.messages.shopOrderExpired",
			"Order=="+strconv.Itoa(order.Id),
			"Title=="+html.EscapeString(order.PlanTitle)), rows)
	}
}

// nudgeUnpaidOrders reminds a buyer whose checkout still waits for its receipt.
// The service claims each row first, so a second tick or a second panel process
// cannot send the same reminder twice.
func (t *Tgbot) nudgeUnpaidOrders() {
	cfg, err := t.shopService.GetConfig()
	if err != nil || cfg.ReceiptNudgeMinutes <= 0 {
		return
	}
	stalled, err := t.shopService.NudgeUnpaidOrders(time.Now())
	if err != nil {
		logger.Warning("tgbot: cannot nudge unpaid shop orders:", err)
		return
	}
	if len(stalled) == 0 {
		return
	}
	currency := t.I18nBot("tgbot.messages.shopCurrency")
	card := html.EscapeString(cfg.CardNumber)
	holder := html.EscapeString(cfg.CardHolder)
	for _, order := range stalled {
		t.sendShopReminder(order.TgUserID, t.I18nBot("tgbot.messages.shopOrderReceiptNudge",
			"Order=="+strconv.Itoa(order.Id),
			"Title=="+html.EscapeString(order.PlanTitle),
			"Price=="+formatShopPrice(order.Price),
			"Currency=="+currency,
			"Card=="+card,
			"Holder=="+holder),
			[][]telego.InlineKeyboardButton{
				tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopMyOrders", cbShopOrders)),
			})
	}
}
