package tgbot

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/web/locale"

	"github.com/mymmrac/telego"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"golang.org/x/text/language"
)

// welcomeLocalizer installs the real shipped welcome strings, which are Go
// templates: the bug this guards only appears with a template, because a
// parameter the code forgets to pass renders as the literal "<no value>" and
// Telegram then rejects the whole HTML caption.
func welcomeLocalizer(t *testing.T) {
	t.Helper()
	bundle := i18n.NewBundle(language.MustParse("en-US"))
	bundle.RegisterUnmarshalFunc("json", json.Unmarshal)
	_ = bundle.AddMessages(language.MustParse("en-US"),
		&i18n.Message{ID: "tgbot.messages.welcomeClient", Other: "👋 <b>Welcome, {{ .Name }}!</b>\r\n\r\nChoose an option below."},
		&i18n.Message{ID: "tgbot.messages.welcomeChatId", Other: "\r\n🆔 Your ChatID: <code>{{ .TgUserID }}</code>\r\n"},
		&i18n.Message{ID: "tgbot.messages.welcomeConfigs", Other: "📦 Active configs: {{ .Count }}\r\n"},
		&i18n.Message{ID: "tgbot.messages.profileBody", Other: "👤 <b>Profile</b>\r\n\r\nName: {{ .Name }}\r\nUsername: {{ .Username }}\r\nChatID: <code>{{ .TgUserID }}</code>\r\nConfigs: {{ .Count }}"},
		&i18n.Message{ID: "tgbot.noValue", Other: "—"},
	)
	orig := locale.SwapBotLocalizer(i18n.NewLocalizer(bundle, "en-US"))
	t.Cleanup(func() { locale.SwapBotLocalizer(orig) })
}

// A stranger's greeting carries the ChatID they were given; the id must reach
// the message as digits, never as an unrendered template value.
func TestWelcomeBodyFillsItsTemplateValues(t *testing.T) {
	welcomeLocalizer(t)
	tb := &Tgbot{}

	body := tb.welcomeBody(&telego.User{ID: 123456789, FirstName: "Nima"}, 2)

	if strings.Contains(body, "<no value>") {
		t.Fatalf("body = %q, a template value was never filled", body)
	}
	if strings.Contains(body, "{{") {
		t.Fatalf("body = %q, a template placeholder survived", body)
	}
	for _, want := range []string{"123456789", "Nima", "Active configs: 2"} {
		if !strings.Contains(body, want) {
			t.Errorf("body = %q, want %q in it", body, want)
		}
	}
}

// A stranger's /start is the screen that silently failed: Telegram refused the
// caption as invalid HTML, so the user got nothing at all.
func TestStrangerStartCaptionHasNoInvalidHTML(t *testing.T) {
	srv, calls := recordingServer(t, false)
	swapTestBot(t, srv.URL)
	defer srv.Close()
	resetScreenArt()
	welcomeLocalizer(t)
	setTestAdmins(t, 1)

	tb := initReportDB(t)

	tb.answerCommand(&telego.Message{
		MessageID: 1,
		Chat:      telego.Chat{ID: 777, Type: "private"},
		From:      &telego.User{ID: 777777, FirstName: "Nima"},
		Text:      "/start",
	}, 777, false)

	var captions []string
	for _, call := range calls() {
		captions = append(captions, call.text())
	}
	if len(captions) == 0 {
		t.Fatal("a stranger's /start sent nothing")
	}
	for _, caption := range captions {
		if strings.Contains(caption, "<no value>") {
			t.Fatalf("caption = %q, Telegram refuses it as invalid HTML", caption)
		}
	}
}

// The profile screen shares the templates, so it had the same silent failure.
func TestProfileScreenFillsItsTemplateValues(t *testing.T) {
	srv, calls := recordingServer(t, false)
	swapTestBot(t, srv.URL)
	defer srv.Close()
	resetScreenArt()
	welcomeLocalizer(t)

	tb := initReportDB(t)

	tb.screenProfile(777, &telego.User{ID: 777777, FirstName: "Nima", Username: "nima"})

	for _, call := range calls() {
		text := call.text()
		if strings.Contains(text, "<no value>") {
			t.Fatalf("profile = %q, Telegram refuses it as invalid HTML", text)
		}
		if strings.Contains(text, "ChatID") && !strings.Contains(text, "777777") {
			t.Errorf("profile = %q, want the viewer's ChatID in it", text)
		}
	}
}
