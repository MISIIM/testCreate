-- Per-exam participant access lists and purpose-separated exam OTPs.
CREATE TABLE exam_roster (
    id BIGSERIAL PRIMARY KEY,
    tenant_id BIGINT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    exam_id BIGINT NOT NULL REFERENCES exams(id) ON DELETE CASCADE,
    full_name TEXT NOT NULL,
    mobile TEXT NOT NULL,
    identifier TEXT NOT NULL,
    password_hash TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (exam_id, identifier),
    UNIQUE (exam_id, mobile)
);
CREATE INDEX ix_exam_roster_exam ON exam_roster(exam_id);
ALTER TABLE exam_roster ENABLE ROW LEVEL SECURITY;
ALTER TABLE exam_roster FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON exam_roster
    USING (tenant_id = current_tenant())
    WITH CHECK (tenant_id = current_tenant());

CREATE TABLE exam_otp_codes (
    tenant_id BIGINT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    exam_id BIGINT NOT NULL REFERENCES exams(id) ON DELETE CASCADE,
    mobile TEXT NOT NULL,
    code_hash BYTEA NOT NULL,
    attempts INT NOT NULL DEFAULT 0,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (exam_id, mobile)
);
CREATE INDEX ix_exam_otp_expiry ON exam_otp_codes(expires_at);
ALTER TABLE exam_otp_codes ENABLE ROW LEVEL SECURITY;
ALTER TABLE exam_otp_codes FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON exam_otp_codes
    USING (tenant_id = current_tenant())
    WITH CHECK (tenant_id = current_tenant());
DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='exam_app') THEN
   GRANT SELECT, INSERT, UPDATE, DELETE ON exam_roster, exam_otp_codes TO exam_app;
   GRANT USAGE, SELECT ON SEQUENCE exam_roster_id_seq TO exam_app;
 END IF;
 IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='exam_admin') THEN
   GRANT SELECT, INSERT, UPDATE, DELETE ON exam_roster, exam_otp_codes TO exam_admin;
   GRANT USAGE, SELECT ON SEQUENCE exam_roster_id_seq TO exam_admin;
 END IF;
END $$;
