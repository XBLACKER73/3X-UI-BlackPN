package tgbot

import (
	"context"
	"strconv"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"

	tu "github.com/mymmrac/telego/telegoutil"
)

// cbShopFeedbackUp and cbShopFeedbackDown carry the buyer's one-word answer with
// the order id.
const (
	cbShopFeedbackUp   = "shop_fb_up"
	cbShopFeedbackDown = "shop_fb_down"
)

// watchShopFeedback asks buyers how their purchase went. It ticks hourly and
// waits a few minutes after start, so a restart does not fire a burst; the
// service claims each order, so no buyer is asked twice.
func (t *Tgbot) watchShopFeedback(ctx context.Context) {
	defer botWG.Done()
	first := time.NewTimer(5 * time.Minute)
	defer first.Stop()
	select {
	case <-ctx.Done():
		return
	case <-first.C:
		t.askShopFeedback()
	}
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			t.askShopFeedback()
		}
	}
}

// askShopFeedback sends one tap question per delivered order that is due. The
// claim already happened, so a failed send loses that question rather than
// repeating it on every tick.
func (t *Tgbot) askShopFeedback() {
	prompts, err := t.shopService.ClaimFeedbackPrompts(time.Now())
	if err != nil {
		logger.Warning("tgbot: cannot claim the shop feedback prompts:", err)
		return
	}
	for _, order := range prompts {
		id := strconv.Itoa(order.Id)
		t.SendMsgToTgbot(order.TgUserID,
			t.I18nBot("tgbot.messages.shopFeedbackAsk",
				"Order=="+id,
				"Title=="+order.PlanTitle),
			tu.InlineKeyboard(
				tu.InlineKeyboardRow(
					tu.InlineKeyboardButton(t.I18nBot("tgbot.buttons.shopFeedbackUp")).
						WithCallbackData(cbShopFeedbackUp+" "+id),
					tu.InlineKeyboardButton(t.I18nBot("tgbot.buttons.shopFeedbackDown")).
						WithCallbackData(cbShopFeedbackDown+" "+id),
				)))
	}
}

// rateShopOrder records one tap and tells the admins, so a bad purchase gets a
// follow-up while it is still fresh.
func (t *Tgbot) rateShopOrder(chatID, userID int64, orderID int, rating, callbackID string) {
	order, err := t.shopService.GetOrder(orderID)
	if err != nil {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	rated, err := t.shopService.RateShopOrder(orderID, userID, rating)
	if err != nil || !rated {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopFeedbackAlready"))
		return
	}
	t.answerSilent(callbackID)
	t.sendNotice(chatID, t.I18nBot("tgbot.messages.shopFeedbackThanks"))
	label := "tgbot.buttons.shopFeedbackUp"
	if rating == model.ShopFeedbackDown {
		label = "tgbot.buttons.shopFeedbackDown"
	}
	t.SendMsgToTgbotAdmins(t.I18nBot("tgbot.messages.shopFeedbackAdmin",
		"Order=="+strconv.Itoa(order.Id),
		"Title=="+order.PlanTitle,
		"User=="+strconv.FormatInt(order.TgUserID, 10),
		"Rating=="+t.I18nBot(label)))
}
