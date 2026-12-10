-- OmegaForm — مهاجرت ۰۰۰۸
-- مجوز جدول تنظیمات سامانه برای نقش‌های اپ.
--
-- چرا مهاجرت جدا شد؟ مهاجرت ۰۰۰۷ جدول را ساخت، ولی چک‌سام همهٔ فایل‌ها در
-- schema_migrations ثبت می‌شود؛ اگر GRANT را داخل ۰۰۰۷ اضافه می‌کردیم، سرورهایی
-- که ۰۰۰۷ را قبلاً اجرا کرده‌اند خطای «فایل پس از اجرا تغییر کرده است» می‌گرفتند.
--
-- صفحهٔ ورود (رمز فراموش‌شده) بدون احراز کاربر راه تماس پشتیبانی را از همین
-- جدول می‌خواند و با نقش exam_app کار می‌کند؛ بدون این مجوز فقط SELECT خطا
-- می‌داد و صفحه با راه تماس خالی بالا می‌آمد.
-- الگو مثل مهاجرت ۰۰۰۴/۰۰۰۵: تکرارپذیر و بی‌خطر اگر نقش هنوز ساخته نشده باشد.

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'exam_app') THEN
        GRANT SELECT, INSERT, UPDATE ON key_value_settings TO exam_app;
    END IF;
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'exam_admin') THEN
        GRANT SELECT, INSERT, UPDATE ON key_value_settings TO exam_admin;
    END IF;
END $$;
