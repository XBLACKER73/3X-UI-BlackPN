package tgbot

import (
	"regexp"
	"strings"
	"testing"
)

func TestUiTrafficKeepsOneDecimalAtMost(t *testing.T) {
	const gb = int64(1024 * 1024 * 1024)
	cases := []struct {
		bytes int64
		want  string
	}{
		{0, "0 B"},
		{512, "512 B"},
		{512 * 1024 * 1024, "512 MB"},
		{30 * gb, "30 GB"},
		{3 * gb / 2, "1.5 GB"},
		{1024 * gb, "1 TB"},
	}
	for _, c := range cases {
		if got := uiTraffic(c.bytes); got != c.want {
			t.Errorf("uiTraffic(%d) = %q, want %q", c.bytes, got, c.want)
		}
	}
}

// A bar is read at a glance, so it keeps one width everywhere and never shows
// an empty bar for a quota that was used a little.
func TestUiBarKeepsEightCellsAndShowsASliver(t *testing.T) {
	const gb = int64(1024 * 1024 * 1024)
	cells := regexp.MustCompile("^[▰▱]{8}$")
	cases := []struct {
		used, total int64
		want        string
	}{
		{0, 30 * gb, "▱▱▱▱▱▱▱▱"},
		{15 * gb, 30 * gb, "▰▰▰▰▱▱▱▱"},
		{30 * gb, 30 * gb, "▰▰▰▰▰▰▰▰"},
		// 1% of a quota is still visible: an empty bar would read as unused.
		{1, 1000, "▰▱▱▱▱▱▱▱"},
	}
	for _, c := range cases {
		got := uiBar(c.used, c.total)
		if got != c.want {
			t.Errorf("uiBar(%d, %d) = %q, want %q", c.used, c.total, got, c.want)
		}
		if !cells.MatchString(got) {
			t.Errorf("uiBar(%d, %d) = %q, want eight cells", c.used, c.total, got)
		}
	}
	// An unlimited quota has no share to draw.
	if got := uiBar(5, 0); got != "" {
		t.Errorf("uiBar with no total = %q, want no bar", got)
	}
}

func TestUiPercentCapsAtOneHundred(t *testing.T) {
	cases := []struct {
		used, total int64
		want        int
	}{
		{0, 100, 0},
		{50, 100, 50},
		{99, 100, 99},
		{100, 100, 100},
		{250, 100, 100},
		{5, 0, 0},
	}
	for _, c := range cases {
		if got := uiPercent(c.used, c.total); got != c.want {
			t.Errorf("uiPercent(%d, %d) = %d, want %d", c.used, c.total, got, c.want)
		}
	}
}

// The left-time line picks the unit a reader wants, so a subscription with
// hours left never says "0 days".
func TestUiTimeLeftPicksTheUnit(t *testing.T) {
	localizeWithRealBundle(t)
	tb := &Tgbot{}
	cases := []struct {
		seconds int64
		want    string
	}{
		{20 * 86400, "20 Days"},
		{3 * 86400, "3 Days"},
		{5 * 3600, "5 Hours"},
		{90, "1 Minutes"},
		{0, "less than a minute"},
	}
	for _, c := range cases {
		if got := tb.uiTimeLeft(c.seconds); !strings.Contains(got, c.want) {
			t.Errorf("uiTimeLeft(%d) = %q, want it to contain %q", c.seconds, got, c.want)
		}
	}
}
