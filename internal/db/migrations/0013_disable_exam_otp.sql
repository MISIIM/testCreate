-- Participant entry is password/list-only for now. Convert any interim OTP exams
-- to password mode (their roster credentials were already generated) and remove
-- the transient exam OTP codes. Existing account login OTP tables are untouched.
UPDATE exams
   SET settings = jsonb_set(COALESCE(settings,'{}'::jsonb), '{access_mode}', '"password"'::jsonb, true)
 WHERE settings->>'access_mode' = 'otp';
DROP TABLE IF EXISTS exam_otp_codes;
