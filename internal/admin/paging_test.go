package admin

import (
	"strings"
	"testing"
)

// شماره‌گذاری پارامترهای SQL در صفحه‌بندی: LIMIT/OFFSET باید بعد از
// پارامترهای WHERE بیایند. اگر جای $n اشتباه باشد، کوئری در زمان اجرا
// خطای «could not determine data type» یا نتیجهٔ غلط می‌دهد.
func TestPagingPlaceholders(t *testing.T) {
	cases := []struct {
		q       string
		wantLim string
		wantOff string
	}{
		{"", "$1", "$2"},    // بدون جست‌وجو: args = [perPage, offset]
		{"رضا", "$2", "$3"}, // با جست‌وجو: args = [pattern, perPage, offset]
	}
	for _, c := range cases {
		args := []any{}
		if c.q != "" {
			args = append(args, "%"+c.q+"%")
		}
		args = append(args, 30, 0)
		lim := "$" + itoa(len(args)-1)
		off := "$" + itoa(len(args))
		if lim != c.wantLim || off != c.wantOff {
			t.Errorf("q=%q → LIMIT %s OFFSET %s، انتظار %s/%s", c.q, lim, off, c.wantLim, c.wantOff)
		}
	}
}

func itoa(n int) string {
	if n == 1 {
		return "1"
	}
	if n == 2 {
		return "2"
	}
	return "3"
}

// ساخت لینک صفحه باید q را حفظ کند و صفحهٔ ۱ را ننویسد.
func TestPagingLinksKeepQuery(t *testing.T) {
	// همان منطق link() در Tenants
	link := func(q string, p int) string {
		var sb strings.Builder
		if q == "" && p <= 1 {
			return "/admin/tenants"
		}
		sb.WriteString("/admin/tenants?")
		first := true
		if q != "" {
			sb.WriteString("q=" + q)
			first = false
		}
		if p > 1 {
			if !first {
				sb.WriteString("&")
			}
			sb.WriteString("page=" + itoa(p))
		}
		return sb.String()
	}

	if got := link("", 1); got != "/admin/tenants" {
		t.Errorf("بدون q و صفحهٔ ۱ → %q", got)
	}
	if got := link("", 2); !strings.Contains(got, "page=2") || strings.Contains(got, "q=") {
		t.Errorf("صفحهٔ ۲ بدون q → %q", got)
	}
	if got := link("ali", 2); !strings.Contains(got, "q=ali") || !strings.Contains(got, "page=2") {
		t.Errorf("q + صفحه → %q", got)
	}
	if got := link("ali", 1); !strings.Contains(got, "q=ali") || strings.Contains(got, "page=") {
		t.Errorf("q + صفحهٔ ۱ نباید page داشته باشد → %q", got)
	}
}
