package web

import (
	"net/http"
	"testing"
)

func TestErrorTitle(t *testing.T) {
	cases := []struct {
		code int
		want string
	}{
		{http.StatusBadRequest, "درخواست نامعتبر"},
		{http.StatusForbidden, "دسترسی ندارید"},
		{http.StatusNotFound, "پیدا نشد"},
		{http.StatusConflict, "وضعیت تغییر کرده"},
		{http.StatusUnprocessableEntity, "ورودی‌ها کامل نیست"},
		{http.StatusTooManyRequests, "کمی صبر کنید"},
		{http.StatusServiceUnavailable, "سرویس در دسترس نیست"},
		{http.StatusInternalServerError, "خطای سرور"},
		{http.StatusBadGateway, "خطای سرور"},
	}
	for _, c := range cases {
		if got := ErrorTitle(c.code); got != c.want {
			t.Errorf("ErrorTitle(%d) = %q، انتظار %q", c.code, got, c.want)
		}
	}
	// کدهای غیرمنتظره هم باید عنوان داشته باشند، نه رشته خالی.
	for _, code := range []int{0, 1, 418, 499, 599, 999} {
		if got := ErrorTitle(code); got == "" {
			t.Errorf("ErrorTitle(%d) رشته خالی داد", code)
		}
	}
}

// Hint نباید رشته خالی رندر کند (قالب با {{if .Data.Hint}} آن را می‌پوشاند).
func TestErrorDataZeroValue(t *testing.T) {
	var d ErrorData
	if d.Hint != "" {
		t.Errorf("Hint صفر باید خالی باشد، بود: %q", d.Hint)
	}
}
