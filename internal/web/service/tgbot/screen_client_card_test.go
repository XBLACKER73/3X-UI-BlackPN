package tgbot

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/util/common"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

// seedSetting stores one setting and drops the cached value, so a screen read
// in the same test sees the row it just wrote.
func seedSetting(t *testing.T, key, value string) {
	t.Helper()
	db := database.GetDB()
	res := db.Model(&model.Setting{}).Where("key = ?", key).Update("value", value)
	if res.Error != nil {
		t.Fatalf("seed %s: %v", key, res.Error)
	}
	// The row may predate the test (the migration template carries defaults), so
	// a bare insert would leave the old value as the one the cache reads first.
	if res.RowsAffected == 0 {
		if err := db.Create(&model.Setting{Key: key, Value: value}).Error; err != nil {
			t.Fatalf("seed %s: %v", key, err)
		}
	}
	service.InvalidateSettingsCache()
}

// The client card is what a buyer opens the bot for, so its three answers —
// quota left, time left, working or not — have to be on it in plain words.
func TestClientCardReadsAsAFullSubscription(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	localizeWithRealBundle(t)

	const gb = int64(1024 * 1024 * 1024)
	traffic := &xray.ClientTraffic{
		Email:  "buyer@example.com",
		Enable: true,
		Up:     10 * gb,
		Total:  30 * gb,
		// The spare hour keeps the day count at 20 however far into the current
		// second the assertion runs: a bare 20 days is 19 days plus one second.
		ExpiryTime: time.Now().Add(20*24*time.Hour + time.Hour).UnixMilli(),
	}

	card := (&Tgbot{}).clientCard(traffic)

	for _, want := range []string{
		"buyer@example.com",
		"33%",                         // 10 of 30 GB
		"10 GB of 30 GB · 20 GB left", // the quota in words
		"20 Days left",                // the time in words
		"Not connected yet",           // the connection answer
	} {
		if !strings.Contains(card, want) {
			t.Errorf("card =\n%s\nwant it to contain %q", card, want)
		}
	}
	// The first line carries the status dot, not the raw 30.00GB the admin card prints.
	if !strings.HasPrefix(card, "🟢") {
		t.Errorf("card =\n%s\nwant it to open with the healthy dot", card)
	}
}

// Three days out is the point where the customer can still do something about
// it, so the card says "only" instead of a plain date.
func TestClientCardWarnsWhenDaysRunOut(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	localizeWithRealBundle(t)

	traffic := &xray.ClientTraffic{
		Email:      "soon@example.com",
		Enable:     true,
		ExpiryTime: time.Now().Add(36 * time.Hour).UnixMilli(),
	}

	card := (&Tgbot{}).clientCard(traffic)

	if !strings.Contains(card, "only") {
		t.Fatalf("card =\n%s\nwant the soon-expiry warning", card)
	}
	if !strings.HasPrefix(card, "🟡") {
		t.Errorf("card =\n%s\nwant the warning dot", card)
	}
}

func TestClientCardNamesAnExpiredConfig(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	localizeWithRealBundle(t)

	expiry := time.Now().Add(-48 * time.Hour)
	traffic := &xray.ClientTraffic{Email: "gone@example.com", Enable: true, ExpiryTime: expiry.UnixMilli()}

	card := (&Tgbot{}).clientCard(traffic)

	if !strings.Contains(card, "Expired on "+common.JalaliDate(expiry)) {
		t.Fatalf("card =\n%s\nwant the expiry date named", card)
	}
	if !strings.HasPrefix(card, "🔴") {
		t.Errorf("card =\n%s\nwant the expired dot", card)
	}
}

// The bot ships Persian, so a date is Jalali unless the owner says otherwise;
// the panel's own picker can drive it too.
func TestClientCardCalendarFollowsItsSetting(t *testing.T) {
	cases := []struct {
		name     string
		botValue string
		panel    string
		jalali   bool
	}{
		{"default is Jalali", "", "gregorian", true},
		{"Gregorian asks for it", "gregorian", "jalalian", false},
		{"auto follows the panel", "auto", "gregorian", false},
		{"auto with a Jalali panel", "auto", "jalalian", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
			localizeWithRealBundle(t)
			seedSetting(t, "datepicker", c.panel)
			if c.botValue != "" {
				seedSetting(t, "tgBotCalendar", c.botValue)
			}
			expiry := time.Now().Add(40 * 24 * time.Hour)
			traffic := &xray.ClientTraffic{Email: "buyer@example.com", Enable: true, ExpiryTime: expiry.UnixMilli()}

			date := (&Tgbot{}).uiDate(expiry.UnixMilli())

			want := expiry.Format("2006-01-02")
			if c.jalali {
				want = common.JalaliDate(expiry)
			}
			if date != want {
				t.Fatalf("uiDate = %q, want %q", date, want)
			}
			if got := (&Tgbot{}).clientCard(traffic); !strings.Contains(got, want) {
				t.Fatalf("card =\n%s\nwant the date %q on it", got, want)
			}
		})
	}
}

// An unlimited plan and a paused one are the two states a bar cannot draw, and
// each has its own sentence rather than a "0 B" line.
func TestClientCardNamesUnlimitedAndPaused(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	localizeWithRealBundle(t)

	unlimited := (&Tgbot{}).clientCard(&xray.ClientTraffic{Email: "open@example.com", Enable: true})
	if !strings.Contains(unlimited, "Unlimited traffic") || !strings.Contains(unlimited, "No expiry date") {
		t.Fatalf("card =\n%s\nwant the unlimited lines", unlimited)
	}
	if strings.Contains(unlimited, "▰") || strings.Contains(unlimited, "▱") {
		t.Errorf("card =\n%s\nwant no bar for an unlimited plan", unlimited)
	}

	paused := (&Tgbot{}).clientCard(&xray.ClientTraffic{Email: "paused@example.com", Enable: false, Total: 1024})
	if !strings.Contains(paused, "Disabled") {
		t.Fatalf("card =\n%s\nwant the paused line", paused)
	}
	if !strings.HasPrefix(paused, "⏸") {
		t.Errorf("card =\n%s\nwant the paused dot", paused)
	}
}
