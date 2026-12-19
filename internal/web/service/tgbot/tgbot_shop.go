package tgbot

import (
	"errors"
	"fmt"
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

// The shop sells one plan per order: the buyer pays outside the bot, an admin
// confirms the payment, and the bot creates and delivers the config here. The
// admin screens edit the same settings and plans the panel edits, through the
// same ShopService, so the two surfaces can never disagree.
const (
	cbShop          = "shop"
	cbShopOrders    = "shop_orders"
	cbShopSettings  = "shop_settings"
	cbShopInbound   = "shop_settings_inbound"
	cbShopToggle    = "shop_settings_toggle"
	cbShopSetCard   = "shop_settings_card"
	cbShopSetHolder = "shop_settings_holder"
	cbShopSetPlans  = "shop_settings_plans"

	shopCallbackApprove = "shopord_approve"
	shopCallbackReject  = "shopord_reject"
	// shopCallbackRejectReason picks one of the saved notes for a refusal; the
	// payload is the order id and the note's index.
	shopCallbackRejectReason = "shopord_reject_reason"
	// shopCallbackDeliverNote picks a saved note for the delivery message; the
	// payload is the order id and the note's index, or -1 for a plain delivery.
	shopCallbackDeliverNote = "shopord_deliver_note"
	shopCallbackPick        = "shopcfg_pick"
	shopCallbackCancel      = "shop_cancel"
	// cbShopTrial grants the free package; shopCallbackResend re-sends the links
	// of an approved order from the buyer's own history.
	cbShopTrial        = "shop_trial"
	shopCallbackResend = "shop_ord_resend"
	// shopCallbackOrderCancel drops one unpaid order from the buyer's history, so
	// a changed mind does not need the receipt prompt to still be on screen.
	shopCallbackOrderCancel = "shop_ord_cancel"
	// shopCallbackBuyAgain reopens the checkout for a settled order's plan, so a
	// refused or dropped purchase is one tap from another try.
	shopCallbackBuyAgain = "shop_ord_again"
	// A renewal is an order of its own, so it gets a confirm screen and both
	// payment paths; each names the delivered order it extends.
	shopCallbackRenew       = "shop_renew"
	shopCallbackRenewPay    = "shop_renew_pay"
	shopCallbackRenewWallet = "shop_renew_wallet"
	// cbShopReferral opens the buyer's own invite screen.
	cbShopReferral = "shop_referral"

	shopCallbackPlanAdd     = "shopcfg_plan_add"
	shopCallbackPlanEdit    = "shopcfg_plan_edit"
	shopCallbackPlanToggle  = "shopcfg_plan_toggle"
	shopCallbackPlanDelete  = "shopcfg_plan_delete"
	shopCallbackPlanConfirm = "shopcfg_plan_confirm"

	shopStateCard     = "awaiting_shop_card"
	shopStateHolder   = "awaiting_shop_holder"
	shopStatePlanNew  = "awaiting_shop_plan_new"
	shopStatePlanEdit = "awaiting_shop_plan_edit:"

	// cbShopDiscount opens the coupon box on the confirm screen; the clear
	// callback drops a code the buyer already typed.
	cbShopDiscount            = "shop_discount"
	shopCallbackDiscountClear = "shop_discount_clear"
	shopStateDiscount         = "awaiting_shop_discount:"
)

// shopDiscountCodes holds the coupon each buyer typed for their next order. It
// is per Telegram account and lives only in memory: a restart forgets a code
// nobody has used yet, which costs the buyer nothing.
var shopDiscountCodes = struct {
	sync.Mutex
	codes map[int64]string
}{codes: map[int64]string{}}

// shopDiscountCodeOf is the coupon waiting on this buyer's next order.
func shopDiscountCodeOf(userID int64) string {
	shopDiscountCodes.Lock()
	defer shopDiscountCodes.Unlock()
	return shopDiscountCodes.codes[userID]
}

// shopDiscountCodeSet remembers a validated code until the order is placed.
func shopDiscountCodeSet(userID int64, code string) {
	shopDiscountCodes.Lock()
	defer shopDiscountCodes.Unlock()
	if code == "" {
		delete(shopDiscountCodes.codes, userID)
		return
	}
	shopDiscountCodes.codes[userID] = code
}

// shopDiscountCodeClear forgets the coupon after the order is placed or dropped.
func shopDiscountCodeClear(userID int64) {
	shopDiscountCodeSet(userID, "")
}

// activeShopPlans keeps the packages a buyer may actually order.
func activeShopPlans(cfg *service.ShopConfig) []service.ShopPlan {
	if cfg == nil {
		return nil
	}
	return service.ActivePlans(cfg.Plans, time.Now().UnixMilli())
}

// shopEnabled is the client menu's gate: a shop without an on-sale plan or an
// admin's consent must not show up at all.
func (t *Tgbot) shopEnabled() bool {
	cfg, err := t.shopService.GetConfig()
	return err == nil && cfg.Enable && (len(activeShopPlans(cfg)) > 0 || service.PaygActive(cfg))
}

// shopReady reports whether a buyer can actually pay and receive a config. A
// shop selling only pay-as-you-go is just as ready as one with fixed plans.
func shopReady(cfg *service.ShopConfig) bool {
	return cfg != nil && cfg.Enable &&
		strings.TrimSpace(cfg.CardNumber) != "" &&
		strings.TrimSpace(cfg.CardHolder) != "" &&
		len(cfg.InboundIds) > 0 &&
		(len(activeShopPlans(cfg)) > 0 || service.PaygActive(cfg))
}

// shopPlanTitle is the button label of one plan.
func (t *Tgbot) shopPlanTitle(plan service.ShopPlan) string {
	return t.I18nBot("tgbot.messages.shopPlanLabel",
		"Traffic=="+strconv.FormatInt(plan.TrafficGB, 10),
		"Days=="+strconv.Itoa(plan.Days),
		"Price=="+formatShopPrice(plan.Price),
		"Currency=="+t.I18nBot("tgbot.messages.shopCurrency"))
}

// shopPlan resolves an on-sale plan id against the live settings; a plan paused
// or removed since the keyboard was sent is simply gone.
func (t *Tgbot) shopPlan(planID string) (*service.ShopConfig, service.ShopPlan, bool) {
	cfg, err := t.shopService.GetConfig()
	if err != nil || !cfg.Enable {
		return nil, service.ShopPlan{}, false
	}
	plan, ok := t.shopService.FindPlan(cfg, planID)
	if !ok || !plan.OnSale(time.Now().UnixMilli()) {
		return nil, service.ShopPlan{}, false
	}
	return cfg, plan, true
}

// shopPlanNotYet reads a callback's plan and, when it is only waiting for its
// window, tells the buyer when it opens instead of claiming it does not exist.
func (t *Tgbot) shopPlanNotYet(planID string) string {
	cfg, err := t.shopService.GetConfig()
	if err != nil {
		return ""
	}
	plan, ok := t.shopService.FindPlan(cfg, planID)
	if !ok || !plan.StartsLater(time.Now().UnixMilli()) {
		return ""
	}
	return t.I18nBot("tgbot.messages.shopPlanStartsLater",
		"Date=="+time.UnixMilli(plan.SellFrom).Format("2006-01-02 15:04"))
}

func (t *Tgbot) shopStatusLabel(status string) string {
	switch status {
	case model.ShopOrderAwaitingReceipt:
		return t.I18nBot("tgbot.messages.shopStatusAwaitingReceipt")
	case model.ShopOrderApproved:
		return t.I18nBot("tgbot.messages.shopStatusApproved")
	case model.ShopOrderRejected:
		return t.I18nBot("tgbot.messages.shopStatusRejected")
	case model.ShopOrderCanceled:
		return t.I18nBot("tgbot.messages.shopStatusCanceled")
	default:
		return t.I18nBot("tgbot.messages.shopStatusPending")
	}
}

// shopPlanCounts reads the sold and open counts once; a failed read just hides
// the remaining stock instead of blocking the store.
func (t *Tgbot) shopPlanCounts() *service.ShopPlanCounts {
	counts, err := t.shopService.PlanCounts()
	if err != nil {
		logger.Warning("tgbot: cannot read the shop plan counts:", err)
		return &service.ShopPlanCounts{Sold: map[string]int{}, Open: map[string]int{}}
	}
	return counts
}

// shopSellablePlans keeps the on-sale plans that still have a copy left. A plan
// whose stock ran out disappears from the buyer's menu rather than failing when
// they tap it.
func shopSellablePlans(plans []service.ShopPlan, counts *service.ShopPlanCounts) []service.ShopPlan {
	out := make([]service.ShopPlan, 0, len(plans))
	for _, plan := range plans {
		if plan.Limited() && counts.RemainingOf(plan) <= 0 {
			continue
		}
		out = append(out, plan)
	}
	return out
}

// shopPlanButtonLabel adds the copies left to a limited plan's button.
func (t *Tgbot) shopPlanButtonLabel(plan service.ShopPlan, remaining int) string {
	label := t.shopPlanTitle(plan)
	if remaining >= 0 {
		label += t.I18nBot("tgbot.messages.shopStockLeft", "Count=="+strconv.Itoa(remaining))
	}
	return label
}

// shopTrialRows offers the free trial when the admin configured one. The button
// names its size, so a buyer knows what they are taking before they tap it.
func (t *Tgbot) shopTrialRows(cfg *service.ShopConfig) [][]telego.InlineKeyboardButton {
	trial, ok := t.shopService.TrialPlan(cfg)
	if !ok {
		return nil
	}
	label := t.I18nBot("tgbot.buttons.shopTrial",
		"Traffic=="+strconv.FormatInt(trial.TrafficGB, 10),
		"Days=="+strconv.Itoa(trial.Days))
	return [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(tu.InlineKeyboardButton(label).WithCallbackData(cbShopTrial)),
	}
}

// screenShop is the client's plan list: the categories first, then every
// on-sale plan that has no category. A shop with no categories keeps the flat
// list they are used to.
func (t *Tgbot) screenShop(chatID int64) {
	cfg, err := t.shopService.GetConfig()
	if err != nil || !shopReady(cfg) {
		t.renderScreen(chatID, t.newScreen("shop", t.I18nBot("tgbot.messages.shopDisabled")))
		return
	}
	counts := t.shopPlanCounts()
	plans := shopSellablePlans(activeShopPlans(cfg), counts)
	if len(plans) == 0 {
		// A sold-out store still has something to give: pay-as-you-go, the free
		// trial when the admin offers one, or the buyer's own order history.
		var rows [][]telego.InlineKeyboardButton
		if service.PaygActive(cfg) {
			rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.payg", cbPayg)))
		}
		rows = append(rows, t.shopTrialRows(cfg)...)
		if cfg.ReferralEnable {
			rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopReferral", cbShopReferral)))
		}
		rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopMyOrders", cbShopOrders)))
		if row := t.shopSupportRow(cfg.SupportLink); row != nil {
			rows = append(rows, row)
		}
		if row := t.addExistingRowFor(cfg); row != nil {
			rows = append(rows, row)
		}
		if row := t.paygUsageRow(cfg); row != nil {
			rows = append(rows, row)
		}
		if row := t.adButtonRow(cfg); row != nil {
			rows = append(rows, row)
		}
		rows = append(rows, t.supportBotRow())
		// A shop that only sells pay-as-you-go has nothing sold out; it opens
		// straight on its offer. A sold-out shop still says so.
		body := t.I18nBot("tgbot.messages.shopSoldOut")
		if len(activeShopPlans(cfg)) == 0 {
			body = t.I18nBot("tgbot.messages.shopChoosePlan")
		}
		body += t.adText(cfg)
		t.renderScreen(chatID, t.newScreen("shop", body, rows...))
		return
	}
	rows := make([][]telego.InlineKeyboardButton, 0, len(plans)+4)
	// Pay-as-you-go sits above the fixed plans so a buyer looking for it finds
	// it without scrolling a long list.
	if service.PaygActive(cfg) {
		rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.payg", cbPayg)))
	}
	for index, category := range service.ShopCategories(plans) {
		rows = append(rows, tu.InlineKeyboardRow(
			tu.InlineKeyboardButton("📁 "+category).WithCallbackData(fmt.Sprintf("shop_cat %d", index))))
	}
	for _, plan := range service.PlansInCategory(plans, "") {
		rows = append(rows, tu.InlineKeyboardRow(
			tu.InlineKeyboardButton("📦 "+t.shopPlanButtonLabel(plan, counts.RemainingOf(plan))).
				WithCallbackData(t.encodeQuery("shop_plan "+plan.Id))))
	}
	rows = append(rows, t.shopTrialRows(cfg)...)
	if cfg.ReferralEnable {
		rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopReferral", cbShopReferral)))
	}
	rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopMyOrders", cbShopOrders)))
	if row := t.shopSupportRow(cfg.SupportLink); row != nil {
		rows = append(rows, row)
	}
	if row := t.addExistingRowFor(cfg); row != nil {
		rows = append(rows, row)
	}
	if row := t.paygUsageRow(cfg); row != nil {
		rows = append(rows, row)
	}
	if row := t.adButtonRow(cfg); row != nil {
		rows = append(rows, row)
	}
	rows = append(rows, t.supportBotRow())
	body := t.I18nBot("tgbot.messages.shopChoosePlan")
	if percent := service.SalePercentAt(&cfg.ShopSettings, time.Now()); percent > 0 {
		body = t.I18nBot("tgbot.messages.shopSaleBanner", "Percent=="+strconv.Itoa(percent)) + body
	}
	body += t.adText(cfg)
	t.renderScreen(chatID, t.newScreen("shop", body, rows...))
}

// referralTargetFromPayload reads the "ref123" start payload a buyer's invite link
// carries. Anything else (a subscription token) is not a referral.
func referralTargetFromPayload(payload string) (int64, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(payload), "ref")
	if !ok || rest == "" {
		return 0, false
	}
	id, err := strconv.ParseInt(rest, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// recordShopReferral binds a new buyer to their inviter and tells them what the
// link does. A plain closed programme stays quiet: the buyer tapped a link, not
// an error.
func (t *Tgbot) recordShopReferral(chatID, newUserID, referrerID int64) {
	err := t.shopService.RecordReferral(newUserID, referrerID)
	switch {
	case err == nil:
		t.sendNotice(chatID, t.I18nBot("tgbot.messages.shopReferralRecorded"))
	case errors.Is(err, service.ErrShopReferralNoBuyer):
		t.sendNotice(chatID, t.I18nBot("tgbot.messages.shopReferralInviterInactive"))
	}
}

// screenShopReferral shows a buyer their own invite link and what the programme
// has paid them so far.
func (t *Tgbot) screenShopReferral(chatID, userID int64) {
	cfg, err := t.shopService.GetConfig()
	if err != nil || !cfg.ReferralEnable {
		t.renderScreen(chatID, t.newScreen("shop", t.I18nBot("tgbot.messages.shopDisabled")))
		return
	}
	username := botUsername()
	if username == "" {
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	stats, err := t.shopService.ReferralStats(userID)
	if err != nil {
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	link := "https://t.me/" + username + "?start=ref" + strconv.FormatInt(userID, 10)
	currency := t.I18nBot("tgbot.messages.shopCurrency")
	reward := t.I18nBot("tgbot.messages.shopReferralRewardFixed",
		"Amount=="+formatShopPrice(cfg.ReferralFixed), "Currency=="+currency)
	if cfg.ReferralMode == service.ShopReferralPercent {
		reward = t.I18nBot("tgbot.messages.shopReferralRewardPercent",
			"Percent=="+strconv.Itoa(cfg.ReferralPercent))
	}
	if cfg.ReferralMode == service.ShopReferralBoth {
		reward = t.botTextParams("tgbot.messages.shopReferralRewardBoth",
			formatShopPrice(cfg.ReferralFixed)+" + "+strconv.Itoa(cfg.ReferralPercent)+"%",
			"Amount=="+formatShopPrice(cfg.ReferralFixed),
			"Percent=="+strconv.Itoa(cfg.ReferralPercent),
			"Currency=="+currency)
	}
	body := t.I18nBot("tgbot.messages.shopReferral",
		"Link=="+html.EscapeString(link),
		"Reward=="+reward,
		"Invited=="+strconv.Itoa(stats.Invited),
		"Credited=="+strconv.Itoa(stats.Credited),
		"Earned=="+formatShopPrice(stats.Earned),
		"Currency=="+currency)
	if cfg.ReferralNewUserCredit > 0 {
		body += t.I18nBot("tgbot.messages.shopReferralBonus",
			"Amount=="+formatShopPrice(cfg.ReferralNewUserCredit), "Currency=="+currency)
	}
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shop", cbShop)),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopMyOrders", cbShopOrders)),
	}
	t.renderScreen(chatID, t.newScreen("shop", body, rows...))
}

// notifyReferralPaid tells the inviter their reward landed, and the new buyer
// their welcome balance, without turning a delivery into an error.
func (t *Tgbot) notifyReferralPaid(order *model.ShopOrder) {
	payout, err := t.shopService.ReferralPayoutFor(order)
	if err != nil || payout == nil {
		return
	}
	currency := t.I18nBot("tgbot.messages.shopCurrency")
	if payout.Reward > 0 {
		t.SendMsgToTgbot(payout.ReferrerID, t.I18nBot("tgbot.messages.shopReferralPaid",
			"Reward=="+formatShopPrice(payout.Reward), "Currency=="+currency))
	}
	if payout.Bonus > 0 {
		t.SendMsgToTgbot(order.TgUserID, t.I18nBot("tgbot.messages.shopReferralWelcome",
			"Amount=="+formatShopPrice(payout.Bonus), "Currency=="+currency))
	}
}

// screenShopCategory shows the on-sale plans filed under one category.
func (t *Tgbot) screenShopCategory(chatID int64, index int) {
	cfg, err := t.shopService.GetConfig()
	if err != nil || !shopReady(cfg) {
		t.sendNotice(chatID, t.I18nBot("tgbot.messages.shopDisabled"))
		return
	}
	counts := t.shopPlanCounts()
	plans := shopSellablePlans(activeShopPlans(cfg), counts)
	categories := service.ShopCategories(plans)
	if index < 0 || index >= len(categories) {
		t.screenShop(chatID)
		return
	}
	category := categories[index]
	inCategory := service.PlansInCategory(plans, category)
	rows := make([][]telego.InlineKeyboardButton, 0, len(inCategory)+1)
	for _, plan := range inCategory {
		rows = append(rows, tu.InlineKeyboardRow(
			tu.InlineKeyboardButton("📦 "+t.shopPlanButtonLabel(plan, counts.RemainingOf(plan))).
				WithCallbackData(t.encodeQuery("shop_plan "+plan.Id))))
	}
	rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shop", cbShop)))
	t.renderScreen(chatID, t.newScreen("shop", "📁 <b>"+html.EscapeString(category)+"</b>", rows...))
}

// shopQuote prices the plan for this buyer, dropping a stored coupon the shop
// no longer honours so the confirm screen never shows a stale discount.
func (t *Tgbot) shopQuote(userID int64, plan service.ShopPlan) *service.ShopDiscountQuote {
	code := shopDiscountCodeOf(userID)
	quote, err := t.shopService.QuoteDiscount(userID, plan, code)
	if err != nil {
		shopDiscountCodeClear(userID)
		return &service.ShopDiscountQuote{Original: plan.Price, Final: plan.Price}
	}
	return quote
}

// screenShopConfirm shows the card and the exact amount before anything is ordered.
func (t *Tgbot) screenShopConfirm(chatID, userID int64, planID string) {
	cfg, plan, ok := t.shopPlan(planID)
	if !ok || !shopReady(cfg) {
		// A scheduled plan is not gone, only not open yet, and the buyer deserves
		// the date rather than a generic "shop closed".
		if later := t.shopPlanNotYet(planID); later != "" {
			t.sendNotice(chatID, later)
			return
		}
		t.sendNotice(chatID, t.I18nBot("tgbot.messages.shopDisabled"))
		return
	}
	quote := t.shopQuote(userID, plan)
	currency := t.I18nBot("tgbot.messages.shopCurrency")
	body := t.I18nBot("tgbot.messages.shopConfirm",
		"Title=="+t.shopPlanTitle(plan),
		"Traffic=="+strconv.FormatInt(plan.TrafficGB, 10),
		"Days=="+strconv.Itoa(plan.Days),
		"Price=="+formatShopPrice(quote.Final),
		"Currency=="+currency,
		"Card=="+html.EscapeString(cfg.CardNumber),
		"Holder=="+html.EscapeString(cfg.CardHolder))
	// The plan's selling line sits right under the price, before the card, so the
	// buyer reads what the package includes before paying for it.
	if plan.Note != "" {
		body += t.I18nBot("tgbot.messages.shopPlanNoteLine", "Note=="+plan.Note)
	}
	// The note sits right under the card, where the buyer is about to transfer,
	// so the owner can add the exact-amount rule or the bank's working hours.
	if cfg.PaymentNote != "" {
		body += t.I18nBot("tgbot.messages.shopPaymentNote", "Note=="+cfg.PaymentNote)
	}
	// The sale comes off first, then the loyalty share, so the coupon line starts
	// from what the buyer would already pay. A buyer with a code and no automatic
	// discount sees just the coupon, exactly as before.
	base := quote.Original - quote.Auto
	if quote.Sale > 0 {
		body += t.I18nBot("tgbot.messages.shopSaleLine",
			"Percent=="+strconv.Itoa(quote.SalePercent),
			"Original=="+formatShopPrice(quote.Original),
			"Discount=="+formatShopPrice(quote.Sale),
			"Price=="+formatShopPrice(quote.Original-quote.Sale),
			"Currency=="+currency)
	}
	loyalty := quote.Auto - quote.Sale
	if loyalty > 0 {
		body += t.I18nBot("tgbot.messages.shopConfirmLoyalty",
			"Original=="+formatShopPrice(quote.Original-quote.Sale),
			"Discount=="+formatShopPrice(loyalty),
			"Price=="+formatShopPrice(base),
			"Currency=="+currency)
	}
	if quote.Code != "" {
		body += t.I18nBot("tgbot.messages.shopConfirmDiscount",
			"Original=="+formatShopPrice(base),
			"Discount=="+formatShopPrice(quote.Amount-quote.Auto),
			"Price=="+formatShopPrice(quote.Final),
			"Code=="+html.EscapeString(quote.Code),
			"Currency=="+currency)
	}
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopPay", t.encodeQuery("shop_pay "+plan.Id))),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopDiscount", t.encodeQuery(cbShopDiscount+" "+plan.Id))),
	}
	if quote.Code != "" {
		rows = append(rows, tu.InlineKeyboardRow(
			t.btn("tgbot.buttons.shopDiscountClear", t.encodeQuery(shopCallbackDiscountClear+" "+plan.Id))))
	}
	rows = append(rows, t.walletPayRow(userID, plan, quote.Final)...)
	if row := t.shopSupportRow(cfg.SupportLink); row != nil {
		rows = append(rows, row)
	}
	rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shop", cbShop)))
	t.renderScreen(chatID, t.newScreen("shop", body, rows...))
}

// shopSupportRow is the link button to the owner's help account, or nil when the
// shop has no support link.
func (t *Tgbot) shopSupportRow(link string) []telego.InlineKeyboardButton {
	if link == "" {
		return nil
	}
	return tu.InlineKeyboardRow(
		tu.InlineKeyboardButton(t.I18nBot("tgbot.buttons.shopSupport")).WithURL(link))
}

// askShopDiscount turns the buyer's next message into a coupon for this plan.
func (t *Tgbot) askShopDiscount(actor chatUser, planID string) {
	_, plan, ok := t.shopPlan(planID)
	if !ok {
		t.sendNotice(actor.chatID, t.I18nBot("tgbot.messages.shopDisabled"))
		return
	}
	userStateMgr.set(actor, shopStateDiscount+plan.Id)
	t.renderScreen(actor.chatID, t.newScreen("shop", t.I18nBot("tgbot.messages.shopAskDiscount"),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.back", t.encodeQuery("shop_plan "+plan.Id)))))
}

// saveShopDiscountCode remembers the code the buyer typed and repaints the
// confirm screen with the new price. "-" clears a code instead.
func (t *Tgbot) saveShopDiscountCode(message *telego.Message, actor chatUser, planID string) {
	raw := strings.TrimSpace(message.Text)
	userStateMgr.clear(actor)
	if raw == "" || raw == "-" {
		shopDiscountCodeClear(actor.userID)
		t.deleteIncoming(message)
		t.reopenShopCheckout(message.Chat.ID, actor.userID, planID)
		return
	}
	var plan service.ShopPlan
	if planID == service.ShopPaygPlanID {
		cfg, failure := t.paygGuard()
		if failure != "" {
			t.deleteIncoming(message)
			t.sendNotice(message.Chat.ID, t.I18nBot(failure))
			return
		}
		pick := t.paygPickFor(actor.userID, cfg)
		resolved, planErr := t.shopService.PaygPlan(cfg, pick.GB, pick.Days)
		if planErr != nil {
			t.deleteIncoming(message)
			t.sendNotice(message.Chat.ID, t.I18nBot(t.paygErrorKey(planErr)))
			return
		}
		plan = resolved
	} else {
		cfg, resolved, ok := t.shopPlan(planID)
		if !ok || !shopReady(cfg) {
			t.deleteIncoming(message)
			t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.messages.shopDisabled"))
			return
		}
		plan = resolved
	}
	quote, err := t.shopService.QuoteDiscount(actor.userID, plan, raw)
	if err != nil {
		t.deleteIncoming(message)
		t.sendNotice(message.Chat.ID, t.shopDiscountErrorKey(err))
		return
	}
	shopDiscountCodeSet(actor.userID, quote.Code)
	t.deleteIncoming(message)
	t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.messages.shopDiscountApplied",
		"Original=="+formatShopPrice(quote.Original-quote.Auto),
		"Discount=="+formatShopPrice(quote.Amount-quote.Auto),
		"Price=="+formatShopPrice(quote.Final),
		"Currency=="+t.I18nBot("tgbot.messages.shopCurrency")))
	t.reopenShopCheckout(message.Chat.ID, actor.userID, plan.Id)
}

// shopDiscountErrorKey names the reason a coupon was refused, in the buyer's
// language. A code that does not exist and one that is malformed read alike.
func (t *Tgbot) shopDiscountErrorKey(err error) string {
	switch {
	case errors.Is(err, service.ErrShopDiscountExpired):
		return t.I18nBot("tgbot.messages.shopDiscountExpired")
	case errors.Is(err, service.ErrShopDiscountExhausted):
		return t.I18nBot("tgbot.messages.shopDiscountExhausted")
	case errors.Is(err, service.ErrShopDiscountPerUser):
		return t.I18nBot("tgbot.messages.shopDiscountUsed")
	case errors.Is(err, service.ErrShopDiscountFirstOrder):
		return t.I18nBot("tgbot.messages.shopDiscountFirstOrder")
	case errors.Is(err, service.ErrShopDiscountScope):
		return t.I18nBot("tgbot.messages.shopDiscountScope")
	case errors.Is(err, service.ErrShopDiscountMinPrice):
		return t.I18nBot("tgbot.messages.shopDiscountMinPrice")
	case errors.Is(err, service.ErrShopDiscountOff):
		return t.I18nBot("tgbot.messages.shopDiscountOff")
	default:
		return t.I18nBot("tgbot.messages.shopDiscountInvalid")
	}
}

// clearShopDiscount drops the stored code and repaints the plain price.
func (t *Tgbot) clearShopDiscount(chatID, userID int64, planID, callbackID string) {
	shopDiscountCodeClear(userID)
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopDiscountCleared"))
	t.screenShopConfirm(chatID, userID, planID)
}

// shopBuy records the order and asks the buyer for the payment receipt. The
// order stays invisible to admins until that photo arrives.
func (t *Tgbot) shopBuy(chatID, userID int64, planID, callbackID string) {
	cfg, plan, ok := t.shopPlan(planID)
	if !ok || !shopReady(cfg) {
		if later := t.shopPlanNotYet(planID); later != "" {
			t.sendCallbackAnswerTgBot(callbackID, later)
			return
		}
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopDisabled"))
		return
	}
	if !t.requireShopChannel(chatID, userID, callbackID) {
		return
	}
	order, err := t.shopService.CreateOrderWithDiscount(userID, plan, cfg.InboundIds, shopDiscountCodeOf(userID))
	if errors.Is(err, service.ErrShopOrderPending) {
		// A buyer who already has an order waiting on their photo can resume it
		// instead of being told the order exists and left without a next step.
		if open, openErr := t.shopService.OpenOrder(userID); openErr == nil && open.Status == model.ShopOrderAwaitingReceipt {
			t.sendShopReceiptPrompt(chatID, open)
			t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.successfulOperation"))
			return
		}
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopOrderExists"))
		return
	}
	if errors.Is(err, service.ErrShopBuyerBlocked) {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopBuyerBlocked"))
		return
	}
	if errors.Is(err, service.ErrShopOutOfStock) {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopSoldOut"))
		t.screenShop(chatID)
		return
	}
	if errors.Is(err, service.ErrShopPerBuyerLimit) {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopPerBuyerLimit"))
		return
	}
	if err != nil {
		if key, discountErr := t.shopDiscountFailure(err); discountErr {
			shopDiscountCodeClear(userID)
			t.sendCallbackAnswerTgBot(callbackID, key)
			return
		}
		logger.Warning("tgbot: cannot create a shop order:", err)
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	shopDiscountCodeClear(userID)
	t.sendShopReceiptPrompt(chatID, order)
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.successfulOperation"))
}

// shopDiscountFailure maps a coupon error raised while placing the order onto
// the buyer's message, so a code used up between confirm and pay reads clearly.
func (t *Tgbot) shopDiscountFailure(err error) (string, bool) {
	switch {
	case errors.Is(err, service.ErrShopDiscountNotFound),
		errors.Is(err, service.ErrShopDiscountOff),
		errors.Is(err, service.ErrShopDiscountExpired),
		errors.Is(err, service.ErrShopDiscountExhausted),
		errors.Is(err, service.ErrShopDiscountPerUser),
		errors.Is(err, service.ErrShopDiscountScope),
		errors.Is(err, service.ErrShopDiscountMinPrice):
		return t.shopDiscountErrorKey(err), true
	}
	return "", false
}

// sendShopReceiptPrompt shows the amount and card again and asks the buyer to
// send the card-to-card receipt photo in this chat.
func (t *Tgbot) sendShopReceiptPrompt(chatID int64, order *model.ShopOrder) {
	cfg, err := t.shopService.GetConfig()
	if err != nil {
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	body := t.I18nBot("tgbot.messages.shopReceiptPrompt",
		"Order=="+strconv.Itoa(order.Id),
		"Price=="+formatShopPrice(order.Price),
		"Currency=="+t.I18nBot("tgbot.messages.shopCurrency"),
		"Card=="+html.EscapeString(cfg.CardNumber),
		"Holder=="+html.EscapeString(cfg.CardHolder))
	t.renderScreen(chatID, t.newScreen("shop", body,
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.cancel", shopCallbackCancel)),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shop", cbShop))))
}

// cancelShopOrder withdraws an order that is still waiting for its receipt, so a
// buyer who changes their mind is not stuck with an open order.
func (t *Tgbot) cancelShopOrder(chatID, userID int64, callbackID string) {
	order, err := t.shopService.OpenOrder(userID)
	if err != nil || order == nil || order.Status != model.ShopOrderAwaitingReceipt {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		t.screenShop(chatID)
		return
	}
	canceled, err := t.shopService.CancelAwaitingOrder(order.Id)
	if err != nil || !canceled {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		t.screenShop(chatID)
		return
	}
	t.sendCallbackAnswerTgBot(callbackID,
		t.I18nBot("tgbot.messages.shopOrderRejectedUser", "Order=="+strconv.Itoa(order.Id)))
	t.screenShop(chatID)
}

// cancelShopOrderByID drops an unpaid order the buyer picks from their history.
// An order that is not theirs reads as not found, so a stale button cannot
// disclose someone else's rows.
func (t *Tgbot) cancelShopOrderByID(chatID, userID int64, orderID int, callbackID string) {
	order, err := t.shopService.GetOrder(orderID)
	if err != nil || order.TgUserID != userID {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopOrderNotFound"))
		return
	}
	canceled, err := t.shopService.CancelOrderForBuyer(userID, orderID)
	if err != nil {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	if !canceled {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopOrderNotCancelable"))
		t.screenMyOrders(chatID, userID)
		return
	}
	t.sendCallbackAnswerTgBot(callbackID,
		t.I18nBot("tgbot.messages.shopOrderCanceledUser", "Order=="+strconv.Itoa(orderID)))
	t.screenMyOrders(chatID, userID)
}

// shopBuyAgain reopens the checkout for a settled order's plan, so a refused or
// dropped purchase is one tap from another try. Only the buyer may use their own
// order, and a plan the shop stopped selling says so instead of failing quietly.
func (t *Tgbot) shopBuyAgain(chatID, userID int64, orderID int, callbackID string) {
	order, err := t.shopService.GetOrder(orderID)
	if err != nil || order.TgUserID != userID {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopOrderNotFound"))
		return
	}
	// A pay-as-you-go order reopens the builder with the traffic and days it
	// bought, as long as the service is still on sale.
	if order.PlanId == service.ShopPaygPlanID {
		if _, failure := t.paygGuard(); failure != "" {
			t.sendCallbackAnswerTgBot(callbackID, t.I18nBot(failure))
			t.screenMyOrders(chatID, userID)
			return
		}
		if order.TrafficGB > 0 && order.Days > 0 {
			paygPickSet(userID, order.TrafficGB, order.Days)
		}
		t.answerSilent(callbackID)
		t.screenPaygBuilder(chatID, userID)
		return
	}
	if _, _, ok := t.shopPlan(order.PlanId); !ok {
		if later := t.shopPlanNotYet(order.PlanId); later != "" {
			t.sendCallbackAnswerTgBot(callbackID, later)
			t.screenMyOrders(chatID, userID)
			return
		}
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopPlanGone"))
		t.screenMyOrders(chatID, userID)
		return
	}
	t.answerSilent(callbackID)
	t.screenShopConfirm(chatID, userID, order.PlanId)
}

// startShopTrial grants the free package and delivers it in the same tap. The
// service owns every guard: one trial per buyer, no trial while an order is
// open, and nothing at all when the shop or the offer is switched off.
func (t *Tgbot) startShopTrial(chatID, userID int64, callbackID string) {
	if !t.requireShopChannel(chatID, userID, callbackID) {
		return
	}
	order, err := t.shopService.CreateTrialOrder(userID)
	switch {
	case errors.Is(err, service.ErrShopTrialUsed):
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopTrialUsed"))
		return
	case errors.Is(err, service.ErrShopTrialOff), errors.Is(err, service.ErrShopClosed):
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopTrialOff"))
		return
	case errors.Is(err, service.ErrShopBuyerBlocked):
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopBuyerBlocked"))
		return
	case errors.Is(err, service.ErrShopOrderPending):
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopTrialPending"))
		return
	case errors.Is(err, service.ErrShopNoInbound):
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopDisabled"))
		return
	case err != nil:
		logger.Warning("tgbot: cannot grant a shop trial:", err)
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	t.deliverShopOrder(order)
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopTrialGranted"))
}

// resendShopOrder sends an approved order's links again. It reads the order
// first and refuses one that belongs to somebody else, so the order id in a
// button is not a way into another buyer's config.
func (t *Tgbot) resendShopOrder(userID int64, orderID int, callbackID string) {
	order, err := t.shopService.GetOrder(orderID)
	if err != nil || order.TgUserID != userID || order.Status != model.ShopOrderApproved || order.Email == "" {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopOrderNotFound"))
		return
	}
	t.deliverShopOrder(order)
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopResent"))
}

// handleShopReceipt stores a buyer's payment photo and hands the order to the
// admins for approval. It reports false when the message is not such a photo.
func (t *Tgbot) handleShopReceipt(message *telego.Message, actor chatUser) bool {
	if len(message.Photo) == 0 || message.From == nil || checkAdmin(message.From.ID) {
		return false
	}
	order, err := t.shopService.OpenOrder(actor.userID)
	if err != nil || order == nil || order.Status != model.ShopOrderAwaitingReceipt {
		return false
	}
	// Telegram orders sizes smallest to largest; the last is the best copy.
	fileID := message.Photo[len(message.Photo)-1].FileID
	updated, err := t.shopService.AttachReceipt(order.Id, fileID)
	if err != nil {
		logger.Warning("tgbot: cannot attach a shop receipt:", err)
		t.sendNoticeNoKeyboard(message.Chat.ID, t.I18nBot("tgbot.answers.errorOperation"))
		return true
	}
	t.deleteIncoming(message)
	t.notifyAdminsShopOrder(updated)
	body := t.I18nBot("tgbot.messages.shopReceiptReceived", "Order=="+strconv.Itoa(updated.Id))
	t.renderScreen(message.Chat.ID, t.newScreen("shop", body,
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopMyOrders", cbShopOrders))))
	return true
}

// notifyAdminsShopOrder posts the order to the admins with its approve and
// reject buttons; the buyer's receipt photo rides along as the message media.
func (t *Tgbot) notifyAdminsShopOrder(order *model.ShopOrder) {
	id := strconv.Itoa(order.Id)
	markup := tu.InlineKeyboard(tu.InlineKeyboardRow(
		tu.InlineKeyboardButton(t.I18nBot("tgbot.buttons.shopApprove")+" #"+id).
			WithCallbackData(shopCallbackApprove+" "+id),
		tu.InlineKeyboardButton(t.I18nBot("tgbot.buttons.shopReject")+" #"+id).
			WithCallbackData(shopCallbackReject+" "+id),
	))
	body := t.I18nBot("tgbot.messages.shopNewOrderAdmin",
		"Order=="+id,
		"User=="+strconv.FormatInt(order.TgUserID, 10),
		"Title=="+order.PlanTitle,
		"Traffic=="+strconv.FormatInt(order.TrafficGB, 10),
		"Days=="+strconv.Itoa(order.Days),
		"Price=="+formatShopPrice(order.Price),
		"Currency=="+t.I18nBot("tgbot.messages.shopCurrency"))
	if order.ReceiptFileID != "" {
		t.SendPhotoToTgbotAdmins(order.ReceiptFileID, body, markup)
		return
	}
	t.SendMsgToTgbotAdmins(body, markup)
}

// approveShopOrder delivers an order. When the owner saved delivery notes, the
// admin picks one first, so the buyer reads a welcome line or a usage rule next
// to the links; a shop without notes approves in one tap, as it always did.
func (t *Tgbot) approveShopOrder(chatID int64, orderID int, callbackID string) {
	if t.screenShopDeliverNotes(chatID, orderID, callbackID) {
		return
	}
	t.approveShopOrderWithNote(chatID, orderID, "", callbackID)
}

// screenShopDeliverNotes draws the saved note buttons and reports whether it
// took the approval over. The order is re-read, so a stale button answers an
// error instead of opening a picker for an order somebody already handled.
func (t *Tgbot) screenShopDeliverNotes(chatID int64, orderID int, callbackID string) bool {
	cfg, err := t.shopService.GetConfig()
	if err != nil || len(cfg.DeliverNotes) == 0 {
		return false
	}
	order, err := t.shopService.GetOrder(orderID)
	if err != nil || order.Status != model.ShopOrderPending {
		t.shopTapBlocked(chatID, order, err, callbackID)
		return true
	}
	id := strconv.Itoa(orderID)
	rows := make([][]telego.InlineKeyboardButton, 0, len(cfg.DeliverNotes)+2)
	for index, note := range cfg.DeliverNotes {
		rows = append(rows, tu.InlineKeyboardRow(
			tu.InlineKeyboardButton(note).WithCallbackData(
				shopCallbackDeliverNote+" "+id+" "+strconv.Itoa(index))))
	}
	rows = append(rows,
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopDeliverNoNote", shopCallbackDeliverNote+" "+id+" -1")),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopOrders", cbShopOrders)))
	t.answerSilent(callbackID)
	t.renderScreen(chatID, t.newScreen("shopOrders",
		t.I18nBot("tgbot.messages.shopDeliverPick", "Order=="+id), rows...))
	return true
}

// approveShopOrderByPreset delivers with the tapped note. The index is checked
// against the saved list, so an old button cannot invent a note or reach past
// the end of it; -1 is the plain delivery.
func (t *Tgbot) approveShopOrderByPreset(chatID int64, orderID, index int, callbackID string) {
	if index < 0 {
		t.approveShopOrderWithNote(chatID, orderID, "", callbackID)
		return
	}
	cfg, err := t.shopService.GetConfig()
	if err != nil || index >= len(cfg.DeliverNotes) {
		// The note was deleted between drawing the picker and the tap. Nothing is
		// delivered from a stale button; the refreshed list offers approve again.
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopSavedNoteGone"))
		t.screenShopOrders(chatID)
		return
	}
	t.approveShopOrderWithNote(chatID, orderID, cfg.DeliverNotes[index], callbackID)
}

// shopTapBlocked explains, and refreshes the list, when a tap cannot act on the
// order. A button outlives the order it names: it may sit in an old message
// while the order was handled in the panel or by the wallet's auto-delivery, so
// the admin reads the order's real state instead of a bare "error".
func (t *Tgbot) shopTapBlocked(chatID int64, order *model.ShopOrder, err error, callbackID string) {
	notice := t.shopTapNotice(order, err)
	t.sendCallbackAnswerTgBot(callbackID, notice)
	t.screenShopOrders(chatID)
}

// shopTapNotice names the state a stale or unreadable order is in. A missing
// record and a handled order are told apart, because the admin's next move is
// different: nothing to do, or look at the delivery.
func (t *Tgbot) shopTapNotice(order *model.ShopOrder, err error) string {
	if order == nil || errors.Is(err, service.ErrShopOrderNotFound) {
		return t.I18nBot("tgbot.messages.shopOrderMissing")
	}
	return t.I18nBot("tgbot.messages.shopOrderNotWaiting",
		"Order=="+strconv.Itoa(order.Id),
		"Status=="+t.shopStatusLabel(order.Status))
}

// shopActionFailure is the sentence the toast carries when ShopService refused
// the delivery, so a missing inbound or a vanished plan is named rather than
// hidden behind the generic error.
func (t *Tgbot) shopActionFailure(order *model.ShopOrder, err error, callbackID string) {
	notice := t.I18nBot("tgbot.answers.errorOperation")
	switch {
	case errors.Is(err, service.ErrShopNoInbound):
		notice = t.I18nBot("tgbot.messages.shopActionNoInbound")
	case errors.Is(err, service.ErrShopOrderNotPending):
		// Another tap, the panel or the wallet got there first, so the stored
		// state is what the admin needs to read, not the copy from before.
		stored := order
		if fresh, readErr := t.shopService.GetOrder(order.Id); readErr == nil {
			stored = fresh
		}
		notice = t.shopTapNotice(stored, nil)
	case errors.Is(err, service.ErrShopPlanNotFound):
		notice = t.I18nBot("tgbot.messages.shopPlanNotFound")
	}
	t.shopOrderFailed(order, notice, err.Error())
	t.sendCallbackAnswerTgBot(callbackID, notice)
}

// approveShopOrderWithNote delivers through ShopService, the same path the
// panel's approve button uses, so only one place creates the client.
func (t *Tgbot) approveShopOrderWithNote(chatID int64, orderID int, note, callbackID string) {
	order, err := t.shopService.GetOrder(orderID)
	if err != nil || order.Status != model.ShopOrderPending {
		t.shopTapBlocked(chatID, order, err, callbackID)
		return
	}
	approved, err := t.shopService.ApproveOrderWithNote(orderID, note)
	if err != nil {
		t.shopActionFailure(order, err, callbackID)
		t.screenShopOrders(chatID)
		return
	}
	t.deliverShopOrder(approved)
	NotifyShopLowStock(approved.PlanId)
	t.notifyReferralPaid(approved)
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.shopApproved", "Order=="+strconv.Itoa(approved.Id)))
	t.screenShopOrders(chatID)
}

// shopOrderFailed logs the technical reason and tells the admins the sentence
// the admin already saw: the log keeps the raw error, the chat keeps Persian.
func (t *Tgbot) shopOrderFailed(order *model.ShopOrder, notice, raw string) {
	logger.Warning("tgbot: shop order", order.Id, "failed:", raw)
	t.SendMsgToTgbotAdmins(t.I18nBot("tgbot.messages.shopOrderFailedAdmin",
		"Order=="+strconv.Itoa(order.Id), "Error=="+notice))
}

// rejectShopOrder cancels the order and tells the buyer.
// rejectShopOrder refuses a waiting order, passing the admin's note on to the
// buyer. An empty reason keeps the plain cancellation.
func (t *Tgbot) rejectShopOrder(chatID int64, orderID int, reason, callbackID string) {
	order, err := t.shopService.GetOrder(orderID)
	if err != nil || order.Status != model.ShopOrderPending {
		t.shopTapBlocked(chatID, order, err, callbackID)
		return
	}
	rejected, err := t.shopService.RejectOrder(orderID, reason)
	if err != nil {
		t.shopActionFailure(order, err, callbackID)
		t.screenShopOrders(chatID)
		return
	}
	if !rejected {
		// The order was handled between the read and the update, so the stored
		// state, not the tap, decides what the admin reads.
		if stored, readErr := t.shopService.GetOrder(orderID); readErr == nil {
			order = stored
		}
		t.shopTapBlocked(chatID, order, nil, callbackID)
		return
	}
	order.RejectReason = strings.TrimSpace(reason)
	t.SendMsgToTgbot(order.TgUserID, t.shopOrderRejectedMessage(order))
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.shopRejected", "Order=="+strconv.Itoa(order.Id)))
	t.screenShopOrders(chatID)
}

// screenShopRejectReasons asks the admin why an order is refused, so the buyer
// hears a reason instead of a bare cancellation. A shop without saved notes has
// nothing to ask, so the order is refused right away.
func (t *Tgbot) screenShopRejectReasons(chatID int64, orderID int, callbackID string) {
	cfg, err := t.shopService.GetConfig()
	if err != nil || len(cfg.RejectReasons) == 0 {
		t.rejectShopOrder(chatID, orderID, "", callbackID)
		return
	}
	rows := make([][]telego.InlineKeyboardButton, 0, len(cfg.RejectReasons)+2)
	for index, reason := range cfg.RejectReasons {
		rows = append(rows, tu.InlineKeyboardRow(
			tu.InlineKeyboardButton(reason).WithCallbackData(
				shopCallbackRejectReason+" "+strconv.Itoa(orderID)+" "+strconv.Itoa(index))))
	}
	rows = append(rows,
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopRejectNoReason", shopCallbackRejectReason+" "+strconv.Itoa(orderID)+" -1")),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopOrders", cbShopOrders)))
	t.answerSilent(callbackID)
	t.renderScreen(chatID, t.newScreen("shopOrders",
		t.I18nBot("tgbot.messages.shopRejectPick", "Order=="+strconv.Itoa(orderID)), rows...))
}

// rejectShopOrderByPreset refuses an order with one of the saved notes. The
// index is checked against the saved list, so an old button cannot invent a note
// or reach past the end of it.
func (t *Tgbot) rejectShopOrderByPreset(chatID int64, orderID, index int, callbackID string) {
	// -1 is the "no reason" button: the refusal still goes through, just without
	// a saved note, so a shop with notes can always refuse a payment.
	if index < 0 {
		t.rejectShopOrder(chatID, orderID, "", callbackID)
		return
	}
	cfg, err := t.shopService.GetConfig()
	if err != nil || index >= len(cfg.RejectReasons) {
		// The saved reason was deleted after the picker was drawn, so the tap
		// cannot say why; the fresh list lets the admin choose again.
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopSavedNoteGone"))
		t.screenShopOrders(chatID)
		return
	}
	t.rejectShopOrder(chatID, orderID, cfg.RejectReasons[index], callbackID)
}

// shopOrderRejectedMessage is the one refusal the buyer reads, from the bot or
// the panel, with the admin's note when there is one.
func (t *Tgbot) shopOrderRejectedMessage(order *model.ShopOrder) string {
	body := t.I18nBot("tgbot.messages.shopOrderRejectedUser", "Order=="+strconv.Itoa(order.Id))
	if order.RejectReason != "" {
		body += t.I18nBot("tgbot.messages.shopOrderRejectReason", "Reason=="+order.RejectReason)
	}
	return body
}

// NotifyShopOrderDelivered sends an approved order's links to its buyer. The
// panel approves an order through the same path, so a buyer sees one message
// whether the admin tapped in the bot or in the panel.
func NotifyShopOrderDelivered(order *model.ShopOrder) {
	if order == nil || order.Email == "" {
		return
	}
	t := new(Tgbot)
	t.deliverShopOrder(order)
}

// NotifyShopOrderRejected tells the buyer the order was cancelled from the panel.
func NotifyShopOrderRejected(order *model.ShopOrder) {
	if order == nil {
		return
	}
	t := new(Tgbot)
	t.SendMsgToTgbot(order.TgUserID, t.shopOrderRejectedMessage(order))
}

// deliverShopOrder sends the buyer one compact message: the sub link and its QR
// code. A buyer sees the same delivery whether an admin approved in the bot or
// in the panel.
func (t *Tgbot) deliverShopOrder(order *model.ShopOrder) {
	subURL, _, err := t.buildSubscriptionURLs(order.Email)
	if err != nil || subURL == "" {
		body := t.I18nBot("tgbot.messages.shopOrderApprovedUser",
			"Order=="+strconv.Itoa(order.Id), "Email=="+order.Email, "URL=="+t.I18nBot("tgbot.noValue"))
		t.SendMsgToTgbot(order.TgUserID, t.shopOrderDeliverNote(order, body))
		return
	}
	caption := t.I18nBot("tgbot.messages.shopDelivery",
		"Order=="+strconv.Itoa(order.Id),
		"URL=="+subURL)
	caption = t.shopOrderDeliverNote(order, caption)
	if picture := qrSheetPicture([]subscriptionQRCode{{content: subURL, kind: "sub"}}); picture != nil {
		if t.SendPhotoFileToTgbot(order.TgUserID, *picture, caption) != 0 {
			return
		}
	}
	// The QR could not be drawn or uploaded: the link alone still delivers.
	t.SendMsgToTgbot(order.TgUserID, caption)
}

// shopOrderDeliverNote appends the admin's delivery note, so the welcome line or
// usage rule rides with the links instead of in a second message.
func (t *Tgbot) shopOrderDeliverNote(order *model.ShopOrder, body string) string {
	if order == nil || order.DeliverNote == "" {
		return body
	}
	return body + t.I18nBot("tgbot.messages.shopOrderDeliverNote", "Note=="+order.DeliverNote)
}

// screenMyOrders is the buyer's own order history.
func (t *Tgbot) screenMyOrders(chatID, userID int64) {
	orders, err := t.shopService.OrdersOfUser(userID, 10)
	if err != nil || len(orders) == 0 {
		var orderRows [][]telego.InlineKeyboardButton
		if t.shopEnabled() {
			orderRows = append(orderRows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shop", cbShop)))
		}
		t.renderScreen(chatID, t.newScreen("shopOrders", t.I18nBot("tgbot.messages.shopNoOrders"), orderRows...))
		return
	}
	var body strings.Builder
	for _, order := range orders {
		body.WriteString(t.I18nBot("tgbot.messages.shopOrderRow",
			"Order=="+strconv.Itoa(order.Id),
			"Title=="+order.PlanTitle,
			"Price=="+formatShopPrice(order.Price),
			"Currency=="+t.I18nBot("tgbot.messages.shopCurrency"),
			"Status=="+t.shopStatusLabel(order.Status)))
		body.WriteString(t.shopOrderStatusLine(order))
		// A refusal keeps the admin's note here too, so the history explains the
		// order long after the one-off message scrolled away.
		if order.Status == model.ShopOrderRejected && order.RejectReason != "" {
			body.WriteString(t.I18nBot("tgbot.messages.shopOrderRejectReason",
				"Reason=="+order.RejectReason))
		}
		// A delivery keeps its note too, so the usage rule is there months later.
		if order.Status == model.ShopOrderApproved && order.DeliverNote != "" {
			body.WriteString(t.I18nBot("tgbot.messages.shopOrderDeliverNote",
				"Note=="+order.DeliverNote))
		}
	}
	renewEnabled := false
	if cfg, cfgErr := t.shopService.GetConfig(); cfgErr == nil {
		renewEnabled = cfg.RenewEnable
	}
	var orderRows [][]telego.InlineKeyboardButton
	// An approved order keeps its delivered client, so the buyer can ask for the
	// links again months later, or buy the same plan again, without an admin. An
	// unpaid order keeps its cancel button here, so a changed mind does not need
	// the receipt prompt to still be on screen.
	for _, order := range orders {
		id := strconv.Itoa(order.Id)
		if order.Status == model.ShopOrderAwaitingReceipt {
			orderRows = append(orderRows, tu.InlineKeyboardRow(
				tu.InlineKeyboardButton(t.I18nBot("tgbot.buttons.shopCancelOrder")+" #"+id).
					WithCallbackData(shopCallbackOrderCancel+" "+id)))
			continue
		}
		// A refused or dropped order is the moment the buyer decides again, so
		// their history offers the same plan in one tap.
		if order.Status == model.ShopOrderRejected || order.Status == model.ShopOrderCanceled {
			orderRows = append(orderRows, tu.InlineKeyboardRow(
				tu.InlineKeyboardButton(t.I18nBot("tgbot.buttons.shopBuyAgain")+" #"+id).
					WithCallbackData(shopCallbackBuyAgain+" "+id)))
			continue
		}
		if order.Status != model.ShopOrderApproved || order.Email == "" {
			continue
		}
		orderRows = append(orderRows, tu.InlineKeyboardRow(
			tu.InlineKeyboardButton(t.I18nBot("tgbot.buttons.shopResend")+" #"+id).
				WithCallbackData(shopCallbackResend+" "+id)))
		if renewEnabled && t.shopRenewable(order) {
			orderRows = append(orderRows, tu.InlineKeyboardRow(
				tu.InlineKeyboardButton(t.I18nBot("tgbot.buttons.shopRenew")+" #"+id).
					WithCallbackData(shopCallbackRenew+" "+id)))
		}
	}
	if t.shopEnabled() {
		orderRows = append(orderRows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shop", cbShop)))
	}
	t.renderScreen(chatID, t.newScreen("shopOrders", body.String(), orderRows...))
}

// shopOrderStatusLine adds the traffic left and the expiry to a delivered order,
// so the history answers the question a buyer actually has. A config that was
// deleted reads as nothing rather than as an error.
func (t *Tgbot) shopOrderStatusLine(order model.ShopOrder) string {
	if order.Status != model.ShopOrderApproved || order.Email == "" {
		return ""
	}
	status, err := t.shopService.ClientStatus(order.Email)
	if err != nil || status == nil {
		return ""
	}
	remaining := t.I18nBot("tgbot.unlimited")
	if !status.UnlimitedTraffic {
		remaining = uiTraffic(status.RemainingBytes)
	}
	return t.I18nBot("tgbot.messages.shopOrderStatus",
		"Remaining=="+remaining,
		"Expiry=="+t.headerExpiry(status.ExpiryTime))
}

// shopRenewable reports whether the order can be renewed for money right now.
func (t *Tgbot) shopRenewable(order model.ShopOrder) bool {
	_, err := t.shopService.RenewalPlan(&order)
	return err == nil
}

// screenShopRenewConfirm prices a renewal before anything is ordered. The plan
// is read from the shop, so a price the admin changed since the first purchase
// is the price the buyer is quoted now.
func (t *Tgbot) screenShopRenewConfirm(chatID, userID int64, orderID int, callbackID string) {
	order, err := t.shopService.GetOrder(orderID)
	if err != nil || order.TgUserID != userID || order.Status != model.ShopOrderApproved || order.Email == "" {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopOrderNotFound"))
		return
	}
	plan, err := t.shopService.RenewalPlan(order)
	if err != nil {
		t.sendCallbackAnswerTgBot(callbackID, t.shopRenewErrorKey(err))
		return
	}
	cfg, err := t.shopService.GetConfig()
	if err != nil {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	id := strconv.Itoa(order.Id)
	body := t.I18nBot("tgbot.messages.shopRenewConfirm",
		"Order=="+id,
		"Title=="+t.shopPlanTitle(plan),
		"Traffic=="+strconv.FormatInt(plan.TrafficGB, 10),
		"Days=="+strconv.Itoa(plan.Days),
		"Price=="+formatShopPrice(plan.Price),
		"Currency=="+t.I18nBot("tgbot.messages.shopCurrency"),
		"Card=="+html.EscapeString(cfg.CardNumber),
		"Holder=="+html.EscapeString(cfg.CardHolder))
	if plan.Note != "" {
		body += t.I18nBot("tgbot.messages.shopPlanNoteLine", "Note=="+plan.Note)
	}
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopPay", shopCallbackRenewPay+" "+id)),
	}
	rows = append(rows, t.walletRenewRow(userID, order.Id, plan.Price)...)
	rows = append(rows,
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopMyOrders", cbShopOrders)))
	t.renderScreen(chatID, t.newScreen("shopOrders", body, rows...))
}

// shopRenewErrorKey names why a renewal is not for sale, in the buyer's language.
func (t *Tgbot) shopRenewErrorKey(err error) string {
	switch {
	case errors.Is(err, service.ErrShopRenewOff):
		return t.I18nBot("tgbot.messages.shopRenewOff")
	case errors.Is(err, service.ErrShopPlanNotFound):
		return t.I18nBot("tgbot.messages.shopRenewGone")
	case errors.Is(err, service.ErrShopClosed):
		return t.I18nBot("tgbot.messages.shopDisabled")
	case errors.Is(err, service.ErrShopBuyerBlocked):
		return t.I18nBot("tgbot.messages.shopBuyerBlocked")
	case errors.Is(err, service.ErrShopOrderPending):
		return t.I18nBot("tgbot.messages.shopOrderExists")
	case errors.Is(err, service.ErrShopOutOfStock):
		return t.I18nBot("tgbot.messages.shopSoldOut")
	case errors.Is(err, service.ErrShopPerBuyerLimit):
		return t.I18nBot("tgbot.messages.shopPerBuyerLimit")
	case errors.Is(err, service.ErrShopPlanOffSale):
		return t.I18nBot("tgbot.messages.shopPlanOffSale")
	default:
		return t.I18nBot("tgbot.messages.shopOrderNotFound")
	}
}

// shopRenewByReceipt places a renewal order and asks for the payment photo, the
// same way a first purchase does.
func (t *Tgbot) shopRenewByReceipt(chatID, userID int64, orderID int, callbackID string) {
	if !t.requireShopChannel(chatID, userID, callbackID) {
		return
	}
	order, err := t.shopService.CreateRenewalOrder(userID, orderID)
	if err != nil {
		t.sendCallbackAnswerTgBot(callbackID, t.shopRenewErrorKey(err))
		return
	}
	t.sendShopReceiptPrompt(chatID, order)
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.successfulOperation"))
}

// walletRenewRow offers the balance only when it covers the renewal.
func (t *Tgbot) walletRenewRow(userID int64, orderID int, price int64) [][]telego.InlineKeyboardButton {
	cfg, err := t.shopService.GetConfig()
	if err != nil || !cfg.Enable || !cfg.WalletEnable || price <= 0 {
		return nil
	}
	balance, err := t.shopService.WalletBalance(userID)
	if err != nil || balance < price {
		return nil
	}
	return [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.walletPay",
			shopCallbackRenewWallet+" "+strconv.Itoa(orderID))),
	}
}

// shopRenewFromWallet pays a renewal from the balance and hands the order to the
// admins, who deliver it through the same approve path.
func (t *Tgbot) shopRenewFromWallet(chatID, userID int64, orderID int, callbackID string) {
	if !t.requireShopChannel(chatID, userID, callbackID) {
		return
	}
	order, err := t.shopService.PayRenewalFromWallet(userID, orderID)
	if errors.Is(err, service.ErrShopInsufficientBalance) {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.walletInsufficient"))
		t.screenWallet(chatID, userID)
		return
	}
	if err != nil {
		t.sendCallbackAnswerTgBot(callbackID, t.shopRenewErrorKey(err))
		return
	}
	if t.autoDeliverWalletOrder(order) {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.successfulOperation"))
		return
	}
	t.notifyAdminsWalletOrder(order)
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.successfulOperation"))
	t.renderScreen(chatID, t.newScreen("shop",
		t.I18nBot("tgbot.messages.walletOrderPaid",
			"Order=="+strconv.Itoa(order.Id),
			"Price=="+formatShopPrice(order.Price),
			"Currency=="+t.I18nBot("tgbot.messages.shopCurrency")),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopMyOrders", cbShopOrders)),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.wallet", cbShopWallet))))
}

// screenShopOrders is the admin's pending-order list.
func (t *Tgbot) screenShopOrders(chatID int64) {
	orders, err := t.shopService.PendingOrders()
	if err != nil {
		logger.Warning("tgbot: cannot read the shop orders:", err)
	}
	var body strings.Builder
	body.WriteString(t.I18nBot("tgbot.buttons.shopOrders"))
	body.WriteString("\r\n\r\n")
	if len(orders) == 0 {
		body.WriteString(t.I18nBot("tgbot.messages.shopNoPending"))
	} else {
		body.WriteString(t.I18nBot("tgbot.messages.shopPendingCount", "Count=="+strconv.Itoa(len(orders))))
		body.WriteString("\r\n")
		for _, order := range orders {
			body.WriteString(t.I18nBot("tgbot.messages.shopOrderAdminRow",
				"Order=="+strconv.Itoa(order.Id),
				"User=="+strconv.FormatInt(order.TgUserID, 10),
				"Title=="+order.PlanTitle,
				"Price=="+formatShopPrice(order.Price),
				"Currency=="+t.I18nBot("tgbot.messages.shopCurrency")))
		}
	}
	rows := make([][]telego.InlineKeyboardButton, 0, len(orders)+1)
	for _, order := range orders {
		id := strconv.Itoa(order.Id)
		rows = append(rows, tu.InlineKeyboardRow(
			tu.InlineKeyboardButton(t.I18nBot("tgbot.buttons.shopApprove")+" #"+id).
				WithCallbackData(shopCallbackApprove+" "+id),
			tu.InlineKeyboardButton(t.I18nBot("tgbot.buttons.shopReject")+" #"+id).
				WithCallbackData(shopCallbackReject+" "+id),
		))
	}
	rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopSettings", cbShopSettings)))
	t.renderScreen(chatID, t.newScreen("shopOrders", body.String(), rows...))
}

// screenShopSettings is the admin's shop configuration.
func (t *Tgbot) screenShopSettings(chatID int64) {
	cfg, err := t.shopService.GetConfig()
	if err != nil {
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	status := t.I18nBot("tgbot.messages.shopStatusDisabled")
	toggleKey := "tgbot.buttons.shopEnable"
	if cfg.Enable {
		status = t.I18nBot("tgbot.messages.shopStatusEnabled")
		toggleKey = "tgbot.buttons.shopDisable"
	}
	card := cfg.CardNumber
	if card == "" {
		card = t.I18nBot("tgbot.noValue")
	}
	holder := cfg.CardHolder
	if holder == "" {
		holder = t.I18nBot("tgbot.noValue")
	}
	inbound := t.I18nBot("tgbot.noValue")
	inboundNames := make([]string, 0, len(cfg.InboundIds))
	for _, id := range cfg.InboundIds {
		if inboundModel, err := t.inboundService.GetInbound(id); err == nil && inboundModel != nil {
			name := inboundModel.Remark
			if name == "" {
				name = "#" + strconv.Itoa(inboundModel.Id)
			}
			inboundNames = append(inboundNames, name)
		}
	}
	if len(inboundNames) > 0 {
		inbound = strings.Join(inboundNames, ", ")
	}
	plans := len(cfg.Plans)
	active := len(activeShopPlans(cfg))
	pending := 0
	if orders, err := t.shopService.PendingOrders(); err == nil {
		pending = len(orders)
	}
	topups := 0
	if waiting, err := t.shopService.PendingTopups(); err == nil {
		topups = len(waiting)
	}
	wallet := t.I18nBot("tgbot.messages.shopStatusDisabled")
	if cfg.WalletEnable {
		wallet = t.I18nBot("tgbot.messages.shopStatusEnabled")
	}
	payg := t.I18nBot("tgbot.messages.shopStatusDisabled")
	if service.PaygActive(cfg) {
		payg = t.I18nBot("tgbot.messages.shopStatusEnabled")
	}
	coupons := 0
	if discounts, err := t.shopService.Discounts(); err == nil {
		coupons = len(discounts)
	}
	blocked := len(cfg.BlockedBuyers)
	body := t.I18nBot("tgbot.messages.shopSettingsBody",
		"Status=="+status,
		"Card=="+html.EscapeString(card),
		"Holder=="+html.EscapeString(holder),
		"Inbound=="+html.EscapeString(inbound),
		"Plans=="+strconv.Itoa(active)+"/"+strconv.Itoa(plans),
		"Categories=="+strconv.Itoa(len(service.ShopCategories(cfg.Plans))),
		"Pending=="+strconv.Itoa(pending))
	body += t.I18nBot("tgbot.messages.shopWalletStatus",
		"Status=="+wallet,
		"Topups=="+strconv.Itoa(topups))
	body += t.I18nBot("tgbot.messages.shopPromoStatus",
		"Coupons=="+strconv.Itoa(coupons),
		"Blocked=="+strconv.Itoa(blocked),
		"LowStock=="+strconv.Itoa(cfg.LowStockThreshold))
	body += t.I18nBot("tgbot.messages.shopPaygStatus", "Status=="+payg)
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btn(toggleKey, cbShopToggle)),
		tu.InlineKeyboardRow(
			t.btn("tgbot.buttons.shopSetCard", cbShopSetCard),
			t.btn("tgbot.buttons.shopSetHolder", cbShopSetHolder),
		),
		tu.InlineKeyboardRow(
			t.btn("tgbot.buttons.shopSetPlans", cbShopSetPlans),
			t.btn("tgbot.buttons.shopSetInbound", cbShopInbound),
		),
		tu.InlineKeyboardRow(
			t.btn("tgbot.buttons.shopDiscounts", cbShopDiscounts),
			t.btn("tgbot.buttons.shopBlocked", cbShopBlocked),
		),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.paygSettings", cbShopPaygSettings)),
		tu.InlineKeyboardRow(t.btnLabel("tgbot.buttons.usagePaygSettings", "📈 تنظیمات PayG مصرفی", cbUsagePaygAdmin)),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopOrders", cbShopOrders)),
	}
	if cfg.WalletEnable {
		rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.walletTopups", cbShopWalletTopups)))
	}
	t.renderScreen(chatID, t.newScreen("shopSettings", body, rows...))
}

// screenShopPlans lists every package with its own edit, pause and delete
// controls, the same operations the panel's plans table offers.
func (t *Tgbot) screenShopPlans(chatID int64) {
	cfg, err := t.shopService.GetConfig()
	if err != nil {
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	var body strings.Builder
	if len(cfg.Plans) == 0 {
		body.WriteString(t.I18nBot("tgbot.messages.shopPlanNoPlans"))
	} else {
		body.WriteString(t.I18nBot("tgbot.messages.shopPlansBody", "Count=="+strconv.Itoa(len(cfg.Plans))))
		body.WriteString("\r\n\r\n")
		now := time.Now().UnixMilli()
		for index, plan := range cfg.Plans {
			category := ""
			if strings.TrimSpace(plan.Category) != "" {
				category = plan.Category + " · "
			}
			status := t.I18nBot("tgbot.messages.shopPlanOnSale")
			if !plan.Active() {
				status = t.I18nBot("tgbot.messages.shopPlanPaused")
			} else if plan.StartsLater(now) {
				status = t.I18nBot("tgbot.messages.shopPlanScheduled",
					"Date=="+time.UnixMilli(plan.SellFrom).Format("2006-01-02 15:04"))
			} else if plan.Ended(now) {
				status = t.I18nBot("tgbot.messages.shopPlanEnded")
			}
			body.WriteString(t.I18nBot("tgbot.messages.shopPlanRow",
				"Index=="+strconv.Itoa(index+1),
				"Category=="+category,
				"Title=="+plan.Title(),
				"Price=="+formatShopPrice(plan.Price),
				"Currency=="+t.I18nBot("tgbot.messages.shopCurrency"),
				"Status=="+status))
		}
	}
	rows := make([][]telego.InlineKeyboardButton, 0, len(cfg.Plans)+2)
	for _, plan := range cfg.Plans {
		toggleKey := "tgbot.buttons.shopPlanPause"
		if !plan.Active() {
			toggleKey = "tgbot.buttons.shopPlanResume"
		}
		rows = append(rows, tu.InlineKeyboardRow(
			tu.InlineKeyboardButton("✏️ "+t.I18nBot("tgbot.buttons.shopPlanEdit")+" · "+plan.Title()).
				WithCallbackData(shopCallbackPlanEdit+" "+plan.Id),
			t.btn(toggleKey, shopCallbackPlanToggle+" "+plan.Id),
			t.btn("tgbot.buttons.shopPlanDelete", shopCallbackPlanDelete+" "+plan.Id),
		))
	}
	rows = append(rows,
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopPlanAdd", shopCallbackPlanAdd)),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.back", cbShopSettings)),
	)
	t.renderScreen(chatID, t.newScreen("shopPlans", body.String(), rows...))
}

// screenShopInboundPicker lists the enabled inbounds and toggles the shop's
// selection in place; the panel's select is the same list.
func (t *Tgbot) screenShopInboundPicker(chatID int64) {
	cfg, err := t.shopService.GetConfig()
	if err != nil {
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	inbounds, err := t.inboundService.GetAllInbounds()
	if err != nil || len(inbounds) == 0 {
		t.sendNotice(chatID, t.I18nBot("tgbot.noInbounds"))
		return
	}
	selected := map[int]bool{}
	for _, id := range cfg.InboundIds {
		selected[id] = true
	}
	rows := make([][]telego.InlineKeyboardButton, 0, len(inbounds)+1)
	for _, inbound := range inbounds {
		if !inbound.Enable {
			continue
		}
		label := inbound.Remark
		if label == "" {
			label = "#" + strconv.Itoa(inbound.Id)
		}
		label += " · " + string(inbound.Protocol) + ":" + strconv.Itoa(inbound.Port)
		mark := "➕ "
		if selected[inbound.Id] {
			mark = "✅ "
		}
		rows = append(rows, tu.InlineKeyboardRow(
			tu.InlineKeyboardButton(mark+label).WithCallbackData(fmt.Sprintf("%s %d", shopCallbackPick, inbound.Id))))
	}
	rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.back", cbShopSettings)))
	t.renderScreen(chatID, t.newScreen("shopSettings", t.I18nBot("tgbot.messages.shopChooseInbound"), rows...))
}

// toggleShopInbound adds or removes one inbound from the shop's selection.
func (t *Tgbot) toggleShopInbound(chatID int64, inboundID int, callbackID string) {
	cfg, err := t.shopService.GetConfig()
	if err != nil {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	next := make([]int, 0, len(cfg.InboundIds)+1)
	found := false
	for _, id := range cfg.InboundIds {
		if id == inboundID {
			found = true
			continue
		}
		next = append(next, id)
	}
	if !found {
		next = append(next, inboundID)
	}
	settings := cfg.ShopSettings
	settings.InboundIds = next
	if err := t.shopService.SaveSettings(settings); err != nil {
		logger.Warning("tgbot: cannot save the shop inbound:", err)
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopInboundSaved"))
	t.screenShopInboundPicker(chatID)
}

func (t *Tgbot) toggleShop(chatID int64, callbackID string) {
	cfg, err := t.shopService.GetConfig()
	if err != nil {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	settings := cfg.ShopSettings
	settings.Enable = !settings.Enable
	if err := t.shopService.SaveSettings(settings); err != nil {
		logger.Warning("tgbot: cannot save the shop settings:", err)
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopSettingsSaved"))
	t.screenShopSettings(chatID)
}

// askShopValue turns the next admin message into the card number or holder.
func (t *Tgbot) askShopValue(actor chatUser, state, promptKey string) {
	userStateMgr.set(actor, state)
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.back", cbShopSettings)),
	}
	t.renderScreen(actor.chatID, t.newScreen("shopSettings", t.I18nBot(promptKey), rows...))
}

// askShopPlanNew turns the next admin message into one new plan.
func (t *Tgbot) askShopPlanNew(actor chatUser) {
	userStateMgr.set(actor, shopStatePlanNew)
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.back", cbShopSetPlans)),
	}
	t.renderScreen(actor.chatID, t.newScreen("shopPlans", t.I18nBot("tgbot.messages.shopPlanAskNew"), rows...))
}

// askShopPlanEdit turns the next admin message into the edit of one plan.
func (t *Tgbot) askShopPlanEdit(actor chatUser, planID string) {
	cfg, err := t.shopService.GetConfig()
	if err != nil {
		t.sendNotice(actor.chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	plan, ok := t.shopService.FindPlan(cfg, planID)
	if !ok {
		t.sendNotice(actor.chatID, t.I18nBot("tgbot.messages.shopPlanNotFound"))
		return
	}
	userStateMgr.set(actor, shopStatePlanEdit+plan.Id)
	body := t.I18nBot("tgbot.messages.shopPlanAskEdit",
		"Title=="+plan.Title(),
		"Price=="+formatShopPrice(plan.Price),
		"Currency=="+t.I18nBot("tgbot.messages.shopCurrency"))
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.back", cbShopSetPlans)),
	}
	t.renderScreen(actor.chatID, t.newScreen("shopPlans", body, rows...))
}

// toggleShopPlan pauses or resumes one plan without deleting it.
func (t *Tgbot) toggleShopPlan(chatID int64, planID, callbackID string) {
	cfg, err := t.shopService.GetConfig()
	if err != nil {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	plan, ok := t.shopService.FindPlan(cfg, planID)
	if !ok {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopPlanNotFound"))
		t.screenShopPlans(chatID)
		return
	}
	plan.Disabled = !plan.Disabled
	if _, err := t.shopService.UpdatePlan(plan.Id, plan); err != nil {
		logger.Warning("tgbot: cannot toggle the shop plan:", err)
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopPlanSaved"))
	t.screenShopPlans(chatID)
}

// confirmShopPlanDelete asks before removing a plan, because the bot has no undo.
func (t *Tgbot) confirmShopPlanDelete(chatID int64, planID string) {
	cfg, err := t.shopService.GetConfig()
	if err != nil {
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	plan, ok := t.shopService.FindPlan(cfg, planID)
	if !ok {
		t.sendNotice(chatID, t.I18nBot("tgbot.messages.shopPlanNotFound"))
		return
	}
	body := t.I18nBot("tgbot.messages.shopPlanDeleteAsk",
		"Title=="+plan.Title(),
		"Price=="+formatShopPrice(plan.Price),
		"Currency=="+t.I18nBot("tgbot.messages.shopCurrency"))
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(
			t.btn("tgbot.buttons.shopPlanDeleteYes", shopCallbackPlanConfirm+" "+plan.Id),
			t.btn("tgbot.buttons.back", cbShopSetPlans),
		),
	}
	t.renderScreen(chatID, t.newScreen("shopPlans", body, rows...))
}

// deleteShopPlan removes the plan and redraws the list.
func (t *Tgbot) deleteShopPlan(chatID int64, planID, callbackID string) {
	if err := t.shopService.DeletePlan(planID); err != nil {
		if errors.Is(err, service.ErrShopPlanNotFound) {
			t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopPlanNotFound"))
		} else {
			logger.Warning("tgbot: cannot delete the shop plan:", err)
			t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		}
		t.screenShopPlans(chatID)
		return
	}
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopPlanDeleted"))
	t.screenShopPlans(chatID)
}

// splitShopAdminCallback parses one admin plan/inbound callback.
func splitShopAdminCallback(data string) (action, value string, ok bool) {
	for _, candidate := range []string{
		shopCallbackPick,
		shopCallbackPlanAdd,
		shopCallbackPlanEdit,
		shopCallbackPlanToggle,
		shopCallbackPlanDelete,
		shopCallbackPlanConfirm,
	} {
		if data == candidate {
			return candidate, "", true
		}
		if rest, found := strings.CutPrefix(data, candidate+" "); found && rest != "" {
			return candidate, rest, true
		}
	}
	return "", "", false
}

// handleShopAdminCallback routes the plan and inbound buttons. It returns false
// for any callback the shop does not own, so the caller can keep routing.
func (t *Tgbot) handleShopAdminCallback(chatID int64, actor chatUser, query *telego.CallbackQuery) bool {
	action, value, ok := splitShopAdminCallback(query.Data)
	if !ok {
		return false
	}
	switch action {
	case shopCallbackPick:
		inboundID, err := strconv.Atoi(value)
		if err != nil {
			t.sendCallbackAnswerTgBot(query.ID, t.I18nBot("tgbot.answers.errorOperation"))
			return true
		}
		t.toggleShopInbound(chatID, inboundID, query.ID)
	case shopCallbackPlanAdd:
		t.answerSilent(query.ID)
		t.askShopPlanNew(actor)
	case shopCallbackPlanEdit:
		t.answerSilent(query.ID)
		t.askShopPlanEdit(actor, value)
	case shopCallbackPlanToggle:
		t.toggleShopPlan(chatID, value, query.ID)
	case shopCallbackPlanDelete:
		t.answerSilent(query.ID)
		t.confirmShopPlanDelete(chatID, value)
	case shopCallbackPlanConfirm:
		t.deleteShopPlan(chatID, value, query.ID)
	}
	return true
}

// parseShopPlanInput reads one plan from "category | GB | days | price". Three
// fields (GB, days, price) are also accepted for a plan with no category; a
// lone "-" clears the category on edit.
func parseShopPlanInput(raw string) (plan service.ShopPlan, hasCategory bool, ok bool) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return service.ShopPlan{}, false, false
	}
	var fields []string
	if strings.ContainsAny(text, "|،") {
		fields = strings.FieldsFunc(text, func(r rune) bool { return r == '|' || r == '،' })
	} else {
		fields = strings.Fields(text)
	}
	cleaned := make([]string, 0, len(fields))
	for _, field := range fields {
		field = strings.TrimSpace(field)
		if field != "" {
			cleaned = append(cleaned, field)
		}
	}
	if len(cleaned) < 3 || len(cleaned) > 4 {
		return service.ShopPlan{}, false, false
	}
	category := ""
	index := 0
	if len(cleaned) == 4 {
		category = cleaned[0]
		hasCategory = true
		index = 1
	}
	gb, gbErr := strconv.ParseInt(cleaned[index], 10, 64)
	days, daysErr := strconv.Atoi(cleaned[index+1])
	price, priceErr := strconv.ParseInt(cleaned[index+2], 10, 64)
	if gbErr != nil || daysErr != nil || priceErr != nil {
		return service.ShopPlan{}, false, false
	}
	if category == "-" {
		category = ""
	}
	return service.ShopPlan{Category: category, TrafficGB: gb, Days: days, Price: price}, hasCategory, true
}

// handleShopInput stores the admin's typed value; false means the state is not
// the shop's and the caller keeps going.
func (t *Tgbot) handleShopInput(message *telego.Message, actor chatUser, state string) bool {
	switch {
	case state == shopStateCard || state == shopStateHolder:
		t.saveShopPaymentValue(message, actor, state)
		return true
	case state == shopStatePlanNew:
		t.saveShopPlanInput(message, actor, "")
		return true
	case strings.HasPrefix(state, shopStatePlanEdit):
		t.saveShopPlanInput(message, actor, strings.TrimPrefix(state, shopStatePlanEdit))
		return true
	case strings.HasPrefix(state, shopStateDiscount):
		t.saveShopDiscountCode(message, actor, strings.TrimPrefix(state, shopStateDiscount))
		return true
	case state == shopStateDiscountNew || strings.HasPrefix(state, shopStateDiscountEdit):
		t.saveShopDiscountInput(message, actor, state)
		return true
	case state == shopStatePaygGB || state == shopStatePaygDays:
		t.savePaygInput(message, actor, state)
		return true
	case strings.HasPrefix(state, shopStatePaygEdit):
		t.saveShopPaygInput(message, actor, strings.TrimPrefix(state, shopStatePaygEdit))
		return true
	case state == shopStateBlock:
		t.saveShopBlockInput(message, actor)
		return true
	}
	return false
}

// saveShopPaymentValue stores a card number or holder typed by the admin.
func (t *Tgbot) saveShopPaymentValue(message *telego.Message, actor chatUser, state string) {
	value := strings.TrimSpace(message.Text)
	if value == "" {
		t.deleteIncoming(message)
		t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.messages.shopInvalidValue"))
		return
	}
	cfg, err := t.shopService.GetConfig()
	if err != nil {
		userStateMgr.clear(actor)
		t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	settings := cfg.ShopSettings
	savedKey := "tgbot.messages.shopCardSaved"
	if state == shopStateCard {
		settings.CardNumber = value
	} else {
		settings.CardHolder = value
		savedKey = "tgbot.messages.shopHolderSaved"
	}
	if err := t.shopService.SaveSettings(settings); err != nil {
		logger.Warning("tgbot: cannot save the shop settings:", err)
		userStateMgr.clear(actor)
		t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	userStateMgr.clear(actor)
	t.deleteIncoming(message)
	t.sendNotice(message.Chat.ID, t.I18nBot(savedKey))
	t.screenShopSettings(message.Chat.ID)
}

// saveShopPlanInput creates or updates one plan from the admin's message.
func (t *Tgbot) saveShopPlanInput(message *telego.Message, actor chatUser, editID string) {
	plan, hasCategory, ok := parseShopPlanInput(message.Text)
	if !ok {
		t.deleteIncoming(message)
		t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.messages.shopInvalidValue"))
		return
	}
	savedKey := "tgbot.messages.shopPlanCreated"
	var err error
	if editID != "" {
		cfg, cfgErr := t.shopService.GetConfig()
		if cfgErr != nil {
			userStateMgr.clear(actor)
			t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.answers.errorOperation"))
			return
		}
		existing, found := t.shopService.FindPlan(cfg, editID)
		if !found {
			userStateMgr.clear(actor)
			t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.messages.shopPlanNotFound"))
			return
		}
		if !hasCategory {
			plan.Category = existing.Category
		}
		_, err = t.shopService.UpdatePlan(editID, plan)
		savedKey = "tgbot.messages.shopPlanSaved"
	} else {
		_, err = t.shopService.CreatePlan(plan)
	}
	if err != nil {
		logger.Warning("tgbot: cannot save the shop plan:", err)
		t.deleteIncoming(message)
		t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.messages.shopInvalidValue"))
		return
	}
	userStateMgr.clear(actor)
	t.deleteIncoming(message)
	t.sendNotice(message.Chat.ID, t.I18nBot(savedKey))
	t.screenShopPlans(message.Chat.ID)
}

// splitShopCallback splits "shop_plan <id>", "shop_pay <id>",
// "shop_discount <id>", "shop_discount_clear <id>", "shop_wallet_pay <id>",
// "shop_ord_resend <id>" and the renewal callbacks, which all carry an order id.
func splitShopCallback(data string) (action, value string, ok bool) {
	for _, candidate := range []string{"shop_plan", "shop_pay", cbShopDiscount, shopCallbackDiscountClear, shopCallbackWalletPay, cbShopWalletPreset, shopCallbackResend, shopCallbackOrderCancel, shopCallbackRenew, shopCallbackRenewPay, shopCallbackRenewWallet} {
		if rest, found := strings.CutPrefix(data, candidate+" "); found && rest != "" {
			return candidate, rest, true
		}
	}
	return "", "", false
}

// formatShopPrice groups the amount in thousands, which is how a price reads.
func formatShopPrice(price int64) string {
	digits := strconv.FormatInt(price, 10)
	var out strings.Builder
	for i, digit := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			out.WriteByte(',')
		}
		out.WriteRune(digit)
	}
	return out.String()
}
