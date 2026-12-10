-- OmegaForm — مهاجرت ۰۰۰۵
-- درخواست ارتقای پلن. چون درگاه پرداخت وصل نیست، مشتری از صفحه
-- «پلن و صورتحساب» درخواست می‌دهد و مدیر کل آن را تأیید یا رد می‌کند.
-- تأیید، پلن مشتری را عوض می‌کند (همان کاری که دکمه پلن در /admin/tenants
-- انجام می‌دهد) و درخواست را «تأییدشده» علامت می‌زند.

CREATE TABLE IF NOT EXISTS upgrade_requests (
    id          BIGSERIAL PRIMARY KEY,
    tenant_id   BIGINT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id     BIGINT REFERENCES users(id) ON DELETE SET NULL,
    plan_code   TEXT   NOT NULL,
    note        TEXT   NOT NULL DEFAULT '',
    status      TEXT   NOT NULL DEFAULT 'pending'
                CHECK (status IN ('pending', 'approved', 'rejected')),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    resolved_at TIMESTAMPTZ,
    resolved_by BIGINT REFERENCES users(id) ON DELETE SET NULL
);

-- هر مشتری در هر لحظه فقط یک درخواست باز دارد.
CREATE UNIQUE INDEX IF NOT EXISTS ux_upgrade_requests_open
    ON upgrade_requests (tenant_id)
    WHERE status = 'pending';

CREATE INDEX IF NOT EXISTS ix_upgrade_requests_status
    ON upgrade_requests (status, created_at DESC);

ALTER TABLE upgrade_requests ENABLE ROW LEVEL SECURITY;
ALTER TABLE upgrade_requests FORCE ROW LEVEL SECURITY;

-- مشتری فقط درخواست‌های خودش را می‌بیند و می‌سازد.
CREATE POLICY tenant_isolation ON upgrade_requests
    USING      (tenant_id = current_tenant())
    WITH CHECK (tenant_id = current_tenant());

-- مجوزها برای نقش‌های اپ (مثل مهاجرت ۰۰۰۴، تکرارپذیر).
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'exam_app') THEN
        GRANT SELECT, INSERT, UPDATE ON upgrade_requests TO exam_app;
        GRANT USAGE, SELECT ON SEQUENCE upgrade_requests_id_seq TO exam_app;
    END IF;
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'exam_admin') THEN
        GRANT SELECT, INSERT, UPDATE ON upgrade_requests TO exam_admin;
        GRANT USAGE, SELECT ON SEQUENCE upgrade_requests_id_seq TO exam_admin;
    END IF;
END $$;
