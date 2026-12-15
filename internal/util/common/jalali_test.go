package common

import (
	"testing"
	"time"
)

func TestGregorianToJalali(t *testing.T) {
	cases := []struct {
		gy, gm, gd int
		jy, jm, jd int
	}{
		{2024, 1, 1, 1402, 10, 11},
		{2000, 3, 20, 1379, 1, 1},
		{1979, 2, 11, 1357, 11, 22},
		// 2124-01-01 lies three 33-year blocks and a year past the reference.
		{2124, 1, 1, 1502, 10, 11},
	}
	for _, c := range cases {
		jy, jm, jd := GregorianToJalali(c.gy, c.gm, c.gd)
		if jy != c.jy || jm != c.jm || jd != c.jd {
			t.Errorf("GregorianToJalali(%d,%d,%d) = (%d,%d,%d), want (%d,%d,%d)",
				c.gy, c.gm, c.gd, jy, jm, jd, c.jy, c.jm, c.jd)
		}
	}
}

// A node reports the expiry the subscription page renders, so a date hundreds of
// millions of years out must not walk the calendar month by month on every fetch.
func TestGregorianToJalaliFarDatesTakeConstantTime(t *testing.T) {
	start := time.Now()
	if jy, _, _ := GregorianToJalali(292000000, 1, 1); jy < 290000000 {
		t.Fatalf("year 292000000 converted to Jalali year %d", jy)
	}
	_, _, _ = GregorianToJalali(-292000000, 1, 1)
	if took := time.Since(start); took > 100*time.Millisecond {
		t.Fatalf("converting far dates took %v", took)
	}
}

// JalaliDate is what both the subscription page and the bot print, so the
// zero-padded month and day are part of its contract.
func TestJalaliDatePadsTheMonthAndDay(t *testing.T) {
	// 2025-03-21 is 1404-01-01, the first day of the Jalali year.
	date := time.Date(2025, 3, 21, 12, 0, 0, 0, time.Local)
	if got := JalaliDate(date); got != "1404/01/01" {
		t.Fatalf("JalaliDate(%s) = %q, want 1404/01/01", date, got)
	}
}
