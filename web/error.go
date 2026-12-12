package web

import (
	"html/template"
	"net/http"
)

// ErrorData داده قالب error.html است. همه صفحات خطا (پنل مشتری، پنل مدیر،
// موتور آزمون) از همین ساختار استفاده می‌کنند تا ظاهر و تم یکسان بماند.
type ErrorData struct {
	Code    int
	Title   string
	Message string
	// Hint نکته راهنمای تکمیلی است؛ چون از رشته‌های ثابت داخلی ساخته می‌شود
	// به‌صورت HTML خام رندر می‌شود. هرگز ورودی کاربر را اینجا نگذار.
	Hint template.HTML
}

// ErrorTitle عنوان فارسی هر کد وضعیت برای صفحه خطا.
func ErrorTitle(code int) string {
	switch code {
	case http.StatusBadRequest:
		return "درخواست نامعتبر"
	case http.StatusForbidden:
		return "دسترسی ندارید"
	case http.StatusNotFound:
		return "پیدا نشد"
	case http.StatusConflict:
		return "وضعیت تغییر کرده"
	case http.StatusUnprocessableEntity:
		return "ورودی‌ها کامل نیست"
	case http.StatusTooManyRequests:
		return "کمی صبر کنید"
	case http.StatusServiceUnavailable:
		return "سرویس در دسترس نیست"
	}
	if code >= 500 {
		return "خطای سرور"
	}
	return "خطا"
}
