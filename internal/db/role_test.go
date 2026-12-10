package db

import (
	"context"
	"os"
	"testing"
)

// تست واقعی RLS: خواندن key_value_settings با نقش exam_app باید کار کند.
// این همان چیزی است که صفحهٔ ورود (بدون احراز) انجام می‌دهد.
func TestSettingAsExamApp(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL تنظیم نشده")
	}
	// اتصال با نقش محدود، مثل production
	d, err := Open(dsn, 2, 1, "exam_app")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	if err := d.Migrate(context.Background(), testLogger(t)); err != nil {
		t.Fatalf("مهاجرت با نقش exam_app شکست خورد: %v", err)
	}

	ctx := context.Background()
	// نوشتن (پنل مدیر با exam_admin این کار را می‌کند؛ exam_app هم مجوز دارد)
	if err := d.SaveSetting(ctx, "role_test_key", "v1", 0); err != nil {
		t.Fatalf("نوشتن با exam_app: %v", err)
	}
	v, err := d.Setting(ctx, "role_test_key")
	if err != nil {
		t.Fatalf("خواندن با exam_app: %v", err)
	}
	if v != "v1" {
		t.Errorf("مقدار = %q", v)
	}
	_ = d.SaveSetting(ctx, "role_test_key", "", 0)
}
