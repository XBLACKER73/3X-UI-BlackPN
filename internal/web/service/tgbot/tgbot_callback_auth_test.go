package tgbot

import (
	"testing"

	"github.com/mymmrac/telego"
)

func TestAnswerCallbackDeniesPrivilegedActionToNonAdmin(t *testing.T) {
	for _, data := range []string{"get_backup", "reset_all_traffics_c", "add_client", "onlines", "inbounds"} {
		t.Run(data, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("a non-admin callback reached a privileged handler: %v", r)
				}
			}()

			tg, calls := newCallbackFeedbackTgbot(t)
			q := &telego.CallbackQuery{
				ID:      "q1",
				Data:    data,
				From:    telego.User{ID: 999999},
				Message: &telego.Message{Chat: telego.Chat{ID: 1}},
			}
			tg.answerCallback(q, false)

			got := calls()
			answers := callbackAnswerTexts(got)
			if len(answers) != 1 {
				t.Fatalf("answerCallbackQuery calls = %d, want exactly 1", len(answers))
			}
			if answers[0] != errorOperationAnswer {
				t.Errorf("answer text = %q, want %q", answers[0], errorOperationAnswer)
			}
			if len(got) != 1 {
				t.Errorf("API calls = %v, want only answerCallbackQuery", methods(got))
			}
		})
	}
}

func TestIsClientSelfCallback(t *testing.T) {
	allowed := []string{"client_traffic", "client_sub_links", "client_qr_links", "client_sub_links alice@x"}
	for _, d := range allowed {
		if !isClientSelfCallback(d) {
			t.Errorf("%q should be a per-user client callback", d)
		}
	}
	denied := []string{"get_backup", "reset_all_traffics_c", "add_client", "onlines", "get_banlogs", "get_usage"}
	for _, d := range denied {
		if isClientSelfCallback(d) {
			t.Errorf("%q is an admin-only callback and must not be treated as per-user", d)
		}
	}
}
