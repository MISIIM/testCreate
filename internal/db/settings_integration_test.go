package db

import (
	"context"
	"os"
	"testing"
)

// این تست فقط با متغیر TEST_DATABASE_URL اجرا می‌شود (نه در CI پیش‌فرض).
// مهاجرت‌ها را اجرا می‌کند تا مطمئن شویم 0007 و 0008 واقعاً روی
// PostgreSQL کار می‌کنند و GRANT درست داده می‌شود.
func testDB(t *testing.T) *DB {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL تنظیم نشده")
	}
	d, err := Open(dsn, 2, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(context.Background(), testLogger(t)); err != nil {
		t.Fatalf("مهاجرت: %v", err)
	}
	return d
}

func TestSettingsRoundTrip(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()

	// پاک‌سازی اولیه
	if err := d.SaveSetting(ctx, "test_key", "", 0); err != nil {
		t.Fatal(err)
	}
	v, err := d.Setting(ctx, "test_key")
	if err != nil {
		t.Fatal(err)
	}
	if v != "" {
		t.Errorf("کلید تازه باید خالی باشد، بود %q", v)
	}

	// نوشتن
	if err := d.SaveSetting(ctx, "test_key", "مقدار اول", 0); err != nil {
		t.Fatal(err)
	}
	if v, _ := d.Setting(ctx, "test_key"); v != "مقدار اول" {
		t.Errorf("Setting = %q", v)
	}

	// upsert (همان کلید، مقدار جدید)
	if err := d.SaveSetting(ctx, "test_key", "مقدار دوم", 0); err != nil {
		t.Fatal(err)
	}
	if v, _ := d.Setting(ctx, "test_key"); v != "مقدار دوم" {
		t.Errorf("پس از upsert = %q", v)
	}

	// مقدار خالی = حذف ردیف
	if err := d.SaveSetting(ctx, "test_key", "   ", 0); err != nil {
		t.Fatal(err)
	}
	if v, _ := d.Setting(ctx, "test_key"); v != "" {
		t.Errorf("پس از پاک‌سازی = %q", v)
	}

	// کلید ناموجود خطا نمی‌دهد
	if v, err := d.Setting(ctx, "never_set_key_xyz"); err != nil || v != "" {
		t.Errorf("کلید ناموجود → %q، %v", v, err)
	}
}

// جدول باید برای نقش‌های اپ قابل خواندن باشد (مهاجرت 0008).
func TestSettingsTableGrants(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	var canApp, canAdmin bool
	err := d.SQL().QueryRowContext(ctx, `
		SELECT
		  has_table_privilege('exam_app',   'key_value_settings', 'SELECT'),
		  has_table_privilege('exam_admin', 'key_value_settings', 'SELECT')`,
	).Scan(&canApp, &canAdmin)
	if err != nil {
		t.Skipf("نقش‌ها روی این دیتابیس ساخته نشده‌اند: %v", err)
	}
	if !canApp {
		t.Error("exam_app مجوز SELECT روی key_value_settings ندارد")
	}
	if !canAdmin {
		t.Error("exam_admin مجوز SELECT روی key_value_settings ندارد")
	}
}
