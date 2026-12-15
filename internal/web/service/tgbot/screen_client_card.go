package tgbot

import (
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

// clientCard is one subscription as a customer reads it: a status dot, a quota
// bar, the date it ends and whether it is connected right now. The dense
// label-per-line card the admin lists use stays for those lists, where the
// numbers are the subject; here the subject is the answer.
func (t *Tgbot) clientCard(traffic *xray.ClientTraffic) string {
	if traffic == nil {
		return ""
	}
	now := time.Now()
	used := traffic.Up + traffic.Down
	var body strings.Builder
	body.WriteString(t.cardStatusDot(traffic, now) + " <b>" + html.EscapeString(traffic.Email) + "</b>\r\n")

	if traffic.Total > 0 {
		left, _ := remainingBytes(used, traffic.Total)
		body.WriteString(uiBar(used, traffic.Total) + " " + strconv.Itoa(uiPercent(used, traffic.Total)) + "%\r\n")
		body.WriteString(t.I18nBot("tgbot.messages.cardQuotaLine",
			"Used=="+uiTraffic(used),
			"Total=="+uiTraffic(traffic.Total),
			"Left=="+uiTraffic(left)))
	} else {
		body.WriteString(t.I18nBot("tgbot.messages.cardUnlimitedQuota", "Used=="+uiTraffic(used)))
	}

	body.WriteString(t.cardExpiryLine(traffic, now))
	if !traffic.Enable {
		// A paused config says so where the connection line would be: whether it
		// is online is not the question a customer has about a paused config.
		body.WriteString(t.I18nBot("tgbot.messages.cardDisabled"))
	} else {
		body.WriteString(t.cardConnectionLine(traffic))
	}
	return body.String()
}

// cardStatusDot is the one glyph a reader can take in without reading: paused,
// finished, nearly finished, or fine.
func (t *Tgbot) cardStatusDot(traffic *xray.ClientTraffic, now time.Time) string {
	if !traffic.Enable {
		return "⏸"
	}
	if traffic.Total > 0 && traffic.Up+traffic.Down >= traffic.Total {
		return "🔴"
	}
	if traffic.ExpiryTime > 0 {
		left := traffic.ExpiryTime/1000 - now.Unix()
		if left <= 0 {
			return "🔴"
		}
		if left < 3*86400 {
			return "🟡"
		}
	}
	if traffic.Total > 0 && uiPercent(traffic.Up+traffic.Down, traffic.Total) >= 90 {
		return "🟡"
	}
	return "🟢"
}

// cardExpiryLine names when the subscription ends, in the calendar the panel
// uses. A date less than three days away is the moment to warn, because that is
// when the customer can still act on it.
func (t *Tgbot) cardExpiryLine(traffic *xray.ClientTraffic, now time.Time) string {
	switch {
	case traffic.ExpiryTime == 0:
		return t.I18nBot("tgbot.messages.cardNoExpire")
	case traffic.ExpiryTime < 0:
		// A negative expiry is a term that starts on the first connection.
		return t.I18nBot("tgbot.messages.cardStartsOnFirstUse",
			"Days=="+strconv.FormatInt(traffic.ExpiryTime/-86400000, 10))
	}
	left := traffic.ExpiryTime/1000 - now.Unix()
	if left <= 0 {
		return t.I18nBot("tgbot.messages.cardExpiredOn", "Date=="+t.uiDate(traffic.ExpiryTime))
	}
	date := t.uiDate(traffic.ExpiryTime)
	if left < 3*86400 {
		return t.I18nBot("tgbot.messages.cardExpiringSoon", "Date=="+date, "Time=="+t.uiTimeLeft(left))
	}
	return t.I18nBot("tgbot.messages.cardExpireLine", "Date=="+date, "Time=="+t.uiTimeLeft(left))
}

// cardConnectionLine answers "is it working": a live connection, the last one,
// or none yet.
func (t *Tgbot) cardConnectionLine(traffic *xray.ClientTraffic) string {
	if clientOnlineNow(traffic.Email) {
		return t.I18nBot("tgbot.messages.cardOnlineNow")
	}
	if traffic.LastOnline > 0 {
		return t.I18nBot("tgbot.messages.cardLastOnline", "Time=="+t.uiDateTime(traffic.LastOnline))
	}
	return t.I18nBot("tgbot.messages.cardNeverOnline")
}

// clientOnlineNow reports whether the core currently holds a connection for
// this email. A stopped core is not an error, only "nobody is online".
func clientOnlineNow(email string) bool {
	process := service.XrayProcess()
	if process == nil || !process.IsRunning() {
		return false
	}
	for _, online := range process.GetOnlineClients() {
		if online == email {
			return true
		}
	}
	return false
}
