-- Previously issued OTPs must not survive this security upgrade as usable codes.
ALTER TABLE otp_codes ADD COLUMN delivery_pending BOOLEAN NOT NULL DEFAULT true;
ALTER TABLE otp_codes ADD COLUMN delivery_id BYTEA;

-- Shared, bounded-window authentication throttles. Identifiers are keyed hashes.
CREATE TABLE auth_rate_limits (
    key_hash BYTEA PRIMARY KEY,
    attempts INTEGER NOT NULL CHECK (attempts > 0),
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX ix_auth_rate_limits_expiry ON auth_rate_limits(expires_at);
DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='exam_app') THEN
   GRANT SELECT, INSERT, UPDATE, DELETE ON auth_rate_limits TO exam_app;
 END IF;
 IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='exam_admin') THEN
   GRANT SELECT, INSERT, UPDATE, DELETE ON auth_rate_limits TO exam_admin;
 END IF;
END $$;
