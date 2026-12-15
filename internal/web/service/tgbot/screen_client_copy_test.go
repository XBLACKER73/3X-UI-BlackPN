package tgbot

import (
	"encoding/json"
	"strings"
	"testing"
)

// Telegram rejects the whole keyboard when a copy button's text is over its
// cap, so the helper has to be the thing that refuses, not the API.
func TestCopyButtonOnlyWhenTelegramAcceptsIt(t *testing.T) {
	if _, ok := copyButton("copy", "   "); ok {
		t.Error("an empty link got a copy button")
	}
	if _, ok := copyButton("copy", strings.Repeat("a", 256)); !ok {
		t.Error("a 256-character link was refused")
	}
	if _, ok := copyButton("copy", strings.Repeat("a", 257)); ok {
		t.Error("a 257-character link got a copy button Telegram would refuse")
	}

	button, ok := copyButton("copy", " https://example.test/sub ")
	if !ok {
		t.Fatal("a normal link got no copy button")
	}
	if button.CopyText == nil || button.CopyText.Text != "https://example.test/sub" {
		t.Errorf("copy text = %+v, want the trimmed link", button.CopyText)
	}
	if button.CallbackData != "" {
		t.Errorf("copy button also carries callback %q", button.CallbackData)
	}
}

// Copying a subscription link is the one action a phone user needs on the links
// screen, so it sits above the rest of the keyboard.
func TestLinksScreenOffersOneTapCopy(t *testing.T) {
	localizeWithRealBundle(t)
	tb, _ := newScreenTgbot(t, false)
	initReportDB(t)
	setTestAdmins(t)
	seedLinkedClient(t, 4242, "copy@x", "Alpha")

	subURL, _, err := tb.buildSubscriptionURLs("copy@x")
	if err != nil {
		t.Fatalf("build sub url: %v", err)
	}

	tapClientLinks(t, tb, 4242, "client_sub_links copy@x")
	sc, ok := tb.screens().get(4242)
	if !ok {
		t.Fatal("no screen was tracked")
	}
	markup, _ := json.Marshal(sc.markup)
	if !strings.Contains(string(markup), `"copy_text"`) {
		t.Fatalf("the links screen offers no copy button: %s", markup)
	}
	if !strings.Contains(string(markup), subURL) {
		t.Fatalf("the copy button does not carry the subscription URL %q: %s", subURL, markup)
	}
	// The copy row leads, because it is the fastest path off the screen.
	if first := sc.markup.InlineKeyboard[0]; len(first) != 1 || first[0].CopyText == nil {
		t.Fatalf("the copy row is not first: %+v", sc.markup.InlineKeyboard[0])
	}
}
