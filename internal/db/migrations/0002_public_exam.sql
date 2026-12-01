-- OmegaForm — مهاجرت ۰۰۰۲
-- نگاشت «کد عمومی آزمون → شناسه» و تنظیم مجوزهای نقش‌ها.
--
-- چرا این جدول لازم است؟
--   جدول exams با RLS و FORCE محافظت می‌شود؛ شرکت‌کننده‌ای که فقط کد ۸ رقمی
--   در دست دارد هیچ زمینه مستأجری ندارد، پس نمی‌تواند آزمون را پیدا کند.
--   راه‌حل امن: یک جدول کوچک و بدون RLS که فقط می‌گوید «این کد متعلق به کدام
--   آزمون و کدام مستأجر است». هیچ داده حساسی در آن نیست و پس از یافتن آزمون،
--   خودِ خواندن آزمون همچنان زیر RLS و با زمینه همان مستأجر انجام می‌شود.

CREATE TABLE IF NOT EXISTS exam_public_index (
    unique_code TEXT        PRIMARY KEY,
    exam_id     BIGINT      NOT NULL,
    tenant_id   BIGINT      NOT NULL,
    is_active   BOOLEAN     NOT NULL DEFAULT true,
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS ix_exam_public_tenant ON exam_public_index (tenant_id);
CREATE INDEX IF NOT EXISTS ix_exam_public_exam   ON exam_public_index (exam_id);

CREATE OR REPLACE FUNCTION sync_exam_public_index() RETURNS trigger AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        DELETE FROM exam_public_index WHERE exam_id = OLD.id;
        RETURN OLD;
    END IF;
    INSERT INTO exam_public_index (unique_code, exam_id, tenant_id, is_active, updated_at)
    VALUES (NEW.unique_code, NEW.id, NEW.tenant_id, NEW.deleted_at IS NULL, now())
    ON CONFLICT (unique_code) DO UPDATE
        SET exam_id    = EXCLUDED.exam_id,
            tenant_id  = EXCLUDED.tenant_id,
            is_active  = EXCLUDED.is_active,
            updated_at = now();
    RETURN NEW;
END $$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_exam_public_index ON exams;
CREATE TRIGGER trg_exam_public_index
    AFTER INSERT OR UPDATE OF unique_code, deleted_at ON exams
    FOR EACH ROW EXECUTE FUNCTION sync_exam_public_index();

-- پرکردن اولیه برای آزمون‌هایی که از قبل وجود دارند
INSERT INTO exam_public_index (unique_code, exam_id, tenant_id, is_active)
SELECT unique_code, id, tenant_id, deleted_at IS NULL FROM exams
ON CONFLICT (unique_code) DO NOTHING;

-- ---------------------------------------------------------------------
--  مجوزها: نقش اپ (RLS) و نقش مدیر (بدون RLS)
-- ---------------------------------------------------------------------
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'exam_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON exam_public_index TO exam_app;
        GRANT SELECT ON exam_public_index TO exam_admin;
    END IF;
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'exam_admin') THEN
        -- پنل مدیر باید بتواند پلن/وضعیت مشتری را تغییر دهد.
        GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO exam_admin;
        GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO exam_admin;
    END IF;
END $$;

-- ---------------------------------------------------------------------
--  ایندکس‌های کاربردی پنل
-- ---------------------------------------------------------------------
CREATE INDEX IF NOT EXISTS ix_exams_tenant_created ON exams (tenant_id, created_at DESC);
CREATE INDEX IF NOT EXISTS ix_subs_tenant_active    ON subscriptions (tenant_id) WHERE status = 'active';
