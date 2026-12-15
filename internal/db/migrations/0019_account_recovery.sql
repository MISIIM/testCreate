-- Existing sessions have epoch zero and remain valid until a password reset.
ALTER TABLE users ADD COLUMN auth_epoch BIGINT NOT NULL DEFAULT 0;
CREATE TABLE account_recovery_codes (
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code_hash BYTEA NOT NULL,
    batch_hash BYTEA NOT NULL,
    active BOOLEAN NOT NULL DEFAULT false,
    expires_at TIMESTAMPTZ,
    PRIMARY KEY (user_id, code_hash)
);
CREATE INDEX ix_recovery_codes_user_batch ON account_recovery_codes(user_id, batch_hash);
DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='exam_app') THEN
   GRANT SELECT, INSERT, UPDATE, DELETE ON account_recovery_codes TO exam_app;
 END IF;
 IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='exam_admin') THEN
   GRANT SELECT, INSERT, UPDATE, DELETE ON account_recovery_codes TO exam_admin;
 END IF;
END $$;
