// Package jalali تبدیل تاریخ شمسی (هجری خورشیدی) و میلادی است.
// الگوریتم همان روش رایج «۳۳ ساله» است و برای بازهٔ ۱۳۰۰ تا ۱۵۰۰ دقیق است.
package jalali

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ErrInvalid تاریخ نامعتبر.
var ErrInvalid = errors.New("jalali: تاریخ نامعتبر است")

var faDigits = [...]rune{'۰', '۱', '۲', '۳', '۴', '۵', '۶', '۷', '۸', '۹'}

// NormalizeDigits ارقام فارسی و عربی را به لاتین تبدیل و فاصله‌های اضافه را حذف می‌کند.
func NormalizeDigits(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= '۰' && r <= '۹':
			b.WriteRune('0' + (r - '۰'))
		case r >= '٠' && r <= '٩':
			b.WriteRune('0' + (r - '٠'))
		case r == '\u200c' || r == ' ' || r == '\t':
			// نیم‌فاصله و فاصله در تاریخ معنا ندارد
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Format عدد را با ارقام فارسی و عرض دو رقمی برمی‌گرداند.
func Format(y, m, d int) string {
	s := fmt.Sprintf("%04d/%02d/%02d", y, m, d)
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(faDigits[r-'0'])
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Clock رشتهٔ ساعت را با ارقام فارسی و عرض دو رقمی برمی‌گرداند.
func Clock(h, mi int) string {
	s := fmt.Sprintf("%02d:%02d", h, mi)
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(faDigits[r-'0'])
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ToGregorian تاریخ شمسی را به میلادی تبدیل می‌کند (بدون ساعت، UTC).
func ToGregorian(y, m, d int) (time.Time, error) {
	if m < 1 || m > 12 || d < 1 || d > MonthDays(y, m) || y < 1000 || y > 1700 {
		return time.Time{}, ErrInvalid
	}
	jy, gy := y, 621
	if jy > 979 {
		gy = 1600
		jy -= 979
	}
	days := 365*jy + (jy/33)*8 + ((jy%33)+3)/4 + 78 + d
	if m < 7 {
		days += (m - 1) * 31
	} else {
		days += (m-7)*30 + 186
	}
	gy += 400 * (days / 146097)
	days %= 146097
	if days > 36524 {
		days--
		gy += 100 * (days / 36524)
		days %= 36524
		if days >= 365 {
			days++
		}
	}
	gy += 4 * (days / 1461)
	days %= 1461
	if days > 365 {
		gy += (days - 1) / 365
		days = (days - 1) % 365
	}
	gd := days + 1
	sal := [13]int{0, 31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}
	if (gy%4 == 0 && gy%100 != 0) || gy%400 == 0 {
		sal[2] = 29
	}
	gm := 1
	for gm < 12 && gd > sal[gm] {
		gd -= sal[gm]
		gm++
	}
	return time.Date(gy, time.Month(gm), gd, 0, 0, 0, 0, time.UTC), nil
}

// FromGregorian تاریخ میلادی را به شمسی تبدیل می‌کند.
func FromGregorian(t time.Time) (y, m, d int) {
	gdm := [...]int{0, 31, 59, 90, 120, 151, 181, 212, 243, 273, 304, 334}
	gy, gm, gd := t.Year(), int(t.Month()), t.Day()
	jy := 0
	if gy > 1600 {
		jy = 979
		gy -= 1600
	} else {
		gy -= 621
	}
	gy2 := gy
	if gm > 2 {
		gy2++
	}
	days := 365*gy + (gy2+3)/4 - (gy2+99)/100 + (gy2+399)/400 - 80 + gd + gdm[gm-1]
	jy += 33 * (days / 12053)
	days %= 12053
	jy += 4 * (days / 1461)
	days %= 1461
	if days > 365 {
		jy += (days - 1) / 365
		days = (days - 1) % 365
	}
	if days < 186 {
		return jy, 1 + days/31, 1 + days%31
	}
	return jy, 7 + (days-186)/30, 1 + (days-186)%30
}

// IsLeap سال شمسی کبیسه است؟ (چرخهٔ ۳۳ ساله: ۸ سال کبیسه)
func IsLeap(y int) bool {
	switch y % 33 {
	case 1, 5, 9, 13, 17, 22, 26, 30:
		return true
	}
	return false
}

// MonthDays تعداد روزهای ماه شمسی.
func MonthDays(y, m int) int {
	if m < 1 || m > 12 {
		return 0
	}
	if m <= 6 {
		return 31
	}
	if m <= 11 {
		return 30
	}
	if IsLeap(y) {
		return 30
	}
	return 29
}

// Parse رشتهٔ تاریخ را می‌پذیرد: ۱۴۰۴/۰۹/۱۲، 1404-9-12، 1404.09.12
func Parse(s string) (y, m, d int, err error) {
	s = NormalizeDigits(strings.TrimSpace(s))
	if s == "" {
		return 0, 0, 0, ErrInvalid
	}
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == '-' || r == '.' || r == ',' })
	if len(parts) != 3 {
		return 0, 0, 0, ErrInvalid
	}
	vals := make([]int, 3)
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			return 0, 0, 0, ErrInvalid
		}
		n, e := strconv.Atoi(p)
		if e != nil {
			return 0, 0, 0, ErrInvalid
		}
		vals[i] = n
	}
	y, m, d = vals[0], vals[1], vals[2]
	if y < 100 {
		y += 1400 // میان‌بر: «۰۴/۰۹/۱۲» یعنی ۱۴۰۴
	}
	if m < 1 || m > 12 || d < 1 || d > MonthDays(y, m) {
		return 0, 0, 0, ErrInvalid
	}
	return y, m, d, nil
}

// ParseClock ساعت را از «۲۰:۳۰» یا «۲۰.۳۰» یا «۸» می‌خواند.
func ParseClock(s string) (h, mi int, err error) {
	s = NormalizeDigits(strings.TrimSpace(s))
	if s == "" {
		return 0, 0, ErrInvalid
	}
	s = strings.ReplaceAll(s, ".", ":")
	parts := strings.Split(s, ":")
	if len(parts) > 2 {
		return 0, 0, ErrInvalid
	}
	h, e := strconv.Atoi(strings.TrimSpace(parts[0]))
	if e != nil {
		return 0, 0, ErrInvalid
	}
	if len(parts) == 2 {
		p := strings.TrimSpace(parts[1])
		if len(p) == 1 {
			p = "0" + p // «۹:۵» یعنی ۰۹:۰۵
		}
		if p == "" {
			p = "0"
		}
		mi, e = strconv.Atoi(p)
		if e != nil {
			return 0, 0, ErrInvalid
		}
	}
	if h < 0 || h > 23 || mi < 0 || mi > 59 {
		return 0, 0, ErrInvalid
	}
	return h, mi, nil
}
