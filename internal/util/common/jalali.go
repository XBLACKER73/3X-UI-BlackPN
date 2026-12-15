package common

import (
	"fmt"
	"time"
)

// JalaliDate renders a time as a Solar Hijri (Jalali) date, "1404/10/23".
// The subscription page and the Telegram bot both show expiry dates to Iranian
// customers, so both read this one calendar instead of keeping two copies.
func JalaliDate(t time.Time) string {
	year, month, day := GregorianToJalali(t.Year(), int(t.Month()), t.Day())
	return fmt.Sprintf("%d/%02d/%02d", year, month, day)
}

// GregorianToJalali converts a Gregorian date to Jalali (Solar Hijri) date.
// It uses a reference-date approach: counts days from a known reference point
// (2024-01-01 = 1402-10-11 JAL) and walks the Jalali calendar forward/backward.
func GregorianToJalali(gy, gm, gd int) (jy, jm, jd int) {
	// Compute Julian Day Number for the input Gregorian date
	a := (14 - gm) / 12
	y := gy + 4800 - a
	m := gm + 12*a - 3
	jdn := gd + (153*m+2)/5 + 365*y + y/4 - y/100 + y/400 - 32045

	// Reference: 2024-01-01 = JDN 2460311 = 1402-10-11 JAL
	refJDN := 2460311
	days := int64(jdn - refJDN)
	jy, jm, jd = 1402, 10, 11
	// Leap years follow y % 33, so whole 33-year blocks are skipped: a node-reported expiry
	// can lie hundreds of millions of years away, and the walk below goes month by month.
	const jalaliCycleDays = 33*365 + 8
	if cycles := days / jalaliCycleDays; cycles != 0 {
		jy += int(cycles) * 33
		days -= cycles * jalaliCycleDays
	}

	// Walk forward
	for days > 0 {
		remaining := int64(jalaliMonthDays(jy, jm) - jd + 1)
		if days < remaining {
			jd += int(days)
			return
		}
		days -= remaining
		jm++
		if jm > 12 {
			jm = 1
			jy++
		}
		jd = 1
	}
	// Walk backward
	for days < 0 {
		jd += int(days)
		for jd < 1 {
			jm--
			if jm < 1 {
				jm = 12
				jy--
			}
			jd += jalaliMonthDays(jy, jm)
		}
		days = 0
	}
	return
}

func jalaliMonthDays(year, month int) int {
	if month <= 6 {
		return 31
	}
	if month <= 11 {
		return 30
	}
	if isJalaliLeap(year) {
		return 30
	}
	return 29
}

// isJalaliLeap reports whether the given Jalali year is a leap year.
// The leap pattern repeats every 33 years with 8 leap years.
func isJalaliLeap(year int) bool {
	switch year % 33 {
	case 1, 5, 9, 13, 17, 22, 26, 30:
		return true
	}
	return false
}
