-- OmegaForm — مهاجرت ۰۰۰۴
-- ترمیم مجوزهای نقش‌ها.
--
-- چرا لازم است؟ مجوزها در migration ۰۰۰۲ فقط یک‌بار و «اگر نقش وجود داشت»
-- داده می‌شدند. اگر نصب قدیمی باشد یا نقش‌ها بعد از مهاجرت ساخته شده باشند،
-- دسترسی‌ها ناقص می‌مانند و پنل مدیر با «permission denied» شکست می‌خورد.
-- این مهاجرت بی‌خطر و تکرارپذیر است.
--
-- توجه: عضویت نقش (GRANT exam_admin TO <کاربر اپ>) را نمی‌توان از اینجا داد،
-- چون مالک نقش کاربر postgres است. آن کار در install.sh انجام می‌شود.

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'exam_app') THEN
        GRANT USAGE ON SCHEMA public TO exam_app;
        GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO exam_app;
        GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO exam_app;
    END IF;

    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'exam_admin') THEN
        GRANT USAGE ON SCHEMA public TO exam_admin;
        -- پنل مدیر پلن و وضعیت مشتری را تغییر می‌دهد، پس فقط SELECT کافی نیست.
        GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO exam_admin;
        GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO exam_admin;
    END IF;
END $$;
