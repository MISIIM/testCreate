-- Brute-force protection for low-entropy participant passwords and OTPs.
CREATE TABLE exam_access_throttle (
    tenant_id BIGINT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    exam_id BIGINT NOT NULL REFERENCES exams(id) ON DELETE CASCADE,
    identity_hash BYTEA NOT NULL,
    failures INT NOT NULL DEFAULT 0,
    locked_until TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (exam_id, identity_hash)
);
ALTER TABLE exam_access_throttle ENABLE ROW LEVEL SECURITY;
ALTER TABLE exam_access_throttle FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON exam_access_throttle
    USING (tenant_id = current_tenant())
    WITH CHECK (tenant_id = current_tenant());
DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='exam_app') THEN
   GRANT SELECT, INSERT, UPDATE, DELETE ON exam_access_throttle TO exam_app;
 END IF;
 IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='exam_admin') THEN
   GRANT SELECT, INSERT, UPDATE, DELETE ON exam_access_throttle TO exam_admin;
 END IF;
END $$;
