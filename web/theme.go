package web

import "net/http"

// ThemeCookieName نام کوکی تم است. تم سمت سرور از همین کوکی خوانده می‌شود تا
// صفحه‌ی بعدی بدون اتکا به localStorage درست رندر شود.
const ThemeCookieName = "of_theme"

// ThemeFor تم درخواست‌شده را برمی‌گرداند: "dark" یا "light".
func ThemeFor(r *http.Request) string {
	if r == nil {
		return "light"
	}
	if c, err := r.Cookie(ThemeCookieName); err == nil && (c.Value == "dark" || c.Value == "light") {
		return c.Value
	}
	return "light"
}
