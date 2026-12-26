package tgbot

import (
	"errors"
	"html"
	"strconv"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
)

// The wallet lets a buyer keep a prepaid balance with the shop: they charge it
// with a card-to-card receipt an admin approves once, and then pay orders from
// the balance without sending a photo every time. Both the charge and the
// purchase write a ledger line, so the balance always has a history behind it.
const (
	cbShopWallet       = "shop_wallet"
	cbShopWalletCharge = "shop_wallet_charge"
	cbShopWalletTopups = "shop_wallet_topups"
	// cbShopWalletPreset carries one of the saved quick amounts.
	cbShopWalletPreset = "shop_wallet_preset"

	shopStateWalletAmount = "awaiting_wallet_amount"

	shopCallbackTopupApprove = "wtopup_approve"
	shopCallbackTopupReject  = "wtopup_reject"
	shopCallbackWalletPay    = "shop_wallet_pay"
	shopCallbackWalletCancel = "shop_wallet_cancel"
)

// walletOpen reports whether the buyer may see and use the wallet at all.
func (t *Tgbot) walletOpen() bool {
	cfg, err := t.shopService.GetConfig()
	return err == nil && cfg.Enable && cfg.WalletEnable
}

// walletEntryLabel names one ledger line without leaking the internal kind.
func (t *Tgbot) walletEntryLabel(entry model.ShopWalletEntry) string {
	kind := t.I18nBot("tgbot.messages.walletKindTopup")
	switch entry.Kind {
	case model.ShopWalletOrder:
		kind = t.I18nBot("tgbot.messages.walletKindOrder")
	case model.ShopWalletRefund:
		kind = t.I18nBot("tgbot.messages.walletKindRefund")
	case model.ShopWalletCashback:
		kind = t.I18nBot("tgbot.messages.walletKindCashback")
	case model.ShopWalletTopupBonus:
		kind = t.I18nBot("tgbot.messages.walletKindTopupBonus")
	case model.ShopWalletReferralBonus:
		kind = t.I18nBot("tgbot.messages.walletKindReferralBonus")
	}
	return t.I18nBot("tgbot.messages.walletEntryRow",
		"Amount=="+formatShopPrice(entry.Amount),
		"Currency=="+t.I18nBot("tgbot.messages.shopCurrency"),
		"Kind=="+kind)
}

// screenWallet shows the balance and the few last reasons it changed.
func (t *Tgbot) screenWallet(chatID, userID int64) {
	cfg, err := t.shopService.GetConfig()
	if err != nil || !cfg.Enable || !cfg.WalletEnable {
		t.sendNotice(chatID, t.I18nBot("tgbot.messages.walletDisabled"))
		return
	}
	summary, err := t.shopService.Summary(userID)
	if err != nil {
		logger.Warning("tgbot: cannot read the wallet:", err)
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	currency := t.I18nBot("tgbot.messages.shopCurrency")
	body := t.I18nBot("tgbot.messages.walletBody",
		"Balance=="+formatShopPrice(summary.Balance),
		"Currency=="+currency)
	for _, entry := range summary.Entries {
		body += t.walletEntryLabel(entry)
	}
	// Two quick amounts share a row, so the wallet keeps the charge button and the
	// history visible without a column of nearly identical buttons.
	rows := make([][]telego.InlineKeyboardButton, 0, len(cfg.TopupPresets)/2+3)
	for index, preset := range cfg.TopupPresets {
		button := tu.InlineKeyboardButton(formatShopPrice(preset) + " " + currency).
			WithCallbackData(cbShopWalletPreset + " " + strconv.FormatInt(preset, 10))
		if index%2 == 0 {
			rows = append(rows, tu.InlineKeyboardRow(button))
		} else {
			rows[len(rows)-1] = append(rows[len(rows)-1], button)
		}
	}
	rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.walletCharge", cbShopWalletCharge)))
	if row := t.shopSupportRow(cfg.SupportLink); row != nil {
		rows = append(rows, row)
	}
	if t.shopEnabled() {
		rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shop", cbShop)))
	}
	t.renderScreen(chatID, t.newScreen("shop", body, rows...))
}

// askWalletAmount starts the charge: the buyer types the amount, then sends the
// transfer photo.
func (t *Tgbot) askWalletAmount(actor chatUser) {
	cfg, err := t.shopService.GetConfig()
	if err != nil || !cfg.Enable || !cfg.WalletEnable {
		t.sendNotice(actor.chatID, t.I18nBot("tgbot.messages.walletDisabled"))
		return
	}
	// A receipt photo completes an awaiting order before the wallet wizard would
	// read the next text, so the wizard waits until that order is settled.
	if order, err := t.shopService.OpenOrder(actor.userID); err == nil && order != nil && order.Status == model.ShopOrderAwaitingReceipt {
		userStateMgr.clear(actor)
		t.sendNotice(actor.chatID, t.I18nBot("tgbot.messages.shopOrderExists"))
		return
	}
	userStateMgr.set(actor, shopStateWalletAmount)
	currency := t.I18nBot("tgbot.messages.shopCurrency")
	prompt := t.I18nBot("tgbot.messages.walletAskAmount",
		"Min=="+formatShopPrice(cfg.MinTopup),
		"Currency=="+currency)
	// A deposit bonus is worth mentioning where the amount is typed, otherwise a
	// buyer has no way to know a larger deposit pays more.
	if cfg.TopupBonusPercent > 0 {
		if cfg.TopupBonusMin > 0 {
			prompt += t.I18nBot("tgbot.messages.walletBonusHint",
				"Min=="+formatShopPrice(cfg.TopupBonusMin),
				"Percent=="+strconv.Itoa(cfg.TopupBonusPercent),
				"Currency=="+currency)
		} else {
			prompt += t.I18nBot("tgbot.messages.walletBonusHintAll",
				"Percent=="+strconv.Itoa(cfg.TopupBonusPercent))
		}
		if cfg.TopupBonusMax > 0 {
			prompt += t.I18nBot("tgbot.messages.walletBonusHintCap",
				"Max=="+formatShopPrice(cfg.TopupBonusMax),
				"Currency=="+currency)
		}
	}
	t.renderScreen(actor.chatID, t.newScreen("shop", prompt,
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.cancel", cbShopWallet))))
}

// saveWalletAmount reads the typed amount and opens the charge request.
func (t *Tgbot) saveWalletAmount(message *telego.Message, actor chatUser) {
	value := strings.NewReplacer(",", "", " ", "", "٬", "", "،", "").Replace(strings.TrimSpace(message.Text))
	amount, err := strconv.ParseInt(value, 10, 64)
	if err != nil || amount <= 0 {
		t.deleteIncoming(message)
		t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.messages.walletInvalidAmount"))
		return
	}
	userStateMgr.clear(actor)
	t.deleteIncoming(message)
	t.startWalletTopup(message.Chat.ID, actor.userID, amount)
}

// startWalletTopup opens a charge for a fixed amount, whether the buyer typed it
// or tapped a quick button, and asks for the receipt. Each failure names its
// reason, because a saved button may outlive the settings that made it valid.
func (t *Tgbot) startWalletTopup(chatID, userID, amount int64) {
	topup, err := t.shopService.CreateTopup(userID, amount)
	switch {
	case errors.Is(err, service.ErrShopTopupAmount):
		t.sendNotice(chatID, t.I18nBot("tgbot.messages.walletInvalidAmount"))
	case errors.Is(err, service.ErrShopTopupOpen):
		t.sendNotice(chatID, t.I18nBot("tgbot.messages.walletTopupExists"))
	case errors.Is(err, service.ErrShopOrderPending):
		t.sendNotice(chatID, t.I18nBot("tgbot.messages.shopOrderExists"))
	case errors.Is(err, service.ErrShopWalletDisabled):
		t.sendNotice(chatID, t.I18nBot("tgbot.messages.walletDisabled"))
	case errors.Is(err, service.ErrShopBuyerBlocked):
		t.sendNotice(chatID, t.I18nBot("tgbot.messages.shopBuyerBlocked"))
	case err != nil:
		logger.Warning("tgbot: cannot open a wallet top-up:", err)
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
	default:
		t.sendWalletReceiptPrompt(chatID, topup)
	}
}

// shopWalletPreset starts a charge for one of the quick amounts. The amount is
// checked against the saved presets, so a stale button or a hand-made callback
// cannot open a sum the owner never offered.
func (t *Tgbot) shopWalletPreset(chatID, userID, amount int64, callbackID string) {
	cfg, err := t.shopService.GetConfig()
	if err != nil || !cfg.Enable || !cfg.WalletEnable {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.walletDisabled"))
		return
	}
	allowed := false
	for _, preset := range cfg.TopupPresets {
		if preset == amount {
			allowed = true
			break
		}
	}
	if !allowed {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.walletInvalidAmount"))
		return
	}
	t.answerSilent(callbackID)
	userStateMgr.clear(chatUser{chatID: chatID, userID: userID})
	t.startWalletTopup(chatID, userID, amount)
}

// sendWalletReceiptPrompt shows where to transfer and asks for the photo.
func (t *Tgbot) sendWalletReceiptPrompt(chatID int64, topup *model.ShopTopup) {
	cfg, err := t.shopService.GetConfig()
	if err != nil {
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	body := t.I18nBot("tgbot.messages.walletReceiptPrompt",
		"Topup=="+strconv.Itoa(topup.Id),
		"Amount=="+formatShopPrice(topup.Amount),
		"Currency=="+t.I18nBot("tgbot.messages.shopCurrency"),
		"Card=="+html.EscapeString(cfg.CardNumber),
		"Holder=="+html.EscapeString(cfg.CardHolder))
	// The same note the checkout shows, because the transfer is the same one.
	if cfg.PaymentNote != "" {
		body += t.I18nBot("tgbot.messages.shopPaymentNote", "Note=="+cfg.PaymentNote)
	}
	t.renderScreen(chatID, t.newScreen("shop", body,
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.cancel", shopCallbackWalletCancel)),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.wallet", cbShopWallet))))
}

// cancelWalletTopup withdraws a request the buyer never paid for.
func (t *Tgbot) cancelWalletTopup(chatID, userID int64, callbackID string) {
	topup, err := t.shopService.OpenTopup(userID)
	if err != nil || topup == nil || topup.Status != model.ShopOrderAwaitingReceipt {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		t.screenWallet(chatID, userID)
		return
	}
	canceled, err := t.shopService.CancelTopup(topup.Id)
	if err != nil || !canceled {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		t.screenWallet(chatID, userID)
		return
	}
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.walletTopupCanceled"))
	t.screenWallet(chatID, userID)
}

// handleWalletReceipt stores the transfer photo of an open top-up. It reports
// false when the message is not such a photo.
func (t *Tgbot) handleWalletReceipt(message *telego.Message, actor chatUser) bool {
	if len(message.Photo) == 0 || message.From == nil || checkAdmin(message.From.ID) {
		return false
	}
	topup, err := t.shopService.OpenTopup(actor.userID)
	if err != nil || topup == nil || topup.Status != model.ShopOrderAwaitingReceipt {
		return false
	}
	// Telegram orders sizes smallest to largest; the last is the best copy.
	fileID := message.Photo[len(message.Photo)-1].FileID
	updated, err := t.shopService.AttachTopupReceipt(topup.Id, fileID)
	if err != nil {
		logger.Warning("tgbot: cannot attach a wallet receipt:", err)
		t.sendNoticeNoKeyboard(message.Chat.ID, t.I18nBot("tgbot.answers.errorOperation"))
		return true
	}
	t.deleteIncoming(message)
	t.notifyAdminsTopup(updated)
	body := t.I18nBot("tgbot.messages.walletTopupReceived",
		"Topup=="+strconv.Itoa(updated.Id),
		"Amount=="+formatShopPrice(updated.Amount),
		"Currency=="+t.I18nBot("tgbot.messages.shopCurrency"))
	t.renderScreen(message.Chat.ID, t.newScreen("shop", body,
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.wallet", cbShopWallet))))
	return true
}

// notifyAdminsTopup posts the charge request with its approve and reject buttons,
// carrying the buyer's transfer photo as the message media.
func (t *Tgbot) notifyAdminsTopup(topup *model.ShopTopup) {
	id := strconv.Itoa(topup.Id)
	markup := tu.InlineKeyboard(tu.InlineKeyboardRow(
		tu.InlineKeyboardButton(t.I18nBot("tgbot.buttons.shopApprove")+" #"+id).
			WithCallbackData(shopCallbackTopupApprove+" "+id),
		tu.InlineKeyboardButton(t.I18nBot("tgbot.buttons.shopReject")+" #"+id).
			WithCallbackData(shopCallbackTopupReject+" "+id),
	))
	body := t.I18nBot("tgbot.messages.walletTopupAdmin",
		"Topup=="+id,
		"User=="+strconv.FormatInt(topup.TgUserID, 10),
		"Amount=="+formatShopPrice(topup.Amount),
		"Currency=="+t.I18nBot("tgbot.messages.shopCurrency"))
	if topup.ReceiptFileID != "" {
		t.SendPhotoToTgbotAdmins(topup.ReceiptFileID, body, markup)
		return
	}
	t.SendMsgToTgbotAdmins(body, markup)
}

// approveTopup credits the wallet through the same service the panel uses.
func (t *Tgbot) approveTopup(chatID int64, topupID int, callbackID string) {
	topup, balance, err := t.shopService.ApproveTopup(topupID)
	if err != nil {
		reason := t.I18nBot("tgbot.answers.errorOperation")
		if errors.Is(err, service.ErrShopTopupNotPending) {
			reason = t.I18nBot("tgbot.messages.walletTopupAlreadyHandled")
		}
		logger.Warning("tgbot: cannot approve wallet top-up", topupID, ":", err)
		t.sendCallbackAnswerTgBot(callbackID, reason)
		t.screenShopTopups(chatID)
		return
	}
	notice := t.I18nBot("tgbot.messages.walletTopupApprovedUser",
		"Amount=="+formatShopPrice(topup.Amount),
		"Balance=="+formatShopPrice(balance),
		"Currency=="+t.I18nBot("tgbot.messages.shopCurrency"))
	if topup.Bonus > 0 {
		notice += t.I18nBot("tgbot.messages.walletTopupBonus",
			"Bonus=="+formatShopPrice(topup.Bonus),
			"Currency=="+t.I18nBot("tgbot.messages.shopCurrency"))
	}
	t.SendMsgToTgbot(topup.TgUserID, notice)
	t.sendCallbackAnswerTgBot(callbackID,
		t.I18nBot("tgbot.answers.shopApproved", "Order=="+strconv.Itoa(topup.Id)))
	t.screenShopTopups(chatID)
}

// rejectTopup refuses a charge and tells the buyer, without moving money.
func (t *Tgbot) rejectTopup(chatID int64, topupID int, callbackID string) {
	topup, err := t.shopService.GetTopup(topupID)
	rejected, rejectErr := t.shopService.RejectTopup(topupID)
	if rejectErr != nil || !rejected {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		t.screenShopTopups(chatID)
		return
	}
	if err == nil && topup != nil {
		t.SendMsgToTgbot(topup.TgUserID, t.I18nBot("tgbot.messages.walletTopupRejectedUser",
			"Topup=="+strconv.Itoa(topup.Id)))
	}
	t.sendCallbackAnswerTgBot(callbackID,
		t.I18nBot("tgbot.answers.shopRejected", "Order=="+strconv.Itoa(topupID)))
	t.screenShopTopups(chatID)
}

// screenShopTopups is the admin's queue of wallet charge requests.
func (t *Tgbot) screenShopTopups(chatID int64) {
	topups, err := t.shopService.PendingTopups()
	if err != nil {
		logger.Warning("tgbot: cannot read the wallet top-ups:", err)
	}
	var body strings.Builder
	if len(topups) == 0 {
		body.WriteString(t.I18nBot("tgbot.messages.walletNoTopups"))
	} else {
		body.WriteString(t.I18nBot("tgbot.messages.walletTopupPendingCount",
			"Count=="+strconv.Itoa(len(topups))))
		body.WriteString("\r\n")
		for _, topup := range topups {
			body.WriteString(t.I18nBot("tgbot.messages.walletTopupRow",
				"Topup=="+strconv.Itoa(topup.Id),
				"User=="+strconv.FormatInt(topup.TgUserID, 10),
				"Amount=="+formatShopPrice(topup.Amount),
				"Currency=="+t.I18nBot("tgbot.messages.shopCurrency")))
		}
	}
	rows := make([][]telego.InlineKeyboardButton, 0, len(topups)+1)
	for _, topup := range topups {
		id := strconv.Itoa(topup.Id)
		rows = append(rows, tu.InlineKeyboardRow(
			tu.InlineKeyboardButton(t.I18nBot("tgbot.buttons.shopApprove")+" #"+id).
				WithCallbackData(shopCallbackTopupApprove+" "+id),
			tu.InlineKeyboardButton(t.I18nBot("tgbot.buttons.shopReject")+" #"+id).
				WithCallbackData(shopCallbackTopupReject+" "+id),
		))
	}
	rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopSettings", cbShopSettings)))
	t.renderScreen(chatID, t.newScreen("shopOrders", body.String(), rows...))
}

// walletPayRow offers a wallet payment when the buyer can afford the plan; the
// button carries the plan, and the debit happens only when it is pressed. The
// price is the one after any coupon, so the button appears only when the balance
// really covers this order.
func (t *Tgbot) walletPayRow(userID int64, plan service.ShopPlan, price int64) [][]telego.InlineKeyboardButton {
	cfg, err := t.shopService.GetConfig()
	if err != nil || !cfg.Enable || !cfg.WalletEnable {
		return nil
	}
	balance, err := t.shopService.WalletBalance(userID)
	if err != nil || balance < price {
		return nil
	}
	return [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.walletPay", t.encodeQuery(shopCallbackWalletPay+" "+plan.Id))),
	}
}

// shopWalletPay buys the plan from the balance and hands the order to the admins,
// who deliver it through the same approve path as a receipt order.
func (t *Tgbot) shopWalletPay(chatID, userID int64, planID, callbackID string) {
	cfg, plan, ok := t.shopPlan(planID)
	if !ok {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopDisabled"))
		return
	}
	if !cfg.WalletEnable {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.walletDisabled"))
		return
	}
	if !t.requireShopChannel(chatID, userID, callbackID) {
		return
	}
	order, err := t.shopService.PayOrderFromWalletWithDiscount(userID, plan, cfg.InboundIds, shopDiscountCodeOf(userID))
	switch {
	case errors.Is(err, service.ErrShopInsufficientBalance):
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.walletInsufficient"))
		t.screenWallet(chatID, userID)
		return
	case errors.Is(err, service.ErrShopOrderPending):
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopOrderExists"))
		return
	case errors.Is(err, service.ErrShopBuyerBlocked):
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopBuyerBlocked"))
		return
	case errors.Is(err, service.ErrShopOutOfStock):
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopSoldOut"))
		t.screenShop(chatID)
		return
	case errors.Is(err, service.ErrShopPerBuyerLimit):
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopPerBuyerLimit"))
		return
	case err != nil:
		if reason, discountErr := t.shopDiscountFailure(err); discountErr {
			shopDiscountCodeClear(userID)
			t.sendCallbackAnswerTgBot(callbackID, reason)
			return
		}
		logger.Warning("tgbot: cannot pay a shop order from the wallet:", err)
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	shopDiscountCodeClear(userID)
	if t.autoDeliverWalletOrder(order) {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.successfulOperation"))
		return
	}
	t.notifyAdminsWalletOrder(order)
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.successfulOperation"))
	t.renderScreen(chatID, t.newScreen("shop", t.I18nBot("tgbot.messages.walletOrderPaid",
		"Order=="+strconv.Itoa(order.Id),
		"Price=="+formatShopPrice(order.Price),
		"Currency=="+t.I18nBot("tgbot.messages.shopCurrency")),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopMyOrders", cbShopOrders)),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.wallet", cbShopWallet))))
}

// autoDeliverWalletOrder delivers a balance-paid order when the admin asked for
// it, because the money is already in. It reports whether it handled the screen;
// a delivery problem leaves the order in the admin queue instead of losing it.
func (t *Tgbot) autoDeliverWalletOrder(order *model.ShopOrder) bool {
	cfg, err := t.shopService.GetConfig()
	if err != nil || !cfg.WalletAutoDeliver {
		return false
	}
	approved, err := t.shopService.ApproveOrder(order.Id)
	if err != nil {
		logger.Warning("tgbot: automatic delivery of wallet order", order.Id, "failed:", err)
		return false
	}
	NotifyShopLowStock(approved.PlanId)
	t.deliverShopOrder(approved)
	t.notifyReferralPaid(approved)
	t.renderScreen(approved.TgUserID, t.newScreen("shop",
		t.I18nBot("tgbot.messages.walletOrderDelivered",
			"Order=="+strconv.Itoa(approved.Id),
			"Price=="+formatShopPrice(approved.Price),
			"Currency=="+t.I18nBot("tgbot.messages.shopCurrency")),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopMyOrders", cbShopOrders)),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.wallet", cbShopWallet))))
	return true
}

// notifyAdminsWalletOrder posts a paid order; there is no receipt to approve, so
// the message says the buyer already paid from the balance.
func (t *Tgbot) notifyAdminsWalletOrder(order *model.ShopOrder) {
	id := strconv.Itoa(order.Id)
	markup := tu.InlineKeyboard(tu.InlineKeyboardRow(
		tu.InlineKeyboardButton(t.I18nBot("tgbot.buttons.shopApprove")+" #"+id).
			WithCallbackData(shopCallbackApprove+" "+id),
		tu.InlineKeyboardButton(t.I18nBot("tgbot.buttons.shopReject")+" #"+id).
			WithCallbackData(shopCallbackReject+" "+id),
	))
	body := t.I18nBot("tgbot.messages.walletNewOrderAdmin",
		"Order=="+id,
		"User=="+strconv.FormatInt(order.TgUserID, 10),
		"Title=="+order.PlanTitle,
		"Traffic=="+strconv.FormatInt(order.TrafficGB, 10),
		"Days=="+strconv.Itoa(order.Days),
		"Price=="+formatShopPrice(order.Price),
		"Currency=="+t.I18nBot("tgbot.messages.shopCurrency"))
	t.SendMsgToTgbotAdmins(body, markup)
}

// splitTopupCallback splits "wtopup_approve <id>".
func splitTopupCallback(data string) (action string, id int, ok bool) {
	for _, candidate := range []string{shopCallbackTopupApprove, shopCallbackTopupReject} {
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

// NotifyWalletTopupApproved tells the buyer their charge landed, when the panel
// approves it instead of the bot.
func NotifyWalletTopupApproved(topup *model.ShopTopup, balance int64) {
	if topup == nil {
		return
	}
	t := new(Tgbot)
	notice := t.I18nBot("tgbot.messages.walletTopupApprovedUser",
		"Amount=="+formatShopPrice(topup.Amount),
		"Balance=="+formatShopPrice(balance),
		"Currency=="+t.I18nBot("tgbot.messages.shopCurrency"))
	if topup.Bonus > 0 {
		notice += t.I18nBot("tgbot.messages.walletTopupBonus",
			"Bonus=="+formatShopPrice(topup.Bonus),
			"Currency=="+t.I18nBot("tgbot.messages.shopCurrency"))
	}
	t.SendMsgToTgbot(topup.TgUserID, notice)
}

// NotifyWalletTopupRejected tells the buyer a charge was refused from the panel.
func NotifyWalletTopupRejected(topup *model.ShopTopup) {
	if topup == nil {
		return
	}
	t := new(Tgbot)
	t.SendMsgToTgbot(topup.TgUserID, t.I18nBot("tgbot.messages.walletTopupRejectedUser",
		"Topup=="+strconv.Itoa(topup.Id)))
}

// walletButtonRow is the menu row a buyer sees when the wallet is open.
func (t *Tgbot) walletButtonRow() [][]telego.InlineKeyboardButton {
	if !t.walletOpen() {
		return nil
	}
	return [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.wallet", cbShopWallet)),
	}
}
