package auth

import "testing"

func TestSupportURLFrom(t *testing.T) {
	cases := []struct{ in, want string }{
		// نشانی وب همان‌طور که هست برمی‌گردد.
		{"https://t.me/omegaform", "https://t.me/omegaform"},
		{"http://example.com/help", "http://example.com/help"},
		// شمارهٔ موبایل → پیوند واتساپ با پیش‌شمارهٔ ۹۸.
		{"09123456789", "https://wa.me/989123456789"},
		{"۰۹۱۲۳۴۵۶۷۸۹", "https://wa.me/989123456789"}, // ارقام فارسی
		{"+989123456789", "https://wa.me/989123456789"},
		{"00989123456789", "https://wa.me/989123456789"},
		// متن آزاد (ایمیل/آیدی) پیوند ندارد.
		{"support@example.com", ""},
		{"@omegaform", ""},
		{"", ""},
	}
	for _, c := range cases {
		if got := supportURLFrom(c.in); got != c.want {
			t.Errorf("supportURLFrom(%q) = %q، انتظار %q", c.in, got, c.want)
		}
	}
}

// SetSupportContact باید لینک را از شماره بسازد و Support همان را برگرداند.
func TestSetSupportContactDerivesLink(t *testing.T) {
	var s Service
	s.SetSupportContact("09123456789", "")
	contact, link := s.Support()
	if contact != "09123456789" {
		t.Errorf("contact = %q", contact)
	}
	if link != "https://wa.me/989123456789" {
		t.Errorf("link = %q", link)
	}

	// لینک صریح بر استنتاج خودکار مقدم است.
	s.SetSupportContact("support@example.com", "https://example.com/support")
	contact, link = s.Support()
	if contact != "support@example.com" || link != "https://example.com/support" {
		t.Errorf("(+link) = %q، %q", contact, link)
	}

	// خالی‌کردن مقدار.
	s.SetSupportContact("", "")
	contact, link = s.Support()
	if contact != "" || link != "" {
		t.Errorf("پس از خالی‌کردن = %q، %q", contact, link)
	}
}
