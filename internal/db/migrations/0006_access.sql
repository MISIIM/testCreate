-- OmegaForm — مهاجرت ۰۰۰۶
-- دسترسی فردی و سازمانی:
--   ۱) هر فضای کاری نوع مشخصی دارد: personal یا organization.
--   ۲) هر پلن سقف تعداد عضو (صندلی) دارد؛ افزودنی صندلی برای آینده آماده است.
--   ۳) دعوت عضو با لینک یک‌بارمصرف + شماره موبایل.
--   ۴) نقش‌های فضای کاری از قبل در tenant_members بودند (owner/admin/operator/viewer)
--      ولی هیچ‌جا خوانده نمی‌شدند؛ از این نسخه اعمال می‌شوند.

-- ---------------------------------------------------------------- ۱) پلن‌ها
ALTER TABLE plans ADD COLUMN IF NOT EXISTS max_members INT NOT NULL DEFAULT 1;

UPDATE plans SET max_members = CASE code
    WHEN 'free'  THEN 1
    WHEN 'trial' THEN 3
    WHEN 'basic' THEN 5
    WHEN 'pro'   THEN 20
    ELSE GREATEST(max_members, 1)
END
WHERE code IN ('free', 'trial', 'basic', 'pro');

-- ------------------------------------------------------------- ۲) فضاها
ALTER TABLE tenants ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'personal';
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'tenants_kind_check'
    ) THEN
        ALTER TABLE tenants
            ADD CONSTRAINT tenants_kind_check CHECK (kind IN ('personal', 'organization'));
    END IF;
END $$;

-- افزودنی صندلی (خرید صندلی بیشتر از سقف پلن) — فعلاً صفر، بعداً در UI خریداری می‌شود.
ALTER TABLE tenants ADD COLUMN IF NOT EXISTS extra_seats INT NOT NULL DEFAULT 0;

-- ------------------------------------------------------------ ۳) دعوت‌ها
CREATE TABLE IF NOT EXISTS tenant_invites (
    id               BIGSERIAL PRIMARY KEY,
    tenant_id        BIGINT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    mobile           TEXT   NOT NULL,
    role             TEXT   NOT NULL CHECK (role IN ('admin', 'operator', 'viewer')),
    token            TEXT   NOT NULL UNIQUE,
    note             TEXT   NOT NULL DEFAULT '',
    created_by       BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at       TIMESTAMPTZ NOT NULL DEFAULT now() + interval '14 days',
    accepted_at      TIMESTAMPTZ,
    accepted_user_id BIGINT REFERENCES users(id) ON DELETE SET NULL
);

-- برای هر فضای کاری و هر شماره، فقط یک دعوت باز.
CREATE UNIQUE INDEX IF NOT EXISTS ux_tenant_invites_open
    ON tenant_invites (tenant_id, mobile)
    WHERE accepted_at IS NULL;

CREATE INDEX IF NOT EXISTS ix_tenant_invites_token ON tenant_invites (token);

ALTER TABLE tenant_invites ENABLE ROW LEVEL SECURITY;
ALTER TABLE tenant_invites FORCE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS tenant_isolation ON tenant_invites;
CREATE POLICY tenant_isolation ON tenant_invites
    USING      (tenant_id = current_tenant())
    WITH CHECK (tenant_id = current_tenant());

-- ------------------------------------------------------------- ۴) مجوزها
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'exam_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON tenant_invites TO exam_app;
        GRANT USAGE, SELECT ON SEQUENCE tenant_invites_id_seq TO exam_app;
    END IF;
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'exam_admin') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON tenant_invites TO exam_admin;
        GRANT USAGE, SELECT ON SEQUENCE tenant_invites_id_seq TO exam_admin;
    END IF;
END $$;
