-- OmegaForm — مهاجرت ۰۰۰۷
-- تنظیمات سامانه‌ای که مدیر کل از پنل تغییر می‌دهد (بدون نیاز به ویرایش env و ری‌استارت).
-- اولین کلیدِ استفاده‌شده: support_contact — راه تماس پشتیبانی برای «رمز را فراموش کردم».
-- جدول عمومی است (نه per-tenant) و RLS ندارد؛ فقط از مسیر /admin نوشته/خوانده می‌شود.

CREATE TABLE IF NOT EXISTS key_value_settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by BIGINT REFERENCES users(id) ON DELETE SET NULL
);

COMMENT ON TABLE key_value_settings IS
    'تنظیمات سراسری سامانه؛ فقط خواندن/نوشتن از پنل مدیر کل.';
