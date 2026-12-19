package tgbot

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
)

const botCaptionLimit = 4096

type screenDelivery uint8

const (
	screenEditOrReplace screenDelivery = iota
	screenSendNew
)

type screen struct {
	msgID  int
	kind   string
	root   bool
	text   string
	rows   [][]telego.InlineKeyboardButton
	markup *telego.InlineKeyboardMarkup
	// reply is the persistent bottom keyboard a root screen installs. A message
	// carries only one reply markup, so a screen with reply never uses inline
	// buttons and is always sent as a new message (a keyboard cannot be edited
	// into an existing message).
	reply *telego.ReplyKeyboardMarkup
}

type screenStore struct {
	mu    sync.Mutex
	chats map[int64]*screen
}

var screens = &screenStore{chats: map[int64]*screen{}}

func (s *screenStore) get(chatID int64) (*screen, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sc, ok := s.chats[chatID]
	return sc, ok
}

func (s *screenStore) put(chatID int64, sc *screen) {
	s.mu.Lock()
	s.chats[chatID] = sc
	s.mu.Unlock()
}

func (s *screenStore) clear(chatID int64) {
	s.mu.Lock()
	delete(s.chats, chatID)
	s.mu.Unlock()
}

func (s *screenStore) reset() {
	s.mu.Lock()
	s.chats = map[int64]*screen{}
	s.mu.Unlock()
}

func (t *Tgbot) newScreen(kind, body string, rows ...[]telego.InlineKeyboardButton) *screen {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\n", "\r\n")
	pages := pageMessage(body, botCaptionLimit)
	text := pages[0]
	return &screen{kind: kind, text: text, rows: rows}
}

func (t *Tgbot) renderScreen(chatID int64, sc *screen, delivery ...screenDelivery) {
	if sc == nil || liveBot() == nil {
		return
	}
	if sc.reply != nil {
		sc.markup = nil
		t.replaceScreen(chatID, sc)
		return
	}
	rows := sc.rows
	if row := t.backRowIfNeeded(sc); row != nil {
		rows = append(rows, row)
	}
	sc.markup = tu.InlineKeyboard(rows...)

	sendNew := len(delivery) > 0 && delivery[0] == screenSendNew
	if prev, ok := t.screens().get(chatID); !sendNew && ok && prev.msgID != 0 {
		if t.editScreen(chatID, prev, sc) {
			sc.msgID = prev.msgID
			t.screens().put(chatID, sc)
			return
		}
	}
	t.replaceScreen(chatID, sc)
}

func (t *Tgbot) backRowIfNeeded(sc *screen) []telego.InlineKeyboardButton {
	if sc.root {
		return nil
	}
	return tu.InlineKeyboardRow(t.btn("tgbot.buttons.back", cbHome))
}

func (t *Tgbot) editScreen(chatID int64, prev *screen, next *screen) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := liveBot().EditMessageText(ctx, &telego.EditMessageTextParams{
		ChatID:      tu.ID(chatID),
		MessageID:   prev.msgID,
		Text:        next.text,
		ParseMode:   "HTML",
		ReplyMarkup: next.markup,
	})
	if err == nil || isTelegramNotModifiedError(err) {
		return true
	}
	logger.Debug("Screen not editable, replacing:", err)
	return false
}

func (t *Tgbot) replaceScreen(chatID int64, sc *screen) int {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var markup telego.ReplyMarkup
	if sc.reply != nil {
		markup = sc.reply
	} else if sc.markup != nil {
		markup = sc.markup
	}
	sent, err := liveBot().SendMessage(ctx, &telego.SendMessageParams{
		ChatID:          tu.ID(chatID),
		MessageThreadID: adminTopic(chatID),
		Text:            sc.text,
		ParseMode:       "HTML",
		ReplyMarkup:     markup,
	})
	if err != nil {
		logger.Warning("Failed to send a screen:", err)
		return 0
	}
	if prev, had := t.screens().get(chatID); had && prev.msgID != 0 {
		t.deleteOwnMessage(chatID, prev.msgID)
	}
	sc.msgID = sent.MessageID
	t.screens().put(chatID, sc)
	return sent.MessageID
}

func pageMessage(body string, limit int) []string {
	if body == "" {
		return []string{""}
	}
	var pages []string
	for len(body) > limit {
		cut := limit
		if cut > len(body) {
			cut = len(body)
		}
		pages = append(pages, body[:cut])
		body = body[cut:]
	}
	pages = append(pages, body)
	return pages
}

func (t *Tgbot) backRow() []telego.InlineKeyboardButton {
	return tu.InlineKeyboardRow(t.btn("tgbot.buttons.back", cbHome))
}

func (t *Tgbot) btn(labelKey, data string) telego.InlineKeyboardButton {
	return tu.InlineKeyboardButton(t.I18nBot(labelKey)).WithCallbackData(data)
}

func (t *Tgbot) btn2(label, data string) telego.InlineKeyboardButton {
	return tu.InlineKeyboardButton(label).WithCallbackData(data)
}

func (t *Tgbot) answerSilent(callbackID string) {
	if liveBot() == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = liveBot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: callbackID})
}

var (
	terminalCallbacksMu sync.RWMutex
	terminalCallbacks   []string
)

func registerTerminalCallbacks(data ...string) {
	terminalCallbacksMu.Lock()
	terminalCallbacks = append(terminalCallbacks, data...)
	terminalCallbacksMu.Unlock()
}

// deleteIncoming removes a message the user sent, so wizard replies don't pile up.
func (t *Tgbot) deleteIncoming(message *telego.Message) {
	if message == nil || liveBot() == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = liveBot().DeleteMessage(ctx, &telego.DeleteMessageParams{ChatID: tu.ID(message.Chat.ID), MessageID: message.MessageID})
}

// deleteIncomingID removes one of the user's own messages by id.
func (t *Tgbot) deleteIncomingID(chatID int64, messageID int) {
	if messageID == 0 {
		return
	}
	t.deleteOwnMessage(chatID, messageID)
}

// deleteScreenMessage is best-effort deletion of a tracked screen message.
func (t *Tgbot) deleteScreenMessage(chatID int64, msgID int) {
	t.deleteOwnMessage(chatID, msgID)
}

// deleteOwnMessage removes a message the bot sent; best effort.
func (t *Tgbot) deleteOwnMessage(chatID int64, msgID int) bool {
	if msgID == 0 || liveBot() == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := liveBot().DeleteMessage(ctx, &telego.DeleteMessageParams{ChatID: tu.ID(chatID), MessageID: msgID}); err != nil {
		logger.Debug("Cannot delete a bot message:", err)
		return false
	}
	return true
}

// rootScreen builds a top-level screen with no back button.
func (t *Tgbot) rootScreen(kind, body string, rows ...[]telego.InlineKeyboardButton) *screen {
	sc := t.newScreen(kind, body, rows...)
	sc.root = true
	return sc
}

// rootMenuScreen builds a top-level screen that installs the persistent bottom
// menu instead of inline navigation.
func (t *Tgbot) rootMenuScreen(kind, body string, kb *telego.ReplyKeyboardMarkup) *screen {
	sc := t.newScreen(kind, body)
	sc.root = true
	sc.reply = kb
	return sc
}

func (t *Tgbot) screens() *screenStore { return screens }

// itoa converts an int to a string without allocations.
func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

// hideButtonMarkup is a one-tap dismiss button for non-screen notices.
func hideButtonMarkup() *telego.InlineKeyboardMarkup {
	return tu.InlineKeyboard(tu.InlineKeyboardRow(
		tu.InlineKeyboardButton("🙈").WithCallbackData("hide"),
	))
}

func (t *Tgbot) hideButton() *telego.InlineKeyboardMarkup {
	return hideButtonMarkup()
}
