package tgbot

import (
	"context"
	"strings"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
)

// The main navigation lives in a persistent reply keyboard under the message
// input: every button a user needs for the next step is always one tap away,
// and screens keep inline buttons only for actions tied to that screen.
const (
	menuShop        = "shop"
	menuMySubs      = "my_subs"
	menuWallet      = "wallet"
	menuSupport     = "support"
	menuProfile     = "profile"
	menuGuide       = "guide"
	menuReferral    = "referral"
	menuAddExisting = "add_existing"
	menuUsagePayg   = "usage_payg"

	menuDashboard   = "dashboard"
	menuServer      = "server"
	menuClients     = "clients"
	menuTraffic     = "traffic"
	menuMaintenance = "maintenance"
	menuBroadcast   = "broadcast"
)

type menuItem struct {
	action string
	key    string
	label  string
}

// clientMenuItems is the customer's (and visitor's) bottom menu, in the order
// people use it: buy, see what they own, check money, get help, account, help
// with setup, then optional extras.
func (t *Tgbot) clientMenuItems() []menuItem {
	var items []menuItem
	// A disabled shop has nothing to show, so the button only appears when there
	// is something to buy; the customer menu still starts with their own subs.
	if t.shopEnabled() {
		items = append(items, menuItem{menuShop, "tgbot.menu.shop", "🛒 فروشگاه"})
	}
	items = append(items, menuItem{menuMySubs, "tgbot.menu.mySubs", "📦 اشتراک‌های من"})
	if t.walletMenuOpen() {
		items = append(items, menuItem{menuWallet, "tgbot.menu.wallet", "💰 کیف پول"})
	}
	items = append(items,
		menuItem{menuSupport, "tgbot.menu.support", "🎫 پشتیبانی"},
		menuItem{menuProfile, "tgbot.menu.profile", "👤 پروفایل"},
		menuItem{menuGuide, "tgbot.menu.guide", "📖 راهنمای نصب"},
	)
	cfg, _ := t.shopConfigOrNil()
	if cfg != nil && cfg.ReferralEnable {
		items = append(items, menuItem{menuReferral, "tgbot.menu.referral", "🎁 دعوت دوستان"})
	}
	if cfg != nil && cfg.AddExistingEnable {
		items = append(items, menuItem{menuAddExisting, "tgbot.menu.addExisting", "➕ افزودن حساب موجود"})
	}
	if cfg != nil && cfg.WalletEnable && service.UsagePaygActive() {
		items = append(items, menuItem{menuUsagePayg, "tgbot.menu.usagePayg", "🎛 پرداخت به‌ازای مصرف"})
	}
	return items
}

// adminMenuItems is the operator's bottom menu: the four sections the old home
// screen hid one tap deep, plus shop, support, broadcast and profile.
func (t *Tgbot) adminMenuItems() []menuItem {
	return []menuItem{
		{menuDashboard, "tgbot.menu.dashboard", "📊 داشبورد"},
		{menuServer, "tgbot.menu.server", "🖥 سرور"},
		{menuClients, "tgbot.menu.clients", "👥 کاربران"},
		{menuTraffic, "tgbot.menu.traffic", "🚦 ترافیک"},
		{menuShop, "tgbot.menu.shop", "🛒 فروشگاه"},
		{menuSupport, "tgbot.menu.support", "🎫 پشتیبانی"},
		{menuMaintenance, "tgbot.menu.maintenance", "⚙️ نگهداری"},
		{menuBroadcast, "tgbot.menu.broadcast", "📢 همگانی"},
		{menuProfile, "tgbot.menu.profile", "👤 پروفایل"},
	}
}

func (t *Tgbot) menuItems(level userLevel) []menuItem {
	if level == levelAdmin {
		return t.adminMenuItems()
	}
	return t.clientMenuItems()
}

// menuLabel reads a menu label with a Persian fallback, so a missing key never
// renders an empty button or breaks tap matching.
func (t *Tgbot) menuLabel(key, fallback string) string {
	if label := strings.TrimSpace(t.botText(key, fallback)); label != "" {
		return label
	}
	return fallback
}

// mainMenuKeyboard builds the persistent reply keyboard for this role. Two
// buttons per row keeps labels readable on a phone; the input placeholder says
// what the text field is for while the menu is shown.
func (t *Tgbot) mainMenuKeyboard(level userLevel) *telego.ReplyKeyboardMarkup {
	items := t.menuItems(level)
	buttons := make([]telego.KeyboardButton, 0, len(items))
	for _, item := range items {
		label := t.menuLabel(item.key, item.label)
		if strings.TrimSpace(label) == "" {
			continue
		}
		buttons = append(buttons, tu.KeyboardButton(label))
	}
	rows := tu.KeyboardCols(2, buttons...)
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
	if level == levelAdmin {
		switch action {
		case menuDashboard:
			t.screenHome(chatID, actor.userID)
		case menuServer:
			t.screenCategory(chatID, "server")
		case menuClients:
			t.screenCategory(chatID, "clients")
		case menuTraffic:
			t.screenCategory(chatID, "traffic")
		case menuMaintenance:
			t.screenCategory(chatID, "maintenance")
		case menuShop:
			t.screenShopSettings(chatID)
		case menuSupport:
			t.screenSupportAdmin(chatID)
		case menuBroadcast:
			t.startBroadcast(actor)
		case menuProfile:
			t.screenProfile(chatID, from)
		}
		return
	}
	switch action {
	case menuShop:
		t.screenShop(chatID)
	case menuMySubs:
		t.screenMySubscriptions(chatID, from)
	case menuWallet:
		t.screenWallet(chatID, actor.userID)
	case menuSupport:
		t.screenSupport(chatID, actor.userID)
	case menuProfile:
		t.screenProfile(chatID, from)
	case menuGuide:
		t.screenGuide(chatID, "")
	case menuReferral:
		t.screenShopReferral(chatID, actor.userID)
	case menuAddExisting:
		t.screenAddExisting(chatID, actor)
	case menuUsagePayg:
		t.screenUsagePayg(chatID, actor.userID, false)
	}
}

// screenClientRoot is a client's home: the greeting, the state of every
// subscription, and the persistent bottom menu. Detailed actions (links, QR,
// guide) stay one tap away behind "اشتراک‌های من".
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
