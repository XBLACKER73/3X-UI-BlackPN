package tgbot

import (
	"html"
	"strconv"
	"strings"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
)

// A Telegram account that no admin has bound to a client still sees a welcome
// screen: the store is public, and "your configuration was not found" was the
// only thing a new user ever got.
const (
	cbMySubs  = "my_subs"
	cbProfile = "profile"
)

// botText returns the localized text, or the English fallback when the selected
// language file has no key yet. Without it a new key renders as an empty screen.
func (t *Tgbot) botText(key, fallback string) string {
	if msg := t.I18nBot(key); strings.TrimSpace(msg) != "" {
		return msg
	}
	return fallback
}

// botTextParams is botText for a message with template parameters. They must be
// passed to the localizer: it renders a missing one as "<no value>", and that
// literal makes Telegram refuse the whole HTML message.
func (t *Tgbot) botTextParams(key, fallback string, params ...string) string {
	if msg := t.I18nBot(key, params...); strings.TrimSpace(msg) != "" {
		return msg
	}
	return fallback
}

// shopCategoryIndex reads "shop_cat <n>" into the plan category's position.
func shopCategoryIndex(data string) (int, bool) {
	rest, found := strings.CutPrefix(data, "shop_cat ")
	if !found {
		return 0, false
	}
	index, err := strconv.Atoi(strings.TrimSpace(rest))
	if err != nil || index < 0 {
		return 0, false
	}
	return index, true
}

// userDisplayName is the buyer's first and last name, or the Telegram handle
// when the account has no name set.
func userDisplayName(user *telego.User) string {
	if user == nil {
		return ""
	}
	name := strings.TrimSpace(strings.TrimSpace(user.FirstName) + " " + strings.TrimSpace(user.LastName))
	if name != "" {
		return name
	}
	return user.Username
}

// welcomeBody is the greeting every visitor gets on /start.
func (t *Tgbot) welcomeBody(user *telego.User, configs int) string {
	name := userDisplayName(user)
	if name == "" {
		name = t.botText("tgbot.noValue", "friend")
	}
	body := t.I18nBot("tgbot.messages.welcomeClient", "Name=="+name)
	if strings.TrimSpace(body) == "" {
		body = "👋 <b>Welcome, " + html.EscapeString(name) + "!</b>\r\n" +
			"🛍 3X-UI BlackPN store\r\n\r\n" +
			"Choose an option below."
	}
	if user != nil {
		body += t.botTextParams("tgbot.messages.welcomeChatId",
			"🆔 Your ChatID: <code>"+strconv.FormatInt(user.ID, 10)+"</code>",
			"TgUserID=="+strconv.FormatInt(user.ID, 10))
	}
	if configs > 0 {
		body += t.botTextParams("tgbot.messages.welcomeConfigs",
			"📦 Active configs: "+strconv.Itoa(configs),
			"Count=="+strconv.Itoa(configs))
	}
	if cfg, _ := t.shopService.GetConfig(); cfg != nil {
		if brand := strings.TrimSpace(cfg.BrandName); brand != "" {
			body += "\r\n🏷 <b>" + html.EscapeString(brand) + "</b>"
		}
		if tagline := strings.TrimSpace(cfg.BrandTagline); tagline != "" {
			body += "\r\n" + html.EscapeString(tagline)
		}
		body += t.adText(cfg)
	}
	return body
}

// welcomeRows is the visitor's menu: profile, store, own subscriptions, guide.
func (t *Tgbot) welcomeRows() [][]telego.InlineKeyboardButton {
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(
			t.btn("tgbot.buttons.profile", cbProfile),
			t.btn("tgbot.buttons.mySubs", cbMySubs),
		),
	}
	if t.shopEnabled() {
		rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shop", cbShop)))
	}
	rows = append(rows, t.walletButtonRow()...)
	cfg, _ := t.shopService.GetConfig()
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
	rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.setupGuide", cbClientGuide)))
	return rows
}

// screenWelcome draws the landing screen for an account without a client.
func (t *Tgbot) screenWelcome(chatID int64, user *telego.User, delivery ...screenDelivery) {
	configs := 0
	if user != nil {
		if traffics, err := t.inboundService.GetClientTrafficTgBot(user.ID); err == nil {
			configs = len(traffics)
		}
	}
	t.renderScreen(chatID, t.rootScreen("main", t.welcomeBody(user, configs), t.welcomeRows()...), delivery...)
}

// screenProfile repeats who the bot thinks the visitor is, so an admin can bind
// the ChatID without asking for it.
func (t *Tgbot) screenProfile(chatID int64, user *telego.User) {
	name := userDisplayName(user)
	if name == "" {
		name = t.botText("tgbot.noValue", "-")
	}
	username := "-"
	userID := int64(0)
	if user != nil {
		userID = user.ID
		if user.Username != "" {
			username = "@" + user.Username
		}
	}
	configs := 0
	if traffics, err := t.inboundService.GetClientTrafficTgBot(userID); err == nil {
		configs = len(traffics)
	}
	cfg, _ := t.shopService.GetConfig()
	body := t.botTextParams("tgbot.messages.profileBody",
		"👤 <b>Profile</b>\r\n\r\nName: "+html.EscapeString(name)+
			"\r\nUsername: "+html.EscapeString(username)+
			"\r\nChatID: <code>"+strconv.FormatInt(userID, 10)+"</code>"+
			"\r\nConfigs: "+strconv.Itoa(configs),
		"Name=="+name, "Username=="+username,
		"TgUserID=="+strconv.FormatInt(userID, 10), "Count=="+strconv.Itoa(configs))
	if cfg != nil {
		if brand := strings.TrimSpace(cfg.BrandName); brand != "" {
			body += "\r\n🏷 <b>" + html.EscapeString(brand) + "</b>"
		}
		if tagline := strings.TrimSpace(cfg.BrandTagline); tagline != "" {
			body += "\r\n" + html.EscapeString(tagline)
		}
		body += t.adText(cfg)
	}
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.mySubs", cbMySubs)),
	}
	if t.shopEnabled() {
		rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shop", cbShop)))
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
	t.renderScreen(chatID, t.newScreen("main", body, rows...))
}

// screenMySubscriptions is the "view my subscription" button. A buyer with a
// config lands on the usual client page; one without a config learns how to get
// one instead of an error.
func (t *Tgbot) screenMySubscriptions(chatID int64, user *telego.User, delivery ...screenDelivery) {
	userID := int64(0)
	if user != nil {
		userID = user.ID
	}
	if traffics, err := t.inboundService.GetClientTrafficTgBot(userID); err == nil && len(traffics) > 0 {
		t.screenClientHome(chatID, userID, delivery...)
		return
	}
	rows := [][]telego.InlineKeyboardButton{}
	if t.shopEnabled() {
		rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shop", cbShop)))
	}
	rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shopMyOrders", cbShopOrders)))
	t.renderScreen(chatID, t.rootScreen("main",
		t.botText("tgbot.messages.mySubsEmpty",
			"📦 You have no config yet.\r\nBuy one from the store; the links arrive here after the payment is confirmed."),
		rows...), delivery...)
}
