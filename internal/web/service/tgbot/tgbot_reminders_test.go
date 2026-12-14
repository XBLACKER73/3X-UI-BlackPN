package tgbot

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

const reminderTestGB = int64(1024 * 1024 * 1024)

// openReminderShop turns the automatic reminders on with a 20% traffic warning
// and a three-day expiry window.
func openReminderShop(t *testing.T, percent, days int) {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &service.ShopService{}
	if err := svc.SaveSettings(service.ShopSettings{
		Enable:                 true,
		CardNumber:             "1234",
		CardHolder:             "Store",
		InboundIds:             []int{1},
		ReminderEnable:         true,
		ReminderTrafficPercent: percent,
		ReminderExpiryDays:     days,
	}); err != nil {
		t.Fatalf("save reminder settings: %v", err)
	}
}

// seedReminderConfig stores a delivered config and its usage, the shape the
// reminder loop reads back from the shop's approved orders.
func seedReminderConfig(t *testing.T, tgUserID, totalGB, usedBytes, expiry int64) string {
	t.Helper()
	email := "tg" + strconv.FormatInt(tgUserID, 10)
	if err := database.GetDB().Create(&model.ClientRecord{
		Email: email, TgID: tgUserID, TotalGB: totalGB, ExpiryTime: expiry, Enable: true,
	}).Error; err != nil {
		t.Fatalf("create client: %v", err)
	}
	if usedBytes > 0 {
		if err := database.GetDB().Create(&xray.ClientTraffic{
			Email: email, Enable: true, Up: usedBytes,
		}).Error; err != nil {
			t.Fatalf("create traffic: %v", err)
		}
	}
	if err := database.GetDB().Create(&model.ShopOrder{
		TgUserID: tgUserID, PlanId: "any", Status: model.ShopOrderApproved, Email: email,
	}).Error; err != nil {
		t.Fatalf("create order: %v", err)
	}
	return email
}

func sentTexts(calls []apiCall) []string {
	out := make([]string, 0)
	for _, call := range calls {
		if call.Method != "sendMessage" {
			continue
		}
		if text := call.text(); text != "" {
			out = append(out, text)
		}
	}
	return out
}

// A config that is nearly used up and nearly expired earns one notice each, and
// a second scan of the same period says nothing more.
func TestShopRemindersFireOncePerPeriod(t *testing.T) {
	localizeWithRealBundle(t)
	openReminderShop(t, 20, 3)
	now := time.Now().UnixMilli()
	seedReminderConfig(t, 7501, 10*reminderTestGB, 9*reminderTestGB, now+2*shopReminderDayMillis)

	tb, calls := newScreenTgbot(t, false)
	tb.sendShopReminders()
	texts := sentTexts(calls())
	if len(texts) != 2 {
		t.Fatalf("notices = %d (%v); want one for traffic and one for expiry", len(texts), texts)
	}
	for _, text := range texts {
		if !strings.Contains(text, "tg7501") {
			t.Fatalf("a notice does not name the config:\n%s", text)
		}
	}
	if !strings.Contains(strings.Join(texts, "\n"), "90%") {
		t.Fatalf("the traffic notice does not report the share used:\n%v", texts)
	}

	// A second scan is the same period, so it is silent.
	tb, calls = newScreenTgbot(t, false)
	tb.sendShopReminders()
	if texts := sentTexts(calls()); len(texts) != 0 {
		t.Fatalf("a repeat scan sent %v; want nothing", texts)
	}

	// A renewal changes the cap and the expiry, which arms both notices again.
	if err := database.GetDB().Model(&model.ClientRecord{}).
		Where("email = ?", "tg7501").
		Updates(map[string]any{
			"total_gb":    11 * reminderTestGB,
			"expiry_time": now + shopReminderDayMillis,
		}).Error; err != nil {
		t.Fatalf("renew the config: %v", err)
	}
	tb, calls = newScreenTgbot(t, false)
	tb.sendShopReminders()
	if texts := sentTexts(calls()); len(texts) != 2 {
		t.Fatalf("after a renewal = %v; want a fresh pair of notices", texts)
	}
}

// A config with plenty of traffic and time left is left alone, and a disabled
// programme sends nothing at all even when a config is nearly gone.
func TestShopRemindersRespectTheThresholds(t *testing.T) {
	localizeWithRealBundle(t)
	openReminderShop(t, 20, 3)
	now := time.Now().UnixMilli()
	seedReminderConfig(t, 7601, 10*reminderTestGB, 1*reminderTestGB, now+30*shopReminderDayMillis)

	tb, calls := newScreenTgbot(t, false)
	tb.sendShopReminders()
	if texts := sentTexts(calls()); len(texts) != 0 {
		t.Fatalf("a healthy config was warned about: %v", texts)
	}

	// Burn the traffic down and move the expiry inside the window, then switch
	// the programme off: nothing may be sent.
	if err := database.GetDB().Model(&model.ClientRecord{}).
		Where("email = ?", "tg7601").
		Update("expiry_time", now+shopReminderDayMillis).Error; err != nil {
		t.Fatalf("shorten the expiry: %v", err)
	}
	svc := &service.ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.ReminderEnable = false
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("turn the reminders off: %v", err)
	}
	tb, calls = newScreenTgbot(t, false)
	tb.sendShopReminders()
	if texts := sentTexts(calls()); len(texts) != 0 {
		t.Fatalf("a closed programme still sent %v", texts)
	}
}

// The two thresholds are independent: a config close to expiry but with traffic
// left earns only the expiry notice, and the click leads to the buyer's orders.
func TestShopReminderExpiryOnly(t *testing.T) {
	localizeWithRealBundle(t)
	openReminderShop(t, 0, 3)
	now := time.Now().UnixMilli()
	seedReminderConfig(t, 7701, 10*reminderTestGB, 1*reminderTestGB, now+shopReminderDayMillis)

	tb, calls := newScreenTgbot(t, false)
	tb.sendShopReminders()
	all := joinedCalls(calls())
	texts := sentTexts(calls())
	if len(texts) != 1 {
		t.Fatalf("notices = %v; want only the expiry notice", texts)
	}
	if !strings.Contains(texts[0], "tg7701") {
		t.Fatalf("the expiry notice does not name the config:\n%s", texts[0])
	}
	if !strings.Contains(all, cbShopOrders) {
		t.Fatalf("the notice does not offer the way to the buyer's orders:\n%s", all)
	}
}
