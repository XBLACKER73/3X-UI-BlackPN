package tgbot

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
)

// The main navigation lives in a persistent reply keyboard under the message
// input, laid out like the ShopVPN bot: buy, free trial, my account, tutorial,
// referral, contact support and (for admins) the admin panel.
const (
	menuShop     = "shop"
	menuTrial    = "trial"
	menuAccount  = "account"
	menuGuide    = "guide"
	menuReferral = "referral"
	menuSupport  = "support"

	menuAdminPanel = "admin_panel"
)

type menuItem struct {
	action string
	key    string
	label  string
}

// clientMenuItems is the bottom menu for customers and visitors, in the order
// people use it: buy, try for free, check their account, learn, invite friends,
// then reach support.
func (t *Tgbot) clientMenuItems() []menuItem {
	var items []menuItem
	if t.shopEnabled() {
		items = append(items, menuItem{menuShop, "tgbot.menu.buy", "🛒 خرید کانفیگ"})
		if t.trialOfferAvailable() {
			items = append(items, menuItem{menuTrial, "tgbot.menu.trial", "🧪 کانفیگ تست رایگان"})
		}
	}
	items = append(items,
		menuItem{menuAccount, "tgbot.menu.account", "🧾 حساب کاربری من"},
		menuItem{menuGuide, "tgbot.menu.guide", "📚 آموزش"},
	)
	cfg, _ := t.shopConfigOrNil()
	if cfg != nil && cfg.ReferralEnable {
		items = append(items, menuItem{menuReferral, "tgbot.menu.referral", "🤝 زیرمجموعه‌گیری من"})
	}
	items = append(items, menuItem{menuSupport, "tgbot.menu.support", "📞 ارتباط با پشتیبانی"})
	return items
}

// adminMenuItems is the operator's bottom menu: the customer menu every admin
// also needs, plus one way into the admin panel.
func (t *Tgbot) adminMenuItems() []menuItem {
	items := t.clientMenuItems()
	return append(items, menuItem{menuAdminPanel, "tgbot.menu.adminPanel", "⚙️ پنل مدیریت"})
}

func (t *Tgbot) menuItems(level userLevel) []menuItem {
	if level == levelAdmin {
		return t.adminMenuItems()
	}
	return t.clientMenuItems()
}

// trialOfferAvailable reports whether the shop currently offers a free trial.
func (t *Tgbot) trialOfferAvailable() bool {
	cfg, err := t.shopService.GetConfig()
	if err != nil || !shopReady(cfg) {
		return false
	}
	_, ok := t.shopService.TrialPlan(cfg)
	return ok
}

// menuLabel reads a menu label with a Persian fallback, so a missing key never
// renders an empty button or breaks tap matching.
func (t *Tgbot) menuLabel(key, fallback string) string {
	if label := strings.TrimSpace(t.botText(key, fallback)); label != "" {
		return label
	}
	return fallback
}

// mainMenuKeyboard builds the persistent two-column reply keyboard for this role.
// The admin panel stays on its own final row and only admins receive it.
func (t *Tgbot) mainMenuKeyboard(level userLevel) *telego.ReplyKeyboardMarkup {
	labels := make(map[string]string)
	for _, item := range t.menuItems(level) {
		if label := strings.TrimSpace(t.menuLabel(item.key, item.label)); label != "" {
			labels[item.action] = label
		}
	}
	rows := make([][]telego.KeyboardButton, 0, 4)
	appendRow := func(actions ...string) {
		row := make([]telego.KeyboardButton, 0, len(actions))
		for _, action := range actions {
			if label, ok := labels[action]; ok {
				row = append(row, tu.KeyboardButton(label))
			}
		}
		if len(row) > 0 {
			rows = append(rows, row)
		}
	}
	appendRow(menuShop, menuTrial)
	appendRow(menuAccount, menuGuide)
	appendRow(menuReferral, menuSupport)
	appendRow(menuAdminPanel)
	kb := tu.Keyboard(rows...).WithResizeKeyboard().WithIsPersistent()
	if placeholder := t.menuLabel("tgbot.menu.placeholder", "✍️ پیام یا دستور خود را بنویسید…"); placeholder != "" {
		kb = kb.WithInputFieldPlaceholder(placeholder)
	}
	return kb
}

// replyMenuAction maps a pressed bottom-menu button back to its action. A
// visitor and a client share the same menu, so the labels must be compared with
// the same fallback the keyboard was built from.
func (t *Tgbot) replyMenuAction(text string, level userLevel) (string, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", false
	}
	for _, item := range t.menuItems(level) {
		if strings.TrimSpace(t.menuLabel(item.key, item.label)) == text {
			return item.action, true
		}
	}
	return "", false
}

func (t *Tgbot) shopConfigOrNil() (*service.ShopConfig, error) {
	cfg, err := t.shopService.GetConfig()
	if err != nil {
		return nil, err
	}
	return cfg, nil
}

func (t *Tgbot) walletMenuOpen() bool {
	return t.walletOpen()
}

// handleReplyMenu consumes a tap on the bottom menu. The tapped message is
// removed and any open wizard or broadcast prompt is dropped first, so a menu
// tap always goes where it says instead of feeding a half-finished flow.
func (t *Tgbot) handleReplyMenu(message *telego.Message, actor chatUser, level userLevel) bool {
	if message == nil || message.From == nil || sentForChat(message) || message.Chat.Type != "private" {
		return false
	}
	action, ok := t.replyMenuAction(message.Text, level)
	if !ok {
		return false
	}
	t.deleteIncoming(message)
	userStateMgr.clear(actor)
	t.clearBroadcastPrompt(actor)
	t.dispatchReplyMenu(message.Chat.ID, actor, message.From, level, action)
	return true
}

func (t *Tgbot) dispatchReplyMenu(chatID int64, actor chatUser, from *telego.User, level userLevel, action string) {
	isAdmin := level == levelAdmin
	switch action {
	case menuShop:
		t.screenShop(chatID)
	case menuTrial:
		t.startShopTrial(chatID, actor.userID, "")
	case menuAccount:
		t.screenAccountHub(chatID, from)
	case menuGuide:
		t.screenGuide(chatID, "")
	case menuReferral:
		t.screenShopReferral(chatID, actor.userID)
	case menuSupport:
		if isAdmin {
			t.screenSupportAdmin(chatID)
		} else {
			t.screenSupport(chatID, actor.userID)
		}
	case menuAdminPanel:
		if isAdmin {
			t.screenAdminPanel(chatID, actor.userID)
		}
	}
}

// screenAccountHub is the "🧾 حساب کاربری من" screen, modelled on ShopVPN: a
// short identity and wallet summary on top, then every personal area as one
// inline button. The bottom menu stays under the input.
func (t *Tgbot) screenAccountHub(chatID int64, user *telego.User) {
	userID := int64(0)
	username := t.botText("tgbot.noValue", "—")
	if user != nil {
		userID = user.ID
		if strings.TrimSpace(user.Username) != "" {
			username = "@" + user.Username
		}
	}
	currency := t.I18nBot("tgbot.messages.shopCurrency")
	balance, _ := t.shopService.WalletBalance(userID)
	orders, _ := t.shopService.OrdersOfUser(userID, 1000)
	body := t.botTextParams("tgbot.messages.accountBody",
		"🧾 حساب کاربری من\n\n🆔 شناسه کاربری: <code>"+strconv.FormatInt(userID, 10)+"</code>"+
			"\n👤 نام کاربری: "+username+
			"\n👛 موجودی کیف پول: "+formatShopPrice(balance)+" "+currency+
			"\n📦 تعداد سفارش‌ها: "+strconv.Itoa(len(orders)),
		"TgUserID=="+strconv.FormatInt(userID, 10),
		"Username=="+username,
		"Balance=="+formatShopPrice(balance),
		"Currency=="+currency,
		"Count=="+strconv.Itoa(len(orders)))
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btnLabel("tgbot.buttons.accountOrders", "📦 سرویس‌ها و سفارش‌های من", cbMySubs)),
		tu.InlineKeyboardRow(t.btnLabel("tgbot.menu.guide", "📚 آموزش", cbClientGuide)),
	}
	cfg, _ := t.shopConfigOrNil()
	if cfg != nil && cfg.ReferralEnable {
		rows = append(rows, tu.InlineKeyboardRow(
			t.btnLabel("tgbot.menu.referral", "🤝 زیرمجموعه‌گیری من", cbShopReferral)))
	}
	if t.walletMenuOpen() {
		rows = append(rows, tu.InlineKeyboardRow(
			t.btnLabel("tgbot.buttons.accountWallet", "👛 کیف پول من", cbShopWallet)))
	}
	if cfg != nil && cfg.WalletEnable && service.UsagePaygActive() {
		rows = append(rows, tu.InlineKeyboardRow(
			t.btnLabel("tgbot.menu.usagePayg", "🎛 پرداخت به‌ازای مصرف", cbUsagePayg)))
	}
	if row := t.addExistingRowFor(cfg); row != nil {
		rows = append(rows, row)
	}
	t.renderScreen(chatID, t.newScreen("main", body, rows...))
}

// screenAdminPanel is the ⚙️ پنل مدیریت hub: the sections an operator opens the
// bot for, each one tap away, while the bottom menu keeps its place.
func (t *Tgbot) screenAdminPanel(chatID, userID int64) {
	title := t.menuLabel("tgbot.menu.adminPanel", "⚙️ پنل مدیریت")
	body := "<b>" + title + "</b>\n\n" + t.homeSummary()
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(
			t.btn("tgbot.buttons.catServer", cbCatServer),
			t.btn("tgbot.buttons.catClients", cbCatClients),
		),
		tu.InlineKeyboardRow(
			t.btn("tgbot.buttons.catTraffic", cbCatTraffic),
			t.btn("tgbot.buttons.catMaintenance", cbCatMaintenance),
		),
		tu.InlineKeyboardRow(
			t.btn("tgbot.buttons.shopSettings", cbShopSettings),
			t.btn("tgbot.buttons.shopOrders", cbShopOrders),
		),
		tu.InlineKeyboardRow(
			t.btn("tgbot.buttons.support", cbSupport),
			t.btn("tgbot.buttons.broadcast", cbBroadcast),
		),
	}
	t.renderScreen(chatID, t.newScreen("main", body, rows...))
}

// screenClientRoot is a client's home: the greeting, the state of every
// subscription, and the persistent bottom menu. Detailed actions (links, QR,
// guide) stay one tap away behind "حساب کاربری من".
func (t *Tgbot) screenClientRoot(chatID int64, user *telego.User, delivery ...screenDelivery) {
	userID := int64(0)
	if user != nil {
		userID = user.ID
	}
	traffics, _ := t.inboundService.GetClientTrafficTgBot(userID)
	body := t.welcomeBody(user, len(traffics))
	for _, traffic := range traffics {
		body += "\n\n" + t.clientCard(traffic)
	}
	level := t.levelOf(userID)
	if level == levelAdmin {
		level = levelClient
	}
	t.renderScreen(chatID, t.rootMenuScreen("main", body, t.mainMenuKeyboard(level)), delivery...)
}

// sendNoticeWithMainMenu sends a result line and restores the bottom menu in
// the same message. It is used after a reply-keyboard picker (Telegram user
// selection) replaces the menu with its own keyboard.
func (t *Tgbot) sendNoticeWithMainMenu(chatID, userID int64, text string) {
	if liveBot() == nil || text == "" {
		return
	}
	level := t.levelOf(userID)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := liveBot().SendMessage(ctx, &telego.SendMessageParams{
		ChatID:          tu.ID(chatID),
		MessageThreadID: adminTopic(chatID),
		Text:            text,
		ParseMode:       "HTML",
		ReplyMarkup:     t.mainMenuKeyboard(level),
	}); err != nil {
		logger.Warning("Failed to send a notice with the main menu:", err)
	}
}
