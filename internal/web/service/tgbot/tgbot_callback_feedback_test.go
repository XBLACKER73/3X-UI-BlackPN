package tgbot

import (
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/web/global"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"

	"github.com/mymmrac/telego"
)

const (
	errorOperationAnswer = "\u2757 Error in operation."
	noQueryAnswer        = "\u274c Query not found! Please use the command again!"
)

func newCallbackFeedbackTgbot(t *testing.T) (*Tgbot, func() []apiCall) {
	t.Helper()
	srv, calls := recordingServer(t, false)
	swapTestBot(t, srv.URL)
	t.Cleanup(srv.Close)
	localizeWithRealBundle(t)

	origHash := hashStorage
	hashStorage = global.NewHashStorage(time.Minute)
	t.Cleanup(func() { hashStorage = origHash })

	return newStaleButtonTgbot(t), calls
}

func callbackAnswerTexts(calls []apiCall) []string {
	var answers []string
	for _, call := range calls {
		if call.Method != "answerCallbackQuery" {
			continue
		}
		text, _ := call.Payload["text"].(string)
		answers = append(answers, text)
	}
	return answers
}

func TestNonAdminRejectedCallbacksAnswerOnce(t *testing.T) {
	cases := []struct {
		name string
		data string
	}{
		{"privileged backup", "get_backup"},
		{"privileged reset traffic", "reset_all_traffics_c"},
		{"privileged add client", "add_client"},
		{"unknown callback", "no_such_callback"},
		{"malformed callback", "broadcast_confirm sometoken"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tb, calls := newCallbackFeedbackTgbot(t)
			tb.answerCallback(&telego.CallbackQuery{
				ID:      "q1",
				From:    telego.User{ID: 999999},
				Data:    tc.data,
				Message: &telego.Message{Chat: telego.Chat{ID: 1}},
			}, false)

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

func TestRejectedNonAdminCallbackDoesNotResetTraffic(t *testing.T) {
	tb, calls := newLinksCallbackTgbot(t, ownerMail)
	db := database.GetDB()
	if err := db.Model(&xray.ClientTraffic{}).Where("email = ?", ownerMail).
		Updates(map[string]any{"up": 123, "down": 456}).Error; err != nil {
		t.Fatalf("seed traffic counters: %v", err)
	}

	tapClientLinks(t, tb, ownerTgID, "reset_all_traffics_c")

	if n := calls("answerCallbackQuery"); n != 1 {
		t.Fatalf("answerCallbackQuery calls = %d, want exactly 1", n)
	}
	var traffic xray.ClientTraffic
	if err := db.Where("email = ?", ownerMail).First(&traffic).Error; err != nil {
		t.Fatalf("read traffic counters: %v", err)
	}
	if traffic.Up != 123 || traffic.Down != 456 {
		t.Errorf("traffic counters = (%d, %d), want (123, 456)", traffic.Up, traffic.Down)
	}
}

func TestNonAdminExpiredAndMissingHashedCallbacksAnswerNoQuery(t *testing.T) {
	cases := []struct {
		name    string
		data    func() string
		removed bool
	}{
		{
			name: "expired hash",
			data: func() string {
				hash := hashStorage.SaveHash("client_sub_links expired@example.com")
				hashStorage.Lock()
				entry := hashStorage.Data[hash]
				entry.Timestamp = time.Now().Add(-2 * time.Minute)
				hashStorage.Data[hash] = entry
				hashStorage.Unlock()
				return hash
			},
			removed: true,
		},
		{
			name: "missing hash",
			data: func() string {
				return "0123456789abcdef0123456789abcdef"
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tb, calls := newCallbackFeedbackTgbot(t)
			data := tc.data()
			tb.answerCallback(&telego.CallbackQuery{
				ID:      "q1",
				From:    telego.User{ID: 999999},
				Data:    data,
				Message: &telego.Message{Chat: telego.Chat{ID: 1}},
			}, false)

			got := calls()
			answers := callbackAnswerTexts(got)
			if len(answers) != 1 {
				t.Fatalf("answerCallbackQuery calls = %d, want exactly 1", len(answers))
			}
			if answers[0] != noQueryAnswer {
				t.Errorf("answer text = %q, want %q", answers[0], noQueryAnswer)
			}
			if len(got) != 1 {
				t.Errorf("API calls = %v, want only answerCallbackQuery", methods(got))
			}
			if tc.removed {
				hashStorage.RLock()
				_, stillStored := hashStorage.Data[data]
				hashStorage.RUnlock()
				if stillStored {
					t.Fatal("expired hash remained in storage after callback lookup")
				}
			}
		})
	}
}
