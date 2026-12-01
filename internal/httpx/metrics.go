package httpx

import (
	"fmt"
	"net/http"
	"sync/atomic"
	"time"
)

// Metrics شمارنده‌های سبک برای /metrics است.
// به‌جای وابستگی به کتابخانه Prometheus، خودمان فرمت متنی استاندارد را می‌نویسیم.
type Metrics struct {
	started   time.Time
	Requests  atomic.Int64
	Errors5xx atomic.Int64
	Errors4xx atomic.Int64
	InFlight  atomic.Int64
	Pool      func() (open, inUse, idle, maxOpen int, wait int64)
}

func NewMetrics() *Metrics {
	return &Metrics{started: time.Now()}
}

// Middleware شمارش درخواست‌ها.
func (m *Metrics) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.Requests.Add(1)
		m.InFlight.Add(1)
		defer m.InFlight.Add(-1)

		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)

		switch {
		case sw.status >= 500:
			m.Errors5xx.Add(1)
		case sw.status >= 400:
			m.Errors4xx.Add(1)
		}
	})
}

// Handler خروجی متنی Prometheus.
func (m *Metrics) Handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")

		write := func(name, typ, help string, value any) {
			fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n%s %v\n", name, help, name, typ, name, value)
		}

		write("omegaform_up", "gauge", "۱ اگر سرویس بالا باشد", 1)
		write("omegaform_uptime_seconds", "counter", "مدت زمان اجرا", time.Since(m.started).Seconds())
		write("omegaform_http_requests_total", "counter", "کل درخواست‌های HTTP", m.Requests.Load())
		write("omegaform_http_4xx_total", "counter", "پاسخ‌های 4xx", m.Errors4xx.Load())
		write("omegaform_http_5xx_total", "counter", "پاسخ‌های 5xx", m.Errors5xx.Load())
		write("omegaform_http_in_flight", "gauge", "درخواست‌های در حال اجرا", m.InFlight.Load())

		if m.Pool != nil {
			open, inUse, idle, maxOpen, wait := m.Pool()
			write("omegaform_db_open_connections", "gauge", "اتصال‌های باز", open)
			write("omegaform_db_in_use", "gauge", "اتصال‌های در استفاده", inUse)
			write("omegaform_db_idle", "gauge", "اتصال‌های بیکار", idle)
			write("omegaform_db_max_open", "gauge", "سقف اتصال", maxOpen)
			write("omegaform_db_acquire_wait_total", "counter", "دفعات انتظار برای اتصال", wait)
		}
	}
}
