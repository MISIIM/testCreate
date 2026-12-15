-- Legacy mobile_verified_at values were not all backed by real delivery.
-- Recovery verification is bound to the exact number, never backfilled.
ALTER TABLE users ADD COLUMN recovery_verified_mobile TEXT;
ALTER TABLE otp_codes ADD COLUMN trusted_delivery BOOLEAN NOT NULL DEFAULT false;
