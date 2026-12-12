package tgbot

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
)

// The shop sells one plan per order: the buyer pays outside the bot, an admin
// confirms the payment, and the bot creates and delivers the config here.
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
	shopCallbackPick    = "shopcfg_pick"

	shopStateCard   = "awaiting_shop_card"
	shopStateHolder = "awaiting_shop_holder"
	shopStatePlans  = "awaiting_shop_plans"
)

// shopEnabled is the client menu's gate: a shop without a plan or an admin's
// consent must not show up at all.
func (t *Tgbot) shopEnabled() bool {
	cfg, err := t.shopService.GetConfig()
	return err == nil && cfg.Enable && len(cfg.Plans) > 0
}

// shopPlanTitle is the button label of one plan.
func (t *Tgbot) shopPlanTitle(plan service.ShopPlan) string {
	return t.I18nBot("tgbot.messages.shopPlanLabel",
		"Traffic=="+strconv.FormatInt(plan.TrafficGB, 10),
		"Days=="+strconv.Itoa(plan.Days),
		"Price=="+formatShopPrice(plan.Price),
		"Currency=="+t.I18nBot("tgbot.messages.shopCurrency"))
}

// shopPlan resolves a plan id against the live settings; a plan removed since
// the keyboard was sent is simply gone.
func (t *Tgbot) shopPlan(planID string) (*service.ShopConfig, service.ShopPlan, bool) {
	cfg, err := t.shopService.GetConfig()
	if err != nil || !cfg.Enable {
		return nil, service.ShopPlan{}, false
	}
	plan, ok := t.shopService.FindPlan(cfg, planID)
	return cfg, plan, ok
}

// shopReady reports whether a buyer can actually pay and receive a config.
func shopReady(cfg *service.ShopConfig) bool {
	return cfg != nil && cfg.Enable && cfg.CardNumber != "" && len(cfg.InboundIds) > 0
}

func (t *Tgbot) shopStatusLabel(status string) string {
	switch status {
	case model.ShopOrderApproved:
		return t.I18nBot("tgbot.messages.shopStatusApproved")
	case model.ShopOrderRejected:
		return t.I18nBot("tgbot.messages.shopStatusRejected")
	default:
		return t.I18nBot("tgbot.messages.shopStatusPending")
	}
}

// screenShop is the client's plan list: the categories first, then every plan
// that has no category. A shop with no categories keeps the flat list.
func (t *Tgbot) screenShop(chatID int64) {
	cfg, err := t.shopService.GetConfig()
	if err != nil || !shopReady(cfg) {
		t.renderScreen(chatID, t.newScreen("shop", t.I18nBot("tgbot.messages.shopDisabled")))
		return
	}
	rows := make([][]telego.InlineKeyboardButton, 0, len(cfg.Plans)+2)
	for index, category := range service.ShopCategories(cfg.Plans) {
		rows = append(rows, tu.InlineKeyboardRow(
			tu.InlineKeyboardButton("📁 "+category).WithCallbackData(fmt.Sprintf("shop_cat %d", index))))
	}
	for _, plan := range service.PlansInCategory(cfg.Plans, "") {
		rows = append(rows, tu.InlineKeyboardRow(
			tu.InlineKeyboardButton(t.shopPlanTitle(plan)).WithCallbackData(t.encodeQuery("shop_plan "+plan.Id))))
	}
	rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopMyOrders", cbShopOrders)))
	t.renderScreen(chatID, t.newScreen("shop", t.I18nBot("tgbot.messages.shopChoosePlan"), rows...))
}

// screenShopCategory shows the plans filed under one category.
func (t *Tgbot) screenShopCategory(chatID int64, index int) {
	cfg, err := t.shopService.GetConfig()
	if err != nil || !shopReady(cfg) {
		t.sendNotice(chatID, t.I18nBot("tgbot.messages.shopDisabled"))
		return
	}
	categories := service.ShopCategories(cfg.Plans)
	if index < 0 || index >= len(categories) {
		t.screenShop(chatID)
		return
	}
	category := categories[index]
	plans := service.PlansInCategory(cfg.Plans, category)
	rows := make([][]telego.InlineKeyboardButton, 0, len(plans)+1)
	for _, plan := range plans {
		rows = append(rows, tu.InlineKeyboardRow(
			tu.InlineKeyboardButton(t.shopPlanTitle(plan)).WithCallbackData(t.encodeQuery("shop_plan "+plan.Id))))
	}
	rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shop", cbShop)))
	t.renderScreen(chatID, t.newScreen("shop", "📁 <b>"+category+"</b>", rows...))
}

// screenShopConfirm shows the card and the exact amount before anything is ordered.
func (t *Tgbot) screenShopConfirm(chatID int64, planID string) {
	cfg, plan, ok := t.shopPlan(planID)
	if !ok || !shopReady(cfg) {
		t.sendNotice(chatID, t.I18nBot("tgbot.messages.shopDisabled"))
		return
	}
	holder := cfg.CardHolder
	if holder == "" {
		holder = t.I18nBot("tgbot.noValue")
	}
	body := t.I18nBot("tgbot.messages.shopConfirm",
		"Title=="+t.shopPlanTitle(plan),
		"Traffic=="+strconv.FormatInt(plan.TrafficGB, 10),
		"Days=="+strconv.Itoa(plan.Days),
		"Price=="+formatShopPrice(plan.Price),
		"Currency=="+t.I18nBot("tgbot.messages.shopCurrency"),
		"Card=="+cfg.CardNumber,
		"Holder=="+holder)
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopPay", t.encodeQuery("shop_pay "+plan.Id))),
	}
	t.renderScreen(chatID, t.newScreen("shop", body, rows...))
}

// shopBuy records the order and asks the admins to confirm the payment.
func (t *Tgbot) shopBuy(chatID, userID int64, planID, callbackID string) {
	cfg, plan, ok := t.shopPlan(planID)
	if !ok || !shopReady(cfg) {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopDisabled"))
		return
	}
	order, err := t.shopService.CreateOrder(userID, plan, cfg.InboundIds)
	if errors.Is(err, service.ErrShopOrderPending) {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopOrderExists"))
		return
	}
	if err != nil {
		logger.Warning("tgbot: cannot create a shop order:", err)
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	t.notifyAdminsShopOrder(order)
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.successfulOperation"))
	t.renderScreen(chatID, t.newScreen("shop",
		t.I18nBot("tgbot.messages.shopOrderCreated", "Order=="+strconv.Itoa(order.Id)),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopMyOrders", cbShopOrders))))
}

// notifyAdminsShopOrder posts the order with its approve and reject buttons.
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
	t.SendMsgToTgbotAdmins(body, markup)
}

// approveShopOrder claims the order, creates the client and delivers its links.
func (t *Tgbot) approveShopOrder(chatID int64, orderID int, callbackID string) {
	order, err := t.shopService.GetOrder(orderID)
	if err != nil || order.Status != model.ShopOrderPending {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	inboundIDs := []int{}
	if strings.TrimSpace(order.InboundIds) != "" {
		_ = json.Unmarshal([]byte(order.InboundIds), &inboundIDs)
	}
	if len(inboundIDs) == 0 && order.InboundId > 0 {
		inboundIDs = []int{order.InboundId}
	}
	if len(inboundIDs) == 0 {
		if cfg, err := t.shopService.GetConfig(); err == nil {
			inboundIDs = append([]int{}, cfg.InboundIds...)
		}
	}
	validIDs := make([]int, 0, len(inboundIDs))
	for _, id := range inboundIDs {
		if inbound, err := t.inboundService.GetInbound(id); err == nil && inbound != nil {
			validIDs = append(validIDs, inbound.Id)
		}
	}
	if len(validIDs) == 0 {
		t.shopOrderFailed(order, t.I18nBot("tgbot.messages.shopNoInbound"))
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	email := t.newShopEmail(order.TgUserID)
	claimed, err := t.shopService.ClaimOrder(orderID, email)
	if err != nil || !claimed {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	needRestart, err := t.clientService.Create(&t.inboundService, &service.ClientCreatePayload{
		Client: model.Client{
			Email:      email,
			Enable:     true,
			TotalGB:    order.TrafficGB * 1024 * 1024 * 1024,
			ExpiryTime: time.Now().AddDate(0, 0, order.Days).UnixMilli(),
			TgID:       order.TgUserID,
			SubID:      t.randomLowerAndNum(16),
			Comment:    "shop order #" + strconv.Itoa(order.Id),
		},
		InboundIds: validIDs,
	})
	if needRestart {
		t.xrayService.SetToNeedRestart()
	}
	if err != nil {
		if reopenErr := t.shopService.ReopenOrder(orderID); reopenErr != nil {
			logger.Warning("tgbot: cannot reopen shop order", orderID, reopenErr)
		}
		t.shopOrderFailed(order, err.Error())
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	order.Email = email
	t.deliverShopOrder(order)
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.shopApproved", "Order=="+strconv.Itoa(order.Id)))
	t.screenShopOrders(chatID)
}

func (t *Tgbot) shopOrderFailed(order *model.ShopOrder, reason string) {
	logger.Warning("tgbot: shop order", order.Id, "failed:", reason)
	t.SendMsgToTgbotAdmins(t.I18nBot("tgbot.messages.shopOrderFailedAdmin",
		"Order=="+strconv.Itoa(order.Id), "Error=="+reason))
}

// rejectShopOrder cancels the order and tells the buyer.
func (t *Tgbot) rejectShopOrder(chatID int64, orderID int, callbackID string) {
	order, err := t.shopService.GetOrder(orderID)
	if err != nil || order.Status != model.ShopOrderPending {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	rejected, err := t.shopService.RejectOrder(orderID)
	if err != nil || !rejected {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	t.SendMsgToTgbot(order.TgUserID, t.I18nBot("tgbot.messages.shopOrderRejectedUser", "Order=="+strconv.Itoa(order.Id)))
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.shopRejected", "Order=="+strconv.Itoa(order.Id)))
	t.screenShopOrders(chatID)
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
	t.SendMsgToTgbot(order.TgUserID, t.I18nBot("tgbot.messages.shopOrderRejectedUser",
		"Order=="+strconv.Itoa(order.Id)))
}

// deliverShopOrder sends the buyer the subscription and its links.
func (t *Tgbot) deliverShopOrder(order *model.ShopOrder) {
	subURL, _, err := t.buildSubscriptionURLs(order.Email)
	if err != nil || subURL == "" {
		t.SendMsgToTgbot(order.TgUserID, t.I18nBot("tgbot.messages.shopOrderApprovedUser",
			"Order=="+strconv.Itoa(order.Id), "Email=="+order.Email, "URL=="+t.I18nBot("tgbot.noValue")))
		return
	}
	t.SendMsgToTgbot(order.TgUserID, t.I18nBot("tgbot.messages.shopOrderApprovedUser",
		"Order=="+strconv.Itoa(order.Id), "Email=="+order.Email, "URL=="+subURL))
	links, err := t.clientSubLinks(order.Email, subURL)
	if err != nil || len(links) == 0 {
		return
	}
	var body strings.Builder
	for _, link := range links {
		body.WriteString("<code>" + html.EscapeString(link) + "</code>\r\n")
	}
	t.SendMsgToTgbot(order.TgUserID, body.String())
}

// newShopEmail builds an unbound client email for a buyer, retrying on a clash.
func (t *Tgbot) newShopEmail(tgUserID int64) string {
	prefix := "tg" + strconv.FormatInt(tgUserID, 10)
	for range 3 {
		email := prefix + "-" + t.randomLowerAndNum(6)
		if _, _, err := t.inboundService.GetClientByEmail(email); err != nil {
			return email
		}
	}
	return prefix + "-" + t.randomLowerAndNum(10)
}

// screenMyOrders is the buyer's own order history.
func (t *Tgbot) screenMyOrders(chatID, userID int64) {
	orders, err := t.shopService.OrdersOfUser(userID, 10)
	if err != nil || len(orders) == 0 {
		var orderRows [][]telego.InlineKeyboardButton
		if t.shopEnabled() {
			orderRows = append(orderRows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shop", cbShop)))
		}
		t.renderScreen(chatID, t.newScreen("shop", t.I18nBot("tgbot.messages.shopNoOrders"), orderRows...))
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
	}
	var orderRows [][]telego.InlineKeyboardButton
	if t.shopEnabled() {
		orderRows = append(orderRows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shop", cbShop)))
	}
	t.renderScreen(chatID, t.newScreen("shop", body.String(), orderRows...))
}

// screenShopOrders is the admin's pending-order list.
func (t *Tgbot) screenShopOrders(chatID int64) {
	orders, err := t.shopService.PendingOrders()
	if err != nil {
		logger.Warning("tgbot: cannot read the shop orders:", err)
	}
	var body strings.Builder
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
	rows := make([][]telego.InlineKeyboardButton, 0, len(orders))
	for _, order := range orders {
		id := strconv.Itoa(order.Id)
		rows = append(rows, tu.InlineKeyboardRow(
			tu.InlineKeyboardButton(t.I18nBot("tgbot.buttons.shopApprove")+" #"+id).
				WithCallbackData(shopCallbackApprove+" "+id),
			tu.InlineKeyboardButton(t.I18nBot("tgbot.buttons.shopReject")+" #"+id).
				WithCallbackData(shopCallbackReject+" "+id),
		))
	}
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
	body := t.I18nBot("tgbot.messages.shopSettingsBody",
		"Status=="+status,
		"Card=="+card,
		"Holder=="+holder,
		"Inbound=="+inbound,
		"Plans=="+strconv.Itoa(len(cfg.Plans)))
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
	}
	t.renderScreen(chatID, t.newScreen("shopOrders", body, rows...))
}

// screenShopInboundPicker lists the enabled inbounds a plan may sell.
func (t *Tgbot) screenShopInboundPicker(chatID int64) {
	inbounds, err := t.inboundService.GetAllInbounds()
	if err != nil || len(inbounds) == 0 {
		t.sendNotice(chatID, t.I18nBot("tgbot.noInbounds"))
		return
	}
	rows := make([][]telego.InlineKeyboardButton, 0, len(inbounds))
	for _, inbound := range inbounds {
		if !inbound.Enable {
			continue
		}
		label := inbound.Remark
		if label == "" {
			label = "#" + strconv.Itoa(inbound.Id)
		}
		label += " · " + string(inbound.Protocol) + ":" + strconv.Itoa(inbound.Port)
		rows = append(rows, tu.InlineKeyboardRow(
			tu.InlineKeyboardButton(label).WithCallbackData(fmt.Sprintf("%s %d", shopCallbackPick, inbound.Id))))
	}
	t.renderScreen(chatID, t.newScreen("shopOrders", t.I18nBot("tgbot.messages.shopChooseInbound"), rows...))
}

func (t *Tgbot) setShopInbound(chatID int64, inboundID int, callbackID string) {
	cfg, err := t.shopService.GetConfig()
	if err != nil {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	cfg.InboundIds = []int{inboundID}
	if err := t.shopService.SaveConfig(cfg); err != nil {
		logger.Warning("tgbot: cannot save the shop inbound:", err)
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopInboundSaved"))
	t.screenShopSettings(chatID)
}

func (t *Tgbot) toggleShop(chatID int64, callbackID string) {
	cfg, err := t.shopService.GetConfig()
	if err != nil {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	cfg.Enable = !cfg.Enable
	if err := t.shopService.SaveConfig(cfg); err != nil {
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
	t.renderScreen(actor.chatID, t.newScreen("shopOrders", t.I18nBot(promptKey), rows...))
}

// askShopPlans turns the next admin message into the whole plan list.
func (t *Tgbot) askShopPlans(actor chatUser) {
	userStateMgr.set(actor, shopStatePlans)
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.back", cbShopSettings)),
	}
	t.renderScreen(actor.chatID, t.newScreen("shopOrders", t.I18nBot("tgbot.messages.shopAskPlans"), rows...))
}

// parseShopPlans reads "GB, days, price" per line; one bad line rejects the
// whole list so a half-entered price list never goes on sale.
func parseShopPlans(raw string) ([]service.ShopPlan, bool) {
	plans := make([]service.ShopPlan, 0)
	seen := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.FieldsFunc(line, func(r rune) bool {
			return r == ',' || r == '،' || r == ' '
		})
		if len(fields) != 3 {
			return nil, false
		}
		gb, gbErr := strconv.ParseInt(fields[0], 10, 64)
		days, daysErr := strconv.Atoi(fields[1])
		price, priceErr := strconv.ParseInt(fields[2], 10, 64)
		if gbErr != nil || daysErr != nil || priceErr != nil || gb <= 0 || days <= 0 || price < 0 {
			return nil, false
		}
		id := fmt.Sprintf("%dgb-%dd", gb, days)
		if seen[id] {
			return nil, false
		}
		seen[id] = true
		plans = append(plans, service.ShopPlan{Id: id, TrafficGB: gb, Days: days, Price: price})
	}
	if len(plans) == 0 {
		return nil, false
	}
	return plans, true
}

// handleShopInput stores the admin's typed value; false means the state is not
// the shop's and the caller keeps going.
func (t *Tgbot) handleShopInput(message *telego.Message, actor chatUser, state string) bool {
	if state != shopStateCard && state != shopStateHolder && state != shopStatePlans {
		return false
	}
	value := strings.TrimSpace(message.Text)
	cfg, err := t.shopService.GetConfig()
	if err != nil {
		userStateMgr.clear(actor)
		t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.answers.errorOperation"))
		return true
	}
	if value == "" && state != shopStatePlans {
		t.deleteIncoming(message)
		t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.messages.shopInvalidValue"))
		return true
	}
	savedKey := "tgbot.messages.shopCardSaved"
	switch state {
	case shopStateCard:
		cfg.CardNumber = value
	case shopStateHolder:
		cfg.CardHolder = value
		savedKey = "tgbot.messages.shopHolderSaved"
	case shopStatePlans:
		plans, ok := parseShopPlans(message.Text)
		if !ok {
			t.deleteIncoming(message)
			t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.messages.shopInvalidValue"))
			return true
		}
		cfg.Plans = plans
		savedKey = "tgbot.messages.shopPlansSaved"
	}
	if err := t.shopService.SaveConfig(cfg); err != nil {
		logger.Warning("tgbot: cannot save the shop settings:", err)
		userStateMgr.clear(actor)
		t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.answers.errorOperation"))
		return true
	}
	userStateMgr.clear(actor)
	t.deleteIncoming(message)
	t.sendNotice(message.Chat.ID, t.I18nBot(savedKey))
	t.screenShopSettings(message.Chat.ID)
	return true
}

// splitShopCallback splits "shop_plan <id>" and "shop_pay <id>".
func splitShopCallback(data string) (action, value string, ok bool) {
	for _, candidate := range []string{"shop_plan", "shop_pay"} {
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
