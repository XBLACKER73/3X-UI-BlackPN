package tgbot

import (
	"errors"
	"html"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
)

// Pay-as-you-go lets buyers pick traffic and days with a live quote; orders use
// the normal shop lifecycle, so discounts, the wallet and delivery keep working.
const (
	// cbShopPaygSettings opens the admin's pay-as-you-go settings screen.
	cbShopPaygSettings = "shop_payg"
	// cbPayg opens the buyer's intro/preset screen.
	cbPayg = "payg"
	// cbPaygBuilder opens the buyer's package builder.
	cbPaygBuilder = "payg_build"
	// cbPaygPreset is followed by the preset index.
	cbPaygPreset        = "payg_p"
	cbPaygGbMinus       = "payg_gb_minus"
	cbPaygGbPlus        = "payg_gb_plus"
	cbPaygDaysMinus     = "payg_days_minus"
	cbPaygDaysPlus      = "payg_days_plus"
	cbPaygTypeGb        = "payg_type_gb"
	cbPaygTypeDays      = "payg_type_days"
	cbPaygBuy           = "payg_buy"
	cbPaygWallet        = "payg_wallet"
	cbPaygDiscount      = "payg_discount"
	cbPaygDiscountClear = "payg_discount_clear"
	shopStatePaygGB     = "awaiting_payg_gb"
	shopStatePaygDays   = "awaiting_payg_days"
	shopStatePaygEdit   = "awaiting_shop_payg_edit:"
	paygAdminToggle     = "shop_payg_toggle"
	paygAdminEdit       = "shop_payg_edit_"
	paygFieldBase       = "base"
	paygFieldPerGB      = "gb"
	paygFieldPerDay     = "day"
	paygFieldRound      = "round"
	paygFieldMinGB      = "min_gb"
	paygFieldMaxGB      = "max_gb"
	paygFieldGBStep     = "gb_step"
	paygFieldMinDays    = "min_days"
	paygFieldMaxDays    = "max_days"
	paygFieldDayStep    = "day_step"
	paygFieldPerBuyer   = "per_buyer"
	paygFieldPresets    = "presets"
	paygFieldNote       = "note"
)

// paygPick is the draft traffic and duration a buyer is building, kept in memory
// like the coupon: a restart drops the draft and the buyer picks again.
type paygPick struct {
	GB   int64
	Days int
}

var paygPicks = struct {
	sync.Mutex
	picks map[int64]paygPick
}{picks: map[int64]paygPick{}}

func paygPickSet(userID int64, gb int64, days int) {
	paygPicks.Lock()
	defer paygPicks.Unlock()
	paygPicks.picks[userID] = paygPick{GB: gb, Days: days}
}

func paygPickRaw(userID int64) (paygPick, bool) {
	paygPicks.Lock()
	defer paygPicks.Unlock()
	pick, ok := paygPicks.picks[userID]
	return pick, ok
}

// paygClampGB keeps a traffic value inside the owner's range.
func paygClampGB(minGB, maxGB, gb int64) int64 {
	if gb < minGB {
		return minGB
	}
	if gb > maxGB {
		return maxGB
	}
	return gb
}

// paygClampDays keeps a duration inside the owner's range.
func paygClampDays(minDays, maxDays, days int) int {
	if days < minDays {
		return minDays
	}
	if days > maxDays {
		return maxDays
	}
	return days
}

// paygPickFor returns the buyer's pick, defaulting to the first preset (or the
// minimum) and clamping to the current range so an order never refuses it.
func (t *Tgbot) paygPickFor(userID int64, cfg *service.ShopConfig) paygPick {
	if pick, ok := paygPickRaw(userID); ok {
		pick.GB = paygClampGB(cfg.PaygMinGB, cfg.PaygMaxGB, pick.GB)
		pick.Days = paygClampDays(cfg.PaygMinDays, cfg.PaygMaxDays, pick.Days)
		return pick
	}
	pick := paygPick{GB: cfg.PaygMinGB, Days: cfg.PaygMinDays}
	if len(cfg.PaygPresets) > 0 {
		pick.GB = cfg.PaygPresets[0].GB
		pick.Days = cfg.PaygPresets[0].Days
	}
	pick.GB = paygClampGB(cfg.PaygMinGB, cfg.PaygMaxGB, pick.GB)
	pick.Days = paygClampDays(cfg.PaygMinDays, cfg.PaygMaxDays, pick.Days)
	return pick
}

// paygGuard reads the live settings and reports whether the buyer may use the
// pay-as-you-go screens: the shop must be ready and the service switched on.
func (t *Tgbot) paygGuard() (*service.ShopConfig, string) {
	cfg, err := t.shopService.GetConfig()
	if err != nil || !shopReady(cfg) {
		return nil, "tgbot.messages.shopDisabled"
	}
	if !service.PaygActive(cfg) {
		return nil, "tgbot.messages.paygOff"
	}
	return cfg, ""
}

// paygErrorKey names the reason a pay-as-you-go action was refused.
func (t *Tgbot) paygErrorKey(err error) string {
	switch {
	case errors.Is(err, service.ErrShopPaygOff), errors.Is(err, service.ErrShopPaygPrice):
		return "tgbot.messages.paygOff"
	case errors.Is(err, service.ErrShopPaygSelection):
		return "tgbot.messages.paygOutOfRange"
	case errors.Is(err, service.ErrShopBuyerBlocked):
		return "tgbot.messages.shopBuyerBlocked"
	case errors.Is(err, service.ErrShopPerBuyerLimit):
		return "tgbot.messages.shopPerBuyerLimit"
	case errors.Is(err, service.ErrShopClosed):
		return "tgbot.messages.shopDisabled"
	default:
		return "tgbot.answers.errorOperation"
	}
}

// paygPriceLine is the payable total under the discount breakdown.
func (t *Tgbot) paygDiscountLines(quote *service.ShopDiscountQuote) string {
	currency := t.I18nBot("tgbot.messages.shopCurrency")
	out := ""
	base := quote.Original - quote.Auto
	if quote.Sale > 0 {
		out += t.I18nBot("tgbot.messages.shopSaleLine",
			"Percent=="+strconv.Itoa(quote.SalePercent),
			"Original=="+formatShopPrice(quote.Original),
			"Discount=="+formatShopPrice(quote.Sale),
			"Price=="+formatShopPrice(quote.Original-quote.Sale),
			"Currency=="+currency)
	}
	loyalty := quote.Auto - quote.Sale
	if loyalty > 0 {
		out += t.I18nBot("tgbot.messages.shopConfirmLoyalty",
			"Original=="+formatShopPrice(quote.Original-quote.Sale),
			"Discount=="+formatShopPrice(loyalty),
			"Price=="+formatShopPrice(base),
			"Currency=="+currency)
	}
	if quote.Code != "" {
		out += t.I18nBot("tgbot.messages.shopConfirmDiscount",
			"Original=="+formatShopPrice(base),
			"Discount=="+formatShopPrice(quote.Amount-quote.Auto),
			"Price=="+formatShopPrice(quote.Final),
			"Code=="+html.EscapeString(quote.Code),
			"Currency=="+currency)
	}
	return out
}

// screenPayg is the buyer's entry to pay-as-you-go: the quick packages and the
// button to build a custom one.
func (t *Tgbot) screenPayg(chatID, userID int64) {
	cfg, failure := t.paygGuard()
	if failure != "" {
		rows := [][]telego.InlineKeyboardButton{
			tu.InlineKeyboardRow(t.btn("tgbot.buttons.shop", cbShop)),
		}
		t.renderScreen(chatID, t.newScreen("shop", t.I18nBot(failure), rows...))
		return
	}
	currency := t.I18nBot("tgbot.messages.shopCurrency")
	body := t.I18nBot("tgbot.messages.paygIntro",
		"Base=="+formatShopPrice(cfg.PaygBasePrice),
		"PerGB=="+formatShopPrice(cfg.PaygPricePerGB),
		"PerDay=="+formatShopPrice(cfg.PaygPricePerDay),
		"Currency=="+currency,
		"MinGB=="+strconv.FormatInt(cfg.PaygMinGB, 10),
		"MaxGB=="+strconv.FormatInt(cfg.PaygMaxGB, 10),
		"MinDays=="+strconv.Itoa(cfg.PaygMinDays),
		"MaxDays=="+strconv.Itoa(cfg.PaygMaxDays))
	if cfg.PaygNote != "" {
		body += t.I18nBot("tgbot.messages.shopPlanNoteLine", "Note=="+cfg.PaygNote)
	}
	if cfg.PaymentNote != "" {
		body += t.I18nBot("tgbot.messages.shopPaymentNote", "Note=="+cfg.PaymentNote)
	}
	if percent := service.SalePercentAt(&cfg.ShopSettings, time.Now()); percent > 0 {
		body = t.I18nBot("tgbot.messages.shopSaleBanner", "Percent=="+strconv.Itoa(percent)) + body
	}
	rows := make([][]telego.InlineKeyboardButton, 0, len(cfg.PaygPresets)+5)
	for index, preset := range cfg.PaygPresets {
		price := service.PaygPrice(&cfg.ShopSettings, preset.GB, preset.Days)
		label := t.I18nBot("tgbot.messages.paygPresetLabel",
			"Traffic=="+strconv.FormatInt(preset.GB, 10),
			"Days=="+strconv.Itoa(preset.Days),
			"Price=="+formatShopPrice(price),
			"Currency=="+currency)
		rows = append(rows, tu.InlineKeyboardRow(
			tu.InlineKeyboardButton(label).WithCallbackData(cbPaygPreset+strconv.Itoa(index))))
	}
	rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.paygCustom", cbPaygBuilder)))
	if cfg.ReferralEnable {
		rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopReferral", cbShopReferral)))
	}
	rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopMyOrders", cbShopOrders)))
	if row := t.shopSupportRow(cfg.SupportLink); row != nil {
		rows = append(rows, row)
	}
	rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shop", cbShop)))
	t.renderScreen(chatID, t.newScreen("shop", body, rows...))
}

// screenPaygBuilder draws the custom package: the chosen traffic and days, the
// live price after every discount, and the controls to change either number.
func (t *Tgbot) screenPaygBuilder(chatID, userID int64) {
	cfg, failure := t.paygGuard()
	if failure != "" {
		t.sendNotice(chatID, t.I18nBot(failure))
		return
	}
	pick := t.paygPickFor(userID, cfg)
	plan, err := t.shopService.PaygPlan(cfg, pick.GB, pick.Days)
	if err != nil {
		t.sendNotice(chatID, t.I18nBot("tgbot.messages.paygOutOfRange"))
		return
	}
	quote := t.shopQuote(userID, plan)
	currency := t.I18nBot("tgbot.messages.shopCurrency")
	body := t.I18nBot("tgbot.messages.paygBuilderBody",
		"GB=="+strconv.FormatInt(plan.TrafficGB, 10),
		"Days=="+strconv.Itoa(plan.Days),
		"MinGB=="+strconv.FormatInt(cfg.PaygMinGB, 10),
		"MaxGB=="+strconv.FormatInt(cfg.PaygMaxGB, 10),
		"StepGB=="+strconv.FormatInt(cfg.PaygGBStep, 10),
		"MinDays=="+strconv.Itoa(cfg.PaygMinDays),
		"MaxDays=="+strconv.Itoa(cfg.PaygMaxDays),
		"StepDays=="+strconv.Itoa(cfg.PaygDayStep),
		"Base=="+formatShopPrice(cfg.PaygBasePrice),
		"PerGB=="+formatShopPrice(cfg.PaygPricePerGB),
		"PerDay=="+formatShopPrice(cfg.PaygPricePerDay),
		"Currency=="+currency)
	if cfg.PaygNote != "" {
		body += t.I18nBot("tgbot.messages.shopPlanNoteLine", "Note=="+cfg.PaygNote)
	}
	if percent := service.SalePercentAt(&cfg.ShopSettings, time.Now()); percent > 0 {
		body = t.I18nBot("tgbot.messages.shopSaleBanner", "Percent=="+strconv.Itoa(percent)) + body
	}
	body += t.paygDiscountLines(quote)
	body += t.I18nBot("tgbot.messages.paygFinalLine",
		"Price=="+formatShopPrice(quote.Final),
		"Currency=="+currency)
	if cfg.PaymentNote != "" {
		body += t.I18nBot("tgbot.messages.shopPaymentNote", "Note=="+cfg.PaymentNote)
	}
	gbMinus := t.I18nBot("tgbot.buttons.paygGbMinus", "Step=="+strconv.FormatInt(cfg.PaygGBStep, 10))
	gbPlus := t.I18nBot("tgbot.buttons.paygGbPlus", "Step=="+strconv.FormatInt(cfg.PaygGBStep, 10))
	daysMinus := t.I18nBot("tgbot.buttons.paygDaysMinus", "Step=="+strconv.Itoa(cfg.PaygDayStep))
	daysPlus := t.I18nBot("tgbot.buttons.paygDaysPlus", "Step=="+strconv.Itoa(cfg.PaygDayStep))
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(
			tu.InlineKeyboardButton(gbMinus).WithCallbackData(cbPaygGbMinus),
			tu.InlineKeyboardButton(gbPlus).WithCallbackData(cbPaygGbPlus),
		),
		tu.InlineKeyboardRow(
			tu.InlineKeyboardButton(daysMinus).WithCallbackData(cbPaygDaysMinus),
			tu.InlineKeyboardButton(daysPlus).WithCallbackData(cbPaygDaysPlus),
		),
		tu.InlineKeyboardRow(
			t.btn("tgbot.buttons.paygTypeGb", cbPaygTypeGb),
			t.btn("tgbot.buttons.paygTypeDays", cbPaygTypeDays),
		),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopDiscount", cbPaygDiscount)),
	}
	if quote.Code != "" {
		rows = append(rows, tu.InlineKeyboardRow(
			t.btn("tgbot.buttons.shopDiscountClear", cbPaygDiscountClear)))
	}
	rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.paygBuy", cbPaygBuy)))
	if cfg.WalletEnable {
		if balance, balanceErr := t.shopService.WalletBalance(userID); balanceErr == nil && balance >= quote.Final {
			rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.walletPay", cbPaygWallet)))
		}
	}
	rows = append(rows, tu.InlineKeyboardRow(
		t.btn("tgbot.buttons.back", cbPayg),
		t.btn("tgbot.buttons.shop", cbShop),
	))
	t.renderScreen(chatID, t.newScreen("shop", body, rows...))
}

// paygPresetIndex reads the preset button's index, or reports false for any
// other callback.
func paygPresetIndex(data string) (int, bool) {
	rest, found := strings.CutPrefix(data, cbPaygPreset)
	if !found || rest == "" {
		return 0, false
	}
	index, err := strconv.Atoi(rest)
	if err != nil || index < 0 {
		return 0, false
	}
	return index, true
}

// paygPreset loads one quick package into the builder. A stale button past the
// end of the list lands on the presets screen instead of failing.
func (t *Tgbot) paygPreset(chatID, userID int64, index int) {
	cfg, failure := t.paygGuard()
	if failure != "" {
		t.sendNotice(chatID, t.I18nBot(failure))
		return
	}
	if index < 0 || index >= len(cfg.PaygPresets) {
		t.screenPayg(chatID, userID)
		return
	}
	preset := cfg.PaygPresets[index]
	paygPickSet(userID, preset.GB, preset.Days)
	t.screenPaygBuilder(chatID, userID)
}

// paygStep moves the selection by the owner's step and clamps it to the range.
func (t *Tgbot) paygStep(chatID, userID int64, gb bool, delta int, callbackID string) {
	cfg, failure := t.paygGuard()
	if failure != "" {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot(failure))
		return
	}
	pick := t.paygPickFor(userID, cfg)
	next := pick
	if gb {
		step := cfg.PaygGBStep
		if step < 1 {
			step = 1
		}
		next.GB = paygClampGB(cfg.PaygMinGB, cfg.PaygMaxGB, pick.GB+int64(delta)*step)
	} else {
		step := cfg.PaygDayStep
		if step < 1 {
			step = 1
		}
		next.Days = paygClampDays(cfg.PaygMinDays, cfg.PaygMaxDays, pick.Days+delta*step)
	}
	if next == pick {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.paygAtLimit"))
	} else {
		paygPickSet(userID, next.GB, next.Days)
		t.answerSilent(callbackID)
	}
	t.screenPaygBuilder(chatID, userID)
}

// askPaygInput asks the buyer to type the traffic or the duration.
func (t *Tgbot) askPaygInput(actor chatUser, gb bool) {
	cfg, failure := t.paygGuard()
	if failure != "" {
		t.sendNotice(actor.chatID, t.I18nBot(failure))
		return
	}
	var body string
	var state string
	if gb {
		state = shopStatePaygGB
		body = t.I18nBot("tgbot.messages.paygAskGb",
			"Min=="+strconv.FormatInt(cfg.PaygMinGB, 10),
			"Max=="+strconv.FormatInt(cfg.PaygMaxGB, 10))
	} else {
		state = shopStatePaygDays
		body = t.I18nBot("tgbot.messages.paygAskDays",
			"Min=="+strconv.Itoa(cfg.PaygMinDays),
			"Max=="+strconv.Itoa(cfg.PaygMaxDays))
	}
	userStateMgr.set(actor, state)
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.back", cbPaygBuilder)),
	}
	t.renderScreen(actor.chatID, t.newScreen("shop", body, rows...))
}

// savePaygInput stores the buyer's typed traffic or duration. An invalid value
// keeps the prompt open so they can simply type a correct number.
func (t *Tgbot) savePaygInput(message *telego.Message, actor chatUser, state string) {
	raw := strings.TrimSpace(message.Text)
	cfg, failure := t.paygGuard()
	if failure != "" {
		userStateMgr.clear(actor)
		t.deleteIncoming(message)
		t.sendNotice(message.Chat.ID, t.I18nBot(failure))
		return
	}
	pick := t.paygPickFor(actor.userID, cfg)
	if state == shopStatePaygGB {
		gb, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || gb < cfg.PaygMinGB || gb > cfg.PaygMaxGB {
			t.deleteIncoming(message)
			t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.messages.paygGbInvalid",
				"Min=="+strconv.FormatInt(cfg.PaygMinGB, 10),
				"Max=="+strconv.FormatInt(cfg.PaygMaxGB, 10)))
			return
		}
		paygPickSet(actor.userID, gb, pick.Days)
	} else {
		days, err := strconv.Atoi(raw)
		if err != nil || days < cfg.PaygMinDays || days > cfg.PaygMaxDays {
			t.deleteIncoming(message)
			t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.messages.paygDaysInvalid",
				"Min=="+strconv.Itoa(cfg.PaygMinDays),
				"Max=="+strconv.Itoa(cfg.PaygMaxDays)))
			return
		}
		paygPickSet(actor.userID, pick.GB, days)
	}
	userStateMgr.clear(actor)
	t.deleteIncoming(message)
	t.screenPaygBuilder(message.Chat.ID, actor.userID)
}

// paygBuy creates a receipt-waiting pay-as-you-go order and shows the card and
// amount, exactly like a fixed plan checkout.
func (t *Tgbot) paygBuy(chatID, userID int64, callbackID string) {
	cfg, failure := t.paygGuard()
	if failure != "" {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot(failure))
		return
	}
	if !t.requireShopChannel(chatID, userID, callbackID) {
		return
	}
	pick := t.paygPickFor(userID, cfg)
	order, err := t.shopService.CreatePaygOrderWithDiscount(userID, pick.GB, pick.Days, shopDiscountCodeOf(userID))
	switch {
	case errors.Is(err, service.ErrShopOrderPending):
		if open, openErr := t.shopService.OpenOrder(userID); openErr == nil && open.Status == model.ShopOrderAwaitingReceipt {
			t.sendShopReceiptPrompt(chatID, open)
			t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.successfulOperation"))
			return
		}
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopOrderExists"))
		return
	case errors.Is(err, service.ErrShopTopupOpen):
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.walletTopupExists"))
		return
	case errors.Is(err, service.ErrShopBuyerBlocked):
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopBuyerBlocked"))
		return
	case errors.Is(err, service.ErrShopPerBuyerLimit):
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopPerBuyerLimit"))
		return
	case errors.Is(err, service.ErrShopPaygOff), errors.Is(err, service.ErrShopPaygPrice),
		errors.Is(err, service.ErrShopClosed), errors.Is(err, service.ErrShopPaygSelection):
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot(t.paygErrorKey(err)))
		return
	case err != nil:
		if key, discountErr := t.shopDiscountFailure(err); discountErr {
			shopDiscountCodeClear(userID)
			t.sendCallbackAnswerTgBot(callbackID, key)
			return
		}
		logger.Warning("tgbot: cannot create a pay-as-you-go order:", err)
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	shopDiscountCodeClear(userID)
	t.sendShopReceiptPrompt(chatID, order)
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.successfulOperation"))
}

// paygWalletPay pays a pay-as-you-go order from the buyer's balance, then
// auto-delivers when the owner asked for that, or hands it to the admin queue.
func (t *Tgbot) paygWalletPay(chatID, userID int64, callbackID string) {
	cfg, failure := t.paygGuard()
	if failure != "" {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot(failure))
		return
	}
	if !cfg.WalletEnable {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.walletDisabled"))
		return
	}
	if !t.requireShopChannel(chatID, userID, callbackID) {
		return
	}
	pick := t.paygPickFor(userID, cfg)
	order, err := t.shopService.PayPaygFromWalletWithDiscount(userID, pick.GB, pick.Days, shopDiscountCodeOf(userID))
	switch {
	case errors.Is(err, service.ErrShopInsufficientBalance):
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.walletInsufficient"))
		t.screenWallet(chatID, userID)
		return
	case errors.Is(err, service.ErrShopWalletDisabled):
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.walletDisabled"))
		return
	case errors.Is(err, service.ErrShopOrderPending):
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopOrderExists"))
		return
	case errors.Is(err, service.ErrShopBuyerBlocked):
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopBuyerBlocked"))
		return
	case errors.Is(err, service.ErrShopPerBuyerLimit):
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopPerBuyerLimit"))
		return
	case errors.Is(err, service.ErrShopPaygOff), errors.Is(err, service.ErrShopPaygPrice),
		errors.Is(err, service.ErrShopClosed), errors.Is(err, service.ErrShopPaygSelection):
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot(t.paygErrorKey(err)))
		return
	case err != nil:
		if reason, discountErr := t.shopDiscountFailure(err); discountErr {
			shopDiscountCodeClear(userID)
			t.sendCallbackAnswerTgBot(callbackID, reason)
			return
		}
		logger.Warning("tgbot: cannot pay a pay-as-you-go order from the wallet:", err)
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

// paygAskDiscount turns the buyer's next message into a coupon for the current
// pay-as-you-go selection.
func (t *Tgbot) paygAskDiscount(actor chatUser) {
	if _, failure := t.paygGuard(); failure != "" {
		t.sendNotice(actor.chatID, t.I18nBot(failure))
		return
	}
	userStateMgr.set(actor, shopStateDiscount+service.ShopPaygPlanID)
	t.renderScreen(actor.chatID, t.newScreen("shop", t.I18nBot("tgbot.messages.shopAskDiscount"),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.back", cbPaygBuilder))))
}

// paygClearDiscount drops the coupon and repaints the builder with list price.
func (t *Tgbot) paygClearDiscount(chatID, userID int64, callbackID string) {
	shopDiscountCodeClear(userID)
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopDiscountCleared"))
	t.screenPaygBuilder(chatID, userID)
}

// reopenShopCheckout repaints whichever checkout a coupon edit came from.
func (t *Tgbot) reopenShopCheckout(chatID, userID int64, planID string) {
	if planID == service.ShopPaygPlanID {
		t.screenPaygBuilder(chatID, userID)
		return
	}
	t.screenShopConfirm(chatID, userID, planID)
}

// paygAdminPromptKeys maps each editable field to the message that asks for it.
var paygAdminPromptKeys = map[string]string{
	paygFieldBase:     "tgbot.messages.paygAskBase",
	paygFieldPerGB:    "tgbot.messages.paygAskPerGB",
	paygFieldPerDay:   "tgbot.messages.paygAskPerDay",
	paygFieldRound:    "tgbot.messages.paygAskRound",
	paygFieldMinGB:    "tgbot.messages.paygAskMinGB",
	paygFieldMaxGB:    "tgbot.messages.paygAskMaxGB",
	paygFieldGBStep:   "tgbot.messages.paygAskStepGB",
	paygFieldMinDays:  "tgbot.messages.paygAskMinDays",
	paygFieldMaxDays:  "tgbot.messages.paygAskMaxDays",
	paygFieldDayStep:  "tgbot.messages.paygAskStepDays",
	paygFieldPerBuyer: "tgbot.messages.paygAskPerBuyer",
	paygFieldPresets:  "tgbot.messages.paygAskPresets",
	paygFieldNote:     "tgbot.messages.paygAskNote",
}

// screenShopPayg is the admin's pay-as-you-go panel: the live configuration
// with one button per field plus the on/off switch.
func (t *Tgbot) screenShopPayg(chatID int64) {
	cfg, err := t.shopService.GetConfig()
	if err != nil {
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	status := t.I18nBot("tgbot.messages.shopStatusDisabled")
	toggleKey := "tgbot.buttons.paygToggleOn"
	if cfg.PaygEnable {
		status = t.I18nBot("tgbot.messages.shopStatusEnabled")
		toggleKey = "tgbot.buttons.paygToggleOff"
	}
	round := t.I18nBot("tgbot.noValue")
	if cfg.PaygRoundTo > 0 {
		round = formatShopPrice(cfg.PaygRoundTo)
	}
	perBuyer := t.I18nBot("tgbot.noValue")
	if cfg.PaygPerBuyer > 0 {
		perBuyer = strconv.Itoa(cfg.PaygPerBuyer)
	}
	presets := make([]string, 0, len(cfg.PaygPresets))
	for _, preset := range cfg.PaygPresets {
		presets = append(presets, presetLabel(preset.GB, preset.Days))
	}
	presetText := t.I18nBot("tgbot.noValue")
	if len(presets) > 0 {
		presetText = strings.Join(presets, ", ")
	}
	note := t.I18nBot("tgbot.noValue")
	if cfg.PaygNote != "" {
		note = html.EscapeString(cfg.PaygNote)
	}
	currency := t.I18nBot("tgbot.messages.shopCurrency")
	body := t.I18nBot("tgbot.messages.paygSettingsBody",
		"Status=="+status,
		"Base=="+formatShopPrice(cfg.PaygBasePrice),
		"PerGB=="+formatShopPrice(cfg.PaygPricePerGB),
		"PerDay=="+formatShopPrice(cfg.PaygPricePerDay),
		"Currency=="+currency,
		"Round=="+round,
		"MinGB=="+strconv.FormatInt(cfg.PaygMinGB, 10),
		"MaxGB=="+strconv.FormatInt(cfg.PaygMaxGB, 10),
		"StepGB=="+strconv.FormatInt(cfg.PaygGBStep, 10),
		"MinDays=="+strconv.Itoa(cfg.PaygMinDays),
		"MaxDays=="+strconv.Itoa(cfg.PaygMaxDays),
		"StepDays=="+strconv.Itoa(cfg.PaygDayStep),
		"PerBuyer=="+perBuyer,
		"Presets=="+html.EscapeString(presetText),
		"Note=="+note)
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btn(toggleKey, paygAdminToggle)),
		tu.InlineKeyboardRow(
			t.btn("tgbot.buttons.paygSetBase", paygAdminEdit+paygFieldBase),
			t.btn("tgbot.buttons.paygSetGB", paygAdminEdit+paygFieldPerGB),
		),
		tu.InlineKeyboardRow(
			t.btn("tgbot.buttons.paygSetDay", paygAdminEdit+paygFieldPerDay),
			t.btn("tgbot.buttons.paygSetRound", paygAdminEdit+paygFieldRound),
		),
		tu.InlineKeyboardRow(
			t.btn("tgbot.buttons.paygSetMinGB", paygAdminEdit+paygFieldMinGB),
			t.btn("tgbot.buttons.paygSetMaxGB", paygAdminEdit+paygFieldMaxGB),
		),
		tu.InlineKeyboardRow(
			t.btn("tgbot.buttons.paygSetStepGB", paygAdminEdit+paygFieldGBStep),
			t.btn("tgbot.buttons.paygSetPerBuyer", paygAdminEdit+paygFieldPerBuyer),
		),
		tu.InlineKeyboardRow(
			t.btn("tgbot.buttons.paygSetMinDays", paygAdminEdit+paygFieldMinDays),
			t.btn("tgbot.buttons.paygSetMaxDays", paygAdminEdit+paygFieldMaxDays),
		),
		tu.InlineKeyboardRow(
			t.btn("tgbot.buttons.paygSetStepDays", paygAdminEdit+paygFieldDayStep),
			t.btn("tgbot.buttons.paygSetPresets", paygAdminEdit+paygFieldPresets),
		),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.paygSetNote", paygAdminEdit+paygFieldNote)),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.back", cbShopSettings)),
	}
	t.renderScreen(chatID, t.newScreen("shopSettings", body, rows...))
}

// presetLabel renders one preset as "10GB/30d".
func presetLabel(gb int64, days int) string {
	return strconv.FormatInt(gb, 10) + "GB/" + strconv.Itoa(days) + "d"
}

// askShopPaygField puts the admin into the input state for one PAYG field.
func (t *Tgbot) askShopPaygField(actor chatUser, field string) {
	promptKey, ok := paygAdminPromptKeys[field]
	if !ok {
		t.sendNotice(actor.chatID, t.I18nBot("tgbot.messages.shopInvalidValue"))
		return
	}
	userStateMgr.set(actor, shopStatePaygEdit+field)
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.back", cbShopPaygSettings)),
	}
	t.renderScreen(actor.chatID, t.newScreen("shopSettings", t.I18nBot(promptKey), rows...))
}

// handleShopPaygAdminCallback routes the admin's pay-as-you-go buttons. It
// returns false for any callback that is not one of them.
func (t *Tgbot) handleShopPaygAdminCallback(chatID int64, actor chatUser, query *telego.CallbackQuery) bool {
	switch {
	case query.Data == cbShopPaygSettings:
		t.screenShopPayg(chatID)
		return true
	case query.Data == paygAdminToggle:
		t.toggleShopPayg(chatID, query.ID)
		return true
	case strings.HasPrefix(query.Data, paygAdminEdit):
		field := strings.TrimPrefix(query.Data, paygAdminEdit)
		t.answerSilent(query.ID)
		t.askShopPaygField(actor, field)
		return true
	}
	return false
}

// toggleShopPayg flips the pay-as-you-go service and reports why when the
// settings are not ready to be switched on.
func (t *Tgbot) toggleShopPayg(chatID int64, callbackID string) {
	cfg, err := t.shopService.GetConfig()
	if err != nil {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	settings := cfg.ShopSettings
	settings.PaygEnable = !settings.PaygEnable
	if err := t.shopService.SaveSettings(settings); err != nil {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot(t.paygSettingsErrorKey(err)))
		t.screenShopPayg(chatID)
		return
	}
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopSettingsSaved"))
	t.screenShopPayg(chatID)
}

// paygSettingsErrorKey names the validation reason behind a refused save.
func (t *Tgbot) paygSettingsErrorKey(err error) string {
	switch {
	case errors.Is(err, service.ErrShopPaygPrice):
		return "tgbot.messages.paygErrPrice"
	case errors.Is(err, service.ErrShopPaygAmounts):
		return "tgbot.messages.paygErrAmounts"
	case errors.Is(err, service.ErrShopPaygRange):
		return "tgbot.messages.paygErrRange"
	case errors.Is(err, service.ErrShopPaygStep):
		return "tgbot.messages.paygErrStep"
	case errors.Is(err, service.ErrShopPaygPresets):
		return "tgbot.messages.paygErrPresets"
	case errors.Is(err, service.ErrShopPaygNote):
		return "tgbot.messages.paygErrNote"
	case errors.Is(err, service.ErrShopPlanPerBuyer):
		return "tgbot.messages.paygErrPerBuyer"
	default:
		return "tgbot.messages.shopInvalidValue"
	}
}

// parsePaygPresetsInput reads the admin's quick packages: "10:30, 25:30" or one
// package per line. "-" removes every package.
func parsePaygPresetsInput(raw string) ([]service.ShopPaygPreset, bool) {
	text := strings.TrimSpace(raw)
	if text == "" || text == "-" {
		return []service.ShopPaygPreset{}, true
	}
	parts := strings.FieldsFunc(text, func(r rune) bool {
		return r == ',' || r == ';' || r == '|' || r == '\n' || r == '\r'
	})
	replacer := strings.NewReplacer(":", " ", "/", " ", "x", " ", "X", " ")
	out := make([]service.ShopPaygPreset, 0, len(parts))
	for _, part := range parts {
		fields := strings.Fields(replacer.Replace(part))
		if len(fields) != 2 {
			return nil, false
		}
		gb, gbErr := strconv.ParseInt(fields[0], 10, 64)
		days, daysErr := strconv.Atoi(fields[1])
		if gbErr != nil || daysErr != nil || gb <= 0 || days <= 0 {
			return nil, false
		}
		out = append(out, service.ShopPaygPreset{GB: gb, Days: days})
	}
	return out, true
}

// saveShopPaygInput stores one field typed by the admin. A refused value keeps
// the prompt open so the admin can correct it without reopening the screen.
func (t *Tgbot) saveShopPaygInput(message *telego.Message, actor chatUser, field string) {
	raw := strings.TrimSpace(message.Text)
	cfg, err := t.shopService.GetConfig()
	if err != nil {
		userStateMgr.clear(actor)
		t.deleteIncoming(message)
		t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	settings := cfg.ShopSettings
	invalid := false
	switch field {
	case paygFieldPresets:
		presets, ok := parsePaygPresetsInput(raw)
		if !ok {
			invalid = true
			break
		}
		settings.PaygPresets = presets
	case paygFieldNote:
		if raw == "-" {
			raw = ""
		}
		settings.PaygNote = raw
	default:
		value, parseErr := strconv.ParseInt(raw, 10, 64)
		if parseErr != nil || value < 0 {
			invalid = true
			break
		}
		switch field {
		case paygFieldBase:
			settings.PaygBasePrice = value
		case paygFieldPerGB:
			settings.PaygPricePerGB = value
		case paygFieldPerDay:
			settings.PaygPricePerDay = value
		case paygFieldRound:
			settings.PaygRoundTo = value
		case paygFieldMinGB:
			settings.PaygMinGB = value
		case paygFieldMaxGB:
			settings.PaygMaxGB = value
		case paygFieldGBStep:
			settings.PaygGBStep = value
		case paygFieldMinDays:
			settings.PaygMinDays = int(value)
		case paygFieldMaxDays:
			settings.PaygMaxDays = int(value)
		case paygFieldDayStep:
			settings.PaygDayStep = int(value)
		case paygFieldPerBuyer:
			settings.PaygPerBuyer = int(value)
		default:
			invalid = true
		}
	}
	if invalid {
		t.deleteIncoming(message)
		t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.messages.shopInvalidValue"))
		return
	}
	if err := t.shopService.SaveSettings(settings); err != nil {
		t.deleteIncoming(message)
		t.sendNotice(message.Chat.ID, t.I18nBot(t.paygSettingsErrorKey(err)))
		return
	}
	userStateMgr.clear(actor)
	t.deleteIncoming(message)
	t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.messages.shopSettingsSaved"))
	t.screenShopPayg(message.Chat.ID)
}
