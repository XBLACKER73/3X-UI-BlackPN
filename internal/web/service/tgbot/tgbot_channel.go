package tgbot

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
)

// shopChannelGateTTL is how long a membership answer is trusted. Telegram is
// asked at most once per buyer per window, so a tap does not wait on the API and
// the bot is not rate limited by a busy shop.
const shopChannelGateTTL = 2 * time.Minute

type shopChannelGateVerdict struct {
	allowed bool
	until   time.Time
}

// shopChannelGateCache remembers each buyer's last membership answer.
var shopChannelGateCache sync.Map

// clearShopChannelGateCache drops every remembered answer.
func clearShopChannelGateCache() {
	shopChannelGateCache.Range(func(key, _ any) bool {
		shopChannelGateCache.Delete(key)
		return true
	})
}

// shopChannelChatID turns the stored channel into the shape getChatMember wants.
func shopChannelChatID(id string) telego.ChatID {
	if strings.HasPrefix(id, "@") {
		return telego.ChatID{Username: id}
	}
	if parsed, err := strconv.ParseInt(id, 10, 64); err == nil {
		return telego.ChatID{ID: parsed}
	}
	return telego.ChatID{Username: id}
}

// shopChannelJoinLink is where a buyer who has not joined is sent: the stored
// invite link when there is one, otherwise the public address of the username.
func shopChannelJoinLink(cfg *service.ShopConfig) string {
	if cfg == nil {
		return ""
	}
	if link := strings.TrimSpace(cfg.ChannelGateLink); link != "" {
		return link
	}
	if strings.HasPrefix(cfg.ChannelGateID, "@") {
		return "https://t.me/" + strings.TrimPrefix(cfg.ChannelGateID, "@")
	}
	return ""
}

// shopChannelAllows reports whether the buyer may order. A switched-off gate, an
// unset channel and a bot that is not running all let the buyer through, and so
// does a check Telegram cannot answer: a missing admin right is the
// administrator's problem to fix, but it must not silently close the shop.
func (t *Tgbot) shopChannelAllows(cfg *service.ShopConfig, userID int64) bool {
	if cfg == nil || !cfg.ChannelGateEnable || cfg.ChannelGateID == "" {
		return true
	}
	now := time.Now()
	if cached, ok := shopChannelGateCache.Load(userID); ok {
		if verdict, ok := cached.(shopChannelGateVerdict); ok && now.Before(verdict.until) {
			return verdict.allowed
		}
	}
	if liveBot() == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	member, err := liveBot().GetChatMember(ctx, &telego.GetChatMemberParams{
		ChatID: shopChannelChatID(cfg.ChannelGateID),
		UserID: userID,
	})
	if err != nil {
		logger.Warning("tgbot: cannot check the shop channel membership:", err)
		return true
	}
	allowed := member.MemberIsMember()
	shopChannelGateCache.Store(userID, shopChannelGateVerdict{
		allowed: allowed,
		until:   now.Add(shopChannelGateTTL),
	})
	return allowed
}

// requireShopChannel is the gate in front of every paid action: it answers the
// tap, explains the condition and offers the way to join. The caller stops when
// it reports false.
func (t *Tgbot) requireShopChannel(chatID, userID int64, callbackID string) bool {
	cfg, err := t.shopService.GetConfig()
	if err != nil {
		return true
	}
	if t.shopChannelAllows(cfg, userID) {
		return true
	}
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopChannelGateAlert"))
	rows := make([][]telego.InlineKeyboardButton, 0, 2)
	if link := shopChannelJoinLink(cfg); link != "" {
		rows = append(rows, tu.InlineKeyboardRow(
			tu.InlineKeyboardButton(t.I18nBot("tgbot.buttons.shopChannelJoin")).WithURL(link)))
	}
	rows = append(rows, tu.InlineKeyboardRow(t.btn("tgbot.buttons.shop", cbShop)))
	t.renderScreen(chatID, t.newScreen("shop", t.I18nBot("tgbot.messages.shopChannelGate"), rows...))
	return false
}
