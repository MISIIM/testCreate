-- Email-only accounts do not require a phone number. Existing users remain unchanged;
-- legacy email values are not automatically considered verified.
ALTER TABLE users ALTER COLUMN mobile DROP NOT NULL;
ALTER TABLE users ADD COLUMN email_verified_at TIMESTAMPTZ;
ALTER TABLE users ADD CONSTRAINT users_login_identifier CHECK (mobile IS NOT NULL OR (email IS NOT NULL AND btrim(email) <> ''));

-- Pending signup and account-link challenges are never usable before delivery.
CREATE TABLE email_auth_challenges (
    purpose TEXT NOT NULL CHECK (purpose IN ('signup','link')),
    email TEXT NOT NULL,
    user_id BIGINT REFERENCES users(id) ON DELETE CASCADE,
    auth_epoch BIGINT NOT NULL DEFAULT 0,
    full_name TEXT NOT NULL DEFAULT '',
    password_hash TEXT NOT NULL DEFAULT '',
    code_hash BYTEA NOT NULL,
    delivery_id BYTEA NOT NULL,
    pending BOOLEAN NOT NULL DEFAULT true,
    attempts INTEGER NOT NULL DEFAULT 0,
    expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (purpose, email)
);
CREATE INDEX ix_email_challenges_expiry ON email_auth_challenges(expires_at);
DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='exam_app') THEN
   GRANT SELECT, INSERT, UPDATE, DELETE ON email_auth_challenges TO exam_app;
 END IF;
 IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='exam_admin') THEN
   GRANT SELECT, INSERT, UPDATE, DELETE ON email_auth_challenges TO exam_admin;
 END IF;
END $$;
