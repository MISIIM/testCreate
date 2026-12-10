package admin

import (
	"strings"
	"testing"
)

func TestErrorHint(t *testing.T) {
	cases := []struct {
		msg      string
		wantHint bool
		wantSub  string
	}{
		{`pq: permission denied for table tenants (42501)`, true, "GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES"},
		{`pq: permission denied to set role "exam_admin"`, true, "GRANT exam_admin TO omegaform"},
		{`pq: relation "tenants" does not exist`, true, "install.sh"},
		{"نقش مدیر تنظیم نشده", true, "DB_ADMIN_ROLE"},
		{"خطای کاملاً بی‌ربط", false, ""},
		{"", false, ""},
	}
	for _, c := range cases {
		got := errorHint(c.msg)
		if c.wantHint && got == "" {
			t.Errorf("برای %q راهنمایی نداد", c.msg)
			continue
		}
		if !c.wantHint && got != "" {
			t.Errorf("برای %q نباید راهنمایی بدهد، داد: %q", c.msg, got)
			continue
		}
		if c.wantSub != "" && !strings.Contains(got, c.wantSub) {
			t.Errorf("راهنمای %q شامل %q نیست", c.msg, c.wantSub)
		}
	}
}
