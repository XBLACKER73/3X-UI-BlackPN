package tgbot

import (
	"strconv"
	"strings"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/util/common"
)

// The bot's screens are read on a phone, usually by someone who is not a
// network engineer. These helpers keep one look for the pieces every screen
// repeats: a quota bar, a date in the calendar the panel uses, and a status
// dot, so a customer can read "how much is left" without decoding numbers.

const uiBarCells = 8

// uiTraffic formats a byte count for a card: "30 GB", not "30.00GB". A unit
// glued to two decimals is a word the reader has to parse; one decimal at most
// is what a phone-sized card can carry.
func uiTraffic(bytes int64) string {
	if bytes < 0 {
		bytes = 0
	}
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	size := float64(bytes)
	unit := 0
	for size >= 1024 && unit < len(units)-1 {
		size /= 1024
		unit++
	}
	text := strconv.FormatFloat(size, 'f', 1, 64)
	// A whole number keeps no decimals, so a 30 GB plan reads "30 GB".
	text = strings.TrimSuffix(text, ".0")
	return text + " " + units[unit]
}

// uiPercent is the used share of a quota, rounded down and capped at 100.
func uiPercent(used, total int64) int {
	if total <= 0 || used <= 0 {
		return 0
	}
	if used >= total {
		return 100
	}
	percent := int(used * 100 / total)
	if percent > 100 {
		percent = 100
	}
	return percent
}

// uiBar draws the used share of a quota as filled and empty cells. A bar with
// one drop of traffic still shows a filled cell, so an empty bar never means
// "nothing used" when something was.
func uiBar(used, total int64) string {
	if total <= 0 {
		return ""
	}
	percent := uiPercent(used, total)
	filled := (percent*uiBarCells + 50) / 100
	if used > 0 && filled == 0 {
		filled = 1
	}
	if filled > uiBarCells || percent >= 100 {
		filled = uiBarCells
	}
	return strings.Repeat("▰", filled) + strings.Repeat("▱", uiBarCells-filled)
}

// uiCalendar is the calendar the bot prints dates in. The bot ships Persian,
// so Jalali is the default; the owner can pick Gregorian, or "auto" to follow
// the panel's own date picker. A setting that cannot be read falls back to
// Jalali rather than failing a screen.
func (t *Tgbot) uiCalendar() string {
	choice, err := t.settingService.GetTgBotCalendar()
	if err != nil {
		return "jalalian"
	}
	switch strings.TrimSpace(choice) {
	case "gregorian":
		return "gregorian"
	case "auto":
		if panel, panelErr := t.settingService.GetDatepicker(); panelErr == nil && panel == "gregorian" {
			return "gregorian"
		}
		return "jalalian"
	default:
		return "jalalian"
	}
}

// uiDate renders a millisecond timestamp the way the panel writes it, so a
// customer reading the bot and the panel sees one date, not two.
func (t *Tgbot) uiDate(ms int64) string {
	when := time.UnixMilli(ms).In(time.Local)
	if t.uiCalendar() == "jalalian" {
		return common.JalaliDate(when)
	}
	return when.Format("2006-01-02")
}

// uiDateTime is uiDate with the clock, for "last connected" lines where the
// hour is what tells a customer whether their config still works.
func (t *Tgbot) uiDateTime(ms int64) string {
	when := time.UnixMilli(ms).In(time.Local)
	if t.uiCalendar() == "jalalian" {
		return common.JalaliDate(when) + " " + when.Format("15:04")
	}
	return when.Format("2006-01-02 15:04")
}

// uiTimeLeft names the time a subscription has left in the unit a reader wants:
// days while days remain, then hours, then minutes. A whole day is never shown
// as "0 days" just because fewer than 24 hours are left.
func (t *Tgbot) uiTimeLeft(seconds int64) string {
	if seconds < 0 {
		seconds = 0
	}
	if days := seconds / 86400; days > 0 {
		return strconv.FormatInt(days, 10) + " " + t.I18nBot("tgbot.days")
	}
	if hours := seconds / 3600; hours > 0 {
		return strconv.FormatInt(hours, 10) + " " + t.I18nBot("tgbot.hours")
	}
	if minutes := seconds / 60; minutes > 0 {
		return strconv.FormatInt(minutes, 10) + " " + t.I18nBot("tgbot.minutes")
	}
	return t.botText("tgbot.messages.cardLessThanAMinute", "less than a minute")
}
