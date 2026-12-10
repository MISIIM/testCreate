package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// key_value_settings تنظیمات سراسری سامانه را نگه می‌دارد (مهاجرت ۰۰۰۷).
// این جدول per-tenant نیست و RLS ندارد؛ فقط پنل مدیر کل آن را می‌نویسد.

// Setting یک مقدار تنظیم را می‌خواند. اگر کلید نبود رشته خالی برمی‌گردد.
func (d *DB) Setting(ctx context.Context, key string) (string, error) {
	var v string
	err := d.sql.QueryRowContext(ctx,
		`SELECT value FROM key_value_settings WHERE key = $1`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return v, nil
}

// SaveSetting مقدار تنظیم را می‌نویسد (upsert). userID می‌تواند صفر باشد.
//
// مقدار خالی یعنی «حذف تنظیم»: ردیف پاک می‌شود تا مقدار پیش‌فرض (متغیر
// محیطی) دوباره اثر کند. اگر به‌جای حذف، رشتهٔ خالی ذخیره کنیم، پنل مدیر
// برای همیشه روی env سایه می‌انداخت و راه برگشت نبود.
func (d *DB) SaveSetting(ctx context.Context, key, value string, userID int64) error {
	if strings.TrimSpace(value) == "" {
		_, err := d.sql.ExecContext(ctx, `DELETE FROM key_value_settings WHERE key = $1`, key)
		return err
	}
	var by any
	if userID > 0 {
		by = userID
	}
	_, err := d.sql.ExecContext(ctx,
		`INSERT INTO key_value_settings (key, value, updated_by, updated_at)
		      VALUES ($1, $2, $3, now())
		 ON CONFLICT (key) DO UPDATE
		    SET value = EXCLUDED.value,
		        updated_by = EXCLUDED.updated_by,
		        updated_at = now()`,
		key, value, by)
	return err
}
