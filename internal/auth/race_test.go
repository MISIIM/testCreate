package auth

import (
	"sync"
	"testing"
)

// این تست همان data raceای را می‌گیرد که در نسخهٔ قبل وجود داشت: نوشتن
// SupportContact از مسیر پنل مدیر هم‌زمان با خواندن آن در صفحهٔ ورود.
// با -race اجرا شود؛ بدون قفل، test شکست می‌خورد.
func TestSupportContactConcurrentAccess(t *testing.T) {
	var s Service

	var wg sync.WaitGroup
	// نویسنده: پنل مدیر
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			s.SetSupportContact("09123456789", "")
			s.SetSupportContact("support@example.com", "https://example.com")
			s.SetSupportContact("", "")
		}
	}()

	// خواننده‌ها: صفحهٔ ورود
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 500; j++ {
				contact, link := s.Support()
				// مقدارها همیشه باید جفتِ سازگار باشند (نوشته‌های اتمی).
				if contact == "" && link != "" {
					t.Errorf("جفت ناسازگار: contact خالی با link=%q", link)
					return
				}
			}
		}()
	}
	wg.Wait()
}
