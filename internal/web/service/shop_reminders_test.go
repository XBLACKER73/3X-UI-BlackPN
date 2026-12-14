package service

import (
	"errors"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

// seedReminderShop opens the shop with a 20% traffic warning and a three-day
// expiry window.
func seedReminderShop(t *testing.T, percent, days int) {
	t.Helper()
	svc := &ShopService{}
	if err := svc.SaveSettings(ShopSettings{
		Enable:                 true,
		CardNumber:             "1234",
		CardHolder:             "Store",
		InboundIds:             []int{1},
		ReminderEnable:         true,
		ReminderTrafficPercent: percent,
		ReminderExpiryDays:     days,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
}

// seedDeliveredClient stores a delivered config the way a delivery leaves it:
// a client row bound to the buyer and an approved order naming its email.
func seedDeliveredClient(t *testing.T, tgUserID int64, totalGB, usedBytes, expiry int64) string {
	t.Helper()
	email := "tg" + strconv.FormatInt(tgUserID, 10)
	if err := database.GetDB().Create(&model.ClientRecord{
		Email: email, TgID: tgUserID, TotalGB: totalGB, ExpiryTime: expiry, Enable: true,
	}).Error; err != nil {
		t.Fatalf("create client %s: %v", email, err)
	}
	if usedBytes > 0 {
		if err := database.GetDB().Create(&xray.ClientTraffic{
			Email: email, Enable: true, Up: usedBytes,
		}).Error; err != nil {
			t.Fatalf("create traffic %s: %v", email, err)
		}
	}
	if err := database.GetDB().Create(&model.ShopOrder{
		TgUserID: tgUserID, PlanId: "any", Status: model.ShopOrderApproved, Email: email,
	}).Error; err != nil {
		t.Fatalf("create order %s: %v", email, err)
	}
	return email
}

// The thresholds the panel accepts are pinned here, so a typo cannot save a
// reminder that never fires or one that fires at once.
func TestShopReminderSettingsGuards(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	base := ShopSettings{Enable: true, CardNumber: "1", CardHolder: "S", InboundIds: []int{1}}

	noThreshold := base
	noThreshold.ReminderEnable = true
	if err := svc.SaveSettings(noThreshold); !errors.Is(err, ErrShopReminderZero) {
		t.Fatalf("no threshold err = %v, want ErrShopReminderZero", err)
	}

	wide := base
	wide.ReminderTrafficPercent = 100
	if err := svc.SaveSettings(wide); !errors.Is(err, ErrShopReminderPercent) {
		t.Fatalf("percent 100 err = %v, want ErrShopReminderPercent", err)
	}

	late := base
	late.ReminderExpiryDays = 61
	if err := svc.SaveSettings(late); !errors.Is(err, ErrShopReminderDays) {
		t.Fatalf("61 days err = %v, want ErrShopReminderDays", err)
	}

	// A disabled programme may keep any threshold, and the pair round-trips.
	off := base
	off.ReminderTrafficPercent = 25
	off.ReminderExpiryDays = 7
	if err := svc.SaveSettings(off); err != nil {
		t.Fatalf("save while off: %v", err)
	}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if cfg.ReminderEnable || cfg.ReminderTrafficPercent != 25 || cfg.ReminderExpiryDays != 7 {
		t.Fatalf("stored reminders = %v/%d/%d; want off/25/7",
			cfg.ReminderEnable, cfg.ReminderTrafficPercent, cfg.ReminderExpiryDays)
	}

	on := off
	on.ReminderEnable = true
	if err := svc.SaveSettings(on); err != nil {
		t.Fatalf("save while on: %v", err)
	}
	if cfg, err = svc.GetConfig(); err != nil || !cfg.ReminderEnable {
		t.Fatalf("reminders = %v, %v; want on", cfg.ReminderEnable, err)
	}
}

// Only a config the shop delivered and still belongs to a buyer is a target: a
// deleted config, an unowned one and a client with no approved order are all
// skipped, so nobody is warned about something they cannot renew.
func TestReminderTargetsReadDeliveredConfigs(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	seedReminderShop(t, 20, 3)
	now := time.Now().UnixMilli()
	const gb = int64(1024 * 1024 * 1024)

	email := seedDeliveredClient(t, 7301, 10*gb, 9*gb, now+2*24*60*60*1000)
	// A client that never ordered from the shop.
	if err := database.GetDB().Create(&model.ClientRecord{
		Email: "tg-manual", TgID: 7302, TotalGB: 10 * gb, ExpiryTime: now, Enable: true,
	}).Error; err != nil {
		t.Fatalf("create a manual client: %v", err)
	}
	// An approved order whose client is gone.
	if err := database.GetDB().Create(&model.ShopOrder{
		TgUserID: 7303, PlanId: "any", Status: model.ShopOrderApproved, Email: "tg7303",
	}).Error; err != nil {
		t.Fatalf("create an orphan order: %v", err)
	}
	// A delivered config nobody bound to a Telegram account.
	seedDeliveredClient(t, 7304, 10*gb, 0, now)
	if err := database.GetDB().Model(&model.ClientRecord{}).
		Where("email = ?", "tg7304").Update("tg_id", 0).Error; err != nil {
		t.Fatalf("unbind tg7304: %v", err)
	}

	svc := &ShopService{}
	targets, err := svc.ReminderTargets()
	if err != nil {
		t.Fatalf("read targets: %v", err)
	}
	if len(targets) != 1 {
		t.Fatalf("targets = %#v; want only the delivered config", targets)
	}
	got := targets[0]
	if got.Email != email || got.TgUserID != 7301 || got.TotalGB != 10*gb ||
		got.UsedBytes != 9*gb || got.ExpiryTime != now+2*24*60*60*1000 {
		t.Fatalf("target = %#v; want tg7301 with its live limits", got)
	}
}

// The claim is the whole duplicate protection: the first caller wins and the
// second gets nothing, so a restart or a second panel process cannot repeat a
// notice for the same period.
func TestClaimShopReminderIsOneShot(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}

	ok, err := svc.ClaimShopReminder("tg7401", ShopReminderTraffic, "1000:2000")
	if err != nil || !ok {
		t.Fatalf("first claim = %v, %v; want true", ok, err)
	}
	ok, err = svc.ClaimShopReminder("tg7401", ShopReminderTraffic, "1000:2000")
	if err != nil || ok {
		t.Fatalf("repeat claim = %v, %v; want false", ok, err)
	}
	// A renewal changes the signature, which arms a fresh notice.
	if ok, err = svc.ClaimShopReminder("tg7401", ShopReminderTraffic, "2000:3000"); err != nil || !ok {
		t.Fatalf("claim after renewal = %v, %v; want true", ok, err)
	}
	// The two kinds never share a claim.
	if ok, err = svc.ClaimShopReminder("tg7401", ShopReminderExpiry, "2000:3000"); err != nil || !ok {
		t.Fatalf("expiry claim = %v, %v; want true", ok, err)
	}
	// An empty key is not stored and not claimed.
	if ok, err = svc.ClaimShopReminder("", ShopReminderExpiry, "2000:3000"); err != nil || ok {
		t.Fatalf("empty email claim = %v, %v; want false", ok, err)
	}
	var rows int64
	if err := database.GetDB().Model(&model.ShopReminder{}).Count(&rows).Error; err != nil {
		t.Fatalf("count reminders: %v", err)
	}
	if rows != 3 {
		t.Fatalf("reminder rows = %d; want three claims", rows)
	}
}
