package tgbot

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
)

// Coupons and the blocklist are the shop's promotion controls. The panel edits
// the same rows; the bot offers the quick operations an admin reaches for, with
// the same validation and the same counters.
const (
	cbShopDiscounts = "shop_discounts"
	cbShopBlocked   = "shop_blocked"

	shopCallbackDiscountNew     = "shopdis_new"
	shopCallbackDiscountEdit    = "shopdis_edit"
	shopCallbackDiscountToggle  = "shopdis_toggle"
	shopCallbackDiscountDelete  = "shopdis_delete"
	shopCallbackDiscountConfirm = "shopdis_confirm"
	shopCallbackBlockAdd        = "shopblk_add"
	shopCallbackBlockRemove     = "shopblk_rm"

	shopStateDiscountNew  = "awaiting_shop_discount_new"
	shopStateDiscountEdit = "awaiting_shop_discount_edit:"
	shopStateBlock        = "awaiting_shop_block"
)

// discountValueLabel renders the coupon as an admin reads it: a percentage or
// an amount, followed by its scope when it is narrowed.
func (t *Tgbot) discountValueLabel(discount model.ShopDiscount) string {
	if discount.Kind == model.ShopDiscountAmount {
		return formatShopPrice(discount.Value) + " " + t.I18nBot("tgbot.messages.shopCurrency")
	}
	return strconv.FormatInt(discount.Value, 10) + "%"
}

// screenShopDiscounts lists every coupon with its one-tap controls.
func (t *Tgbot) screenShopDiscounts(chatID int64) {
	discounts, err := t.shopService.Discounts()
	if err != nil {
		logger.Warning("tgbot: cannot read the shop discounts:", err)
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	var body strings.Builder
	if len(discounts) == 0 {
		body.WriteString(t.I18nBot("tgbot.messages.shopDiscountNoCodes"))
	} else {
		body.WriteString(t.I18nBot("tgbot.messages.shopDiscountsBody", "Count=="+strconv.Itoa(len(discounts))))
		body.WriteString("\r\n\r\n")
		for _, discount := range discounts {
			status := t.I18nBot("tgbot.messages.shopDiscountStatusOn")
			if !discount.Enable {
				status = t.I18nBot("tgbot.messages.shopDiscountStatusOff")
			}
			max := t.I18nBot("tgbot.messages.shopDiscountUnlimited")
			if discount.MaxUses > 0 {
				max = strconv.Itoa(discount.MaxUses)
			}
			body.WriteString(t.I18nBot("tgbot.messages.shopDiscountRow",
				"Id=="+strconv.Itoa(discount.Id),
				"Code=="+discount.Code,
				"Value=="+t.discountValueLabel(discount),
				"Used=="+strconv.Itoa(discount.Used),
				"Max=="+max,
				"Status=="+status))
		}
	}
	rows := make([][]telego.InlineKeyboardButton, 0, len(discounts)+2)
	for _, discount := range discounts {
		id := strconv.Itoa(discount.Id)
		toggleKey := "tgbot.buttons.shopDiscountPause"
		if !discount.Enable {
			toggleKey = "tgbot.buttons.shopDiscountResume"
		}
		rows = append(rows, tu.InlineKeyboardRow(
			tu.InlineKeyboardButton("✏️ "+discount.Code).
				WithCallbackData(shopCallbackDiscountEdit+" "+id),
			t.btn(toggleKey, shopCallbackDiscountToggle+" "+id),
			t.btn("tgbot.buttons.shopDiscountDelete", shopCallbackDiscountConfirm+" "+id),
		))
	}
	rows = append(rows,
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopDiscountAdd", shopCallbackDiscountNew)),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.back", cbShopSettings)))
	t.renderScreen(chatID, t.newScreen("shopSettings", body.String(), rows...))
}

// screenShopBlocked lists the refused buyers with one unblock button each.
func (t *Tgbot) screenShopBlocked(chatID int64) {
	blocked, err := t.shopService.BlockedBuyers()
	if err != nil {
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	var body strings.Builder
	if len(blocked) == 0 {
		body.WriteString(t.I18nBot("tgbot.messages.shopBlockedNoBuyers"))
	} else {
		body.WriteString(t.I18nBot("tgbot.messages.shopBlockedBody", "Count=="+strconv.Itoa(len(blocked))))
		body.WriteString("\r\n\r\n")
		for _, id := range blocked {
			body.WriteString(t.I18nBot("tgbot.messages.shopBlockedRow",
				"User=="+strconv.FormatInt(id, 10)))
		}
	}
	rows := make([][]telego.InlineKeyboardButton, 0, len(blocked)+2)
	for _, id := range blocked {
		rows = append(rows, tu.InlineKeyboardRow(
			tu.InlineKeyboardButton("✅ "+strconv.FormatInt(id, 10)).
				WithCallbackData(shopCallbackBlockRemove+" "+strconv.FormatInt(id, 10))))
	}
	rows = append(rows,
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopBlockAdd", shopCallbackBlockAdd)),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.back", cbShopSettings)))
	t.renderScreen(chatID, t.newScreen("shopSettings", body.String(), rows...))
}

// askShopDiscountNew turns the admin's next message into a new coupon.
func (t *Tgbot) askShopDiscountNew(actor chatUser) {
	userStateMgr.set(actor, shopStateDiscountNew)
	t.renderScreen(actor.chatID, t.newScreen("shopSettings", t.I18nBot("tgbot.messages.shopAskDiscountNew"),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.back", cbShopDiscounts))))
}

// askShopDiscountEdit shows the current coupon and turns the next message into
// its replacement.
func (t *Tgbot) askShopDiscountEdit(actor chatUser, discountID int) {
	discount, err := t.shopService.GetDiscount(discountID)
	if err != nil {
		t.sendNotice(actor.chatID, t.I18nBot("tgbot.messages.shopDiscountNotFound"))
		t.screenShopDiscounts(actor.chatID)
		return
	}
	userStateMgr.set(actor, shopStateDiscountEdit+strconv.Itoa(discount.Id))
	body := t.I18nBot("tgbot.messages.shopAskDiscountEdit",
		"Code=="+discount.Code,
		"Value=="+t.discountValueLabel(*discount),
		"Max=="+strconv.Itoa(discount.MaxUses),
		"PerUser=="+strconv.Itoa(discount.PerUserMax))
	t.renderScreen(actor.chatID, t.newScreen("shopSettings", body,
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.back", cbShopDiscounts))))
}

// askShopBlock turns the admin's next message into one blocked Telegram id.
func (t *Tgbot) askShopBlock(actor chatUser) {
	userStateMgr.set(actor, shopStateBlock)
	t.renderScreen(actor.chatID, t.newScreen("shopSettings", t.I18nBot("tgbot.messages.shopAskBlock"),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.back", cbShopBlocked))))
}

// parseShopDiscountInput reads "CODE | PERCENT|AMOUNT | VALUE | MAX | PERUSER |
// MIN | DAYS"; the last four are optional and 0 means no cap.
func parseShopDiscountInput(raw string) (model.ShopDiscount, bool) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return model.ShopDiscount{}, false
	}
	fields := strings.FieldsFunc(text, func(r rune) bool { return r == '|' || r == '،' })
	cleaned := make([]string, 0, len(fields))
	for _, field := range fields {
		field = strings.TrimSpace(field)
		if field != "" {
			cleaned = append(cleaned, field)
		}
	}
	if len(cleaned) < 3 {
		return model.ShopDiscount{}, false
	}
	discount := model.ShopDiscount{
		Code:       cleaned[0],
		Kind:       model.ShopDiscountPercent,
		Enable:     true,
		PerUserMax: 1,
	}
	kind := strings.ToLower(strings.TrimSpace(cleaned[1]))
	switch kind {
	case "amount", "fixed", "a", "مبلغ", "تومان":
		discount.Kind = model.ShopDiscountAmount
	case "percent", "percentage", "p", "%", "درصد":
		discount.Kind = model.ShopDiscountPercent
	default:
		return model.ShopDiscount{}, false
	}
	value, err := strconv.ParseInt(strings.TrimSuffix(cleaned[2], "%"), 10, 64)
	if err != nil {
		return model.ShopDiscount{}, false
	}
	discount.Value = value
	if len(cleaned) > 3 {
		maxUses, err := strconv.Atoi(cleaned[3])
		if err != nil {
			return model.ShopDiscount{}, false
		}
		discount.MaxUses = maxUses
	}
	if len(cleaned) > 4 {
		perUser, err := strconv.Atoi(cleaned[4])
		if err != nil {
			return model.ShopDiscount{}, false
		}
		discount.PerUserMax = perUser
	}
	if len(cleaned) > 5 {
		minPrice, err := strconv.ParseInt(cleaned[5], 10, 64)
		if err != nil {
			return model.ShopDiscount{}, false
		}
		discount.MinPrice = minPrice
	}
	if len(cleaned) > 6 {
		days, err := strconv.Atoi(cleaned[6])
		if err != nil || days < 0 {
			return model.ShopDiscount{}, false
		}
		if days > 0 {
			discount.ExpiresAt = time.Now().UnixMilli() + int64(days)*24*60*60*1000
		}
	}
	return discount, true
}

// saveShopDiscountInput creates or replaces a coupon from the admin's message.
func (t *Tgbot) saveShopDiscountInput(message *telego.Message, actor chatUser, state string) {
	parsed, ok := parseShopDiscountInput(message.Text)
	if !ok {
		t.deleteIncoming(message)
		t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.messages.shopDiscountFormat"))
		return
	}
	if strings.HasPrefix(state, shopStateDiscountEdit) {
		id, err := strconv.Atoi(strings.TrimPrefix(state, shopStateDiscountEdit))
		if err != nil {
			userStateMgr.clear(actor)
			t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.answers.errorOperation"))
			return
		}
		existing, err := t.shopService.GetDiscount(id)
		if err != nil {
			userStateMgr.clear(actor)
			t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.messages.shopDiscountNotFound"))
			return
		}
		// An edit keeps the code, the switch, the scope and the counter; the
		// fields the admin typed replace the old ones, and an omitted cap means
		// no cap.
		parsed.Id = existing.Id
		parsed.Code = existing.Code
		parsed.Enable = existing.Enable
		parsed.Plans = existing.Plans
		parsed.Categories = existing.Categories
	}
	_, err := t.shopService.SaveDiscount(parsed)
	if err != nil {
		userStateMgr.clear(actor)
		t.deleteIncoming(message)
		t.sendNotice(message.Chat.ID, t.shopDiscountSaveErrorKey(err))
		t.screenShopDiscounts(message.Chat.ID)
		return
	}
	userStateMgr.clear(actor)
	t.deleteIncoming(message)
	t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.messages.shopDiscountSaved"))
	t.screenShopDiscounts(message.Chat.ID)
}

// shopDiscountSaveErrorKey names why a coupon could not be saved.
func (t *Tgbot) shopDiscountSaveErrorKey(err error) string {
	switch {
	case errors.Is(err, service.ErrShopDiscountKind):
		return t.I18nBot("tgbot.messages.shopDiscountKindInvalid")
	case errors.Is(err, service.ErrShopDiscountValue):
		return t.I18nBot("tgbot.messages.shopDiscountValueInvalid")
	case errors.Is(err, service.ErrShopDiscountExists):
		return t.I18nBot("tgbot.messages.shopDiscountExists")
	default:
		return t.I18nBot("tgbot.messages.shopInvalidValue")
	}
}

// saveShopBlockInput blocks one Telegram id typed by the admin.
func (t *Tgbot) saveShopBlockInput(message *telego.Message, actor chatUser) {
	id, err := strconv.ParseInt(strings.TrimSpace(message.Text), 10, 64)
	if err != nil || id <= 0 {
		t.deleteIncoming(message)
		t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.messages.shopBlockInvalid"))
		return
	}
	if err := t.shopService.BlockBuyer(id); err != nil {
		logger.Warning("tgbot: cannot block a buyer:", err)
		userStateMgr.clear(actor)
		t.deleteIncoming(message)
		t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	userStateMgr.clear(actor)
	t.deleteIncoming(message)
	t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.messages.shopBlockSaved"))
	t.screenShopBlocked(message.Chat.ID)
}

// toggleShopDiscount flips one coupon on or off without losing its counter.
func (t *Tgbot) toggleShopDiscount(chatID int64, discountID int, callbackID string) {
	discount, err := t.shopService.GetDiscount(discountID)
	if err != nil {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopDiscountNotFound"))
		t.screenShopDiscounts(chatID)
		return
	}
	if err := t.shopService.ToggleDiscount(discount.Id, !discount.Enable); err != nil {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopDiscountSaved"))
	t.screenShopDiscounts(chatID)
}

// confirmShopDiscountDelete asks before removing a coupon.
func (t *Tgbot) confirmShopDiscountDelete(chatID int64, discountID int, callbackID string) {
	discount, err := t.shopService.GetDiscount(discountID)
	if err != nil {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopDiscountNotFound"))
		t.screenShopDiscounts(chatID)
		return
	}
	body := t.I18nBot("tgbot.messages.shopDiscountDeleteAsk", "Code=="+discount.Code)
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(
			t.btn("tgbot.buttons.shopDiscountDeleteYes", shopCallbackDiscountDelete+" "+strconv.Itoa(discount.Id)),
			t.btn("tgbot.buttons.back", cbShopDiscounts),
		),
	}
	t.renderScreen(chatID, t.newScreen("shopSettings", body, rows...))
}

// deleteShopDiscount removes the coupon and redraws the list.
func (t *Tgbot) deleteShopDiscount(chatID int64, discountID int, callbackID string) {
	if err := t.shopService.DeleteDiscount(discountID); err != nil {
		if errors.Is(err, service.ErrShopDiscountNotFound) {
			t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopDiscountNotFound"))
		} else {
			t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		}
		t.screenShopDiscounts(chatID)
		return
	}
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopDiscountDeleted"))
	t.screenShopDiscounts(chatID)
}

// unblockShopBuyer removes one id from the blocklist.
func (t *Tgbot) unblockShopBuyer(chatID int64, tgUserID int64, callbackID string) {
	if err := t.shopService.UnblockBuyer(tgUserID); err != nil {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		t.screenShopBlocked(chatID)
		return
	}
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopBlockRemoved"))
	t.screenShopBlocked(chatID)
}

// NotifyShopLowStock tells the admins a limited plan is nearly sold out. The
// panel and the bot both call it after an approval, so the alert is sent once
// per approval whichever surface handled it.
func NotifyShopLowStock(planID string) {
	if strings.TrimSpace(planID) == "" {
		return
	}
	svc := new(service.ShopService)
	alert, err := svc.CheckStockAlert(planID)
	if err != nil || alert == nil {
		return
	}
	t := new(Tgbot)
	t.SendMsgToTgbotAdmins(t.I18nBot("tgbot.messages.shopLowStockAlert",
		"Title=="+alert.Title,
		"Remaining=="+strconv.Itoa(alert.Remaining),
		"Threshold=="+strconv.Itoa(alert.Threshold)))
}

// splitShopPromoCallback parses one coupon or blocklist callback into its action
// and numeric value.
func splitShopPromoCallback(data string) (action string, id int, ok bool) {
	for _, candidate := range []string{
		shopCallbackDiscountNew,
		shopCallbackDiscountEdit,
		shopCallbackDiscountToggle,
		shopCallbackDiscountDelete,
		shopCallbackDiscountConfirm,
		shopCallbackBlockAdd,
		shopCallbackBlockRemove,
	} {
		if data == candidate {
			return candidate, 0, true
		}
		rest, found := strings.CutPrefix(data, candidate+" ")
		if !found {
			continue
		}
		parsed, err := strconv.Atoi(strings.TrimSpace(rest))
		if err != nil || parsed <= 0 {
			return "", 0, false
		}
		return candidate, parsed, true
	}
	return "", 0, false
}

// handleShopPromoCallback routes the coupon and blocklist buttons. It returns
// false for any callback the promo screens do not own.
func (t *Tgbot) handleShopPromoCallback(chatID int64, actor chatUser, query *telego.CallbackQuery) bool {
	action, id, ok := splitShopPromoCallback(query.Data)
	if !ok {
		return false
	}
	switch action {
	case shopCallbackDiscountNew:
		t.answerSilent(query.ID)
		t.askShopDiscountNew(actor)
	case shopCallbackDiscountEdit:
		t.answerSilent(query.ID)
		t.askShopDiscountEdit(actor, id)
	case shopCallbackDiscountToggle:
		t.toggleShopDiscount(chatID, id, query.ID)
	case shopCallbackDiscountConfirm:
		t.answerSilent(query.ID)
		t.confirmShopDiscountDelete(chatID, id, query.ID)
	case shopCallbackDiscountDelete:
		t.deleteShopDiscount(chatID, id, query.ID)
	case shopCallbackBlockAdd:
		t.answerSilent(query.ID)
		t.askShopBlock(actor)
	case shopCallbackBlockRemove:
		t.unblockShopBuyer(chatID, int64(id), query.ID)
	}
	return true
}
