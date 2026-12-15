CREATE TABLE sms_recovery_challenges (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    code_hash BYTEA NOT NULL,
    delivery_id BYTEA NOT NULL,
    auth_epoch BIGINT NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    pending BOOLEAN NOT NULL DEFAULT true,
    expires_at TIMESTAMPTZ NOT NULL
);
DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='exam_app') THEN
   GRANT SELECT, INSERT, UPDATE, DELETE ON sms_recovery_challenges TO exam_app;
 END IF;
 IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='exam_admin') THEN
   GRANT SELECT, INSERT, UPDATE, DELETE ON sms_recovery_challenges TO exam_admin;
 END IF;
END $$;
