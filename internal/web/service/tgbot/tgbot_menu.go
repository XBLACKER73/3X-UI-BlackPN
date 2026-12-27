package tgbot

import (
	"context"
	"strings"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/logger"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
)

// The main navigation lives in a persistent reply keyboard under the message
// input: account, guide, support and (for admins) the admin panel.
const (
	menuAccount  = "account"
	menuGuide    = "guide"
	menuSupport  = "support"

	menuAdminPanel = "admin_panel"
)

type menuItem struct {
	action string
	key    string
	label  string
}

// clientMenuItems is the bottom menu for customers and visitors.
func (t *Tgbot) clientMenuItems() []menuItem {
	return []menuItem{
		{menuAccount, "tgbot.menu.account", "🧾 حساب کاربری من"},
		{menuGuide, "tgbot.menu.guide", "📚 آموزش"},
		{menuSupport, "tgbot.menu.support", "📞 ارتباط با پشتیبانی"},
	}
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
	rows := make([][]telego.KeyboardButton, 0, 3)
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
	appendRow(menuAccount, menuGuide)
	appendRow(menuSupport)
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
	case menuAccount:
		t.screenMySubscriptions(chatID, from)
	case menuGuide:
		t.screenGuide(chatID, "")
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

// screenAdminPanel is the admin panel hub: the sections an operator opens the
// bot for, each one tap away.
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
			t.btn("tgbot.buttons.support", cbSupport),
			t.btn("tgbot.buttons.broadcast", cbBroadcast),
		),
	}
	t.renderScreen(chatID, t.newScreen("main", body, rows...))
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
