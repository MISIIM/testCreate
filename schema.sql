-- =====================================================================
--  Exam Platform — Schema مرجع (PostgreSQL 16+)
--  نسخه ۲ — اصلاح‌شده بر اساس review-test_artifact.md
--  این فایل مرجع طراحی است؛ در پروژه واقعی به migration های goose شکسته می‌شود.
-- =====================================================================

-- ---------------------------------------------------------------------
--  بخش ۰: نقش‌های دیتابیس (یک‌بار توسط DBA اجرا می‌شود، نه در migration)
-- ---------------------------------------------------------------------
-- CREATE ROLE exam_owner LOGIN;                    -- مالک جداول، اپ به آن دسترسی ندارد
-- CREATE ROLE app_user  LOGIN PASSWORD '...' NOBYPASSRLS;   -- پنل مشتری + موتور آزمون
-- CREATE ROLE app_admin LOGIN PASSWORD '...' BYPASSRLS;     -- فقط /superadmin/*
--
-- اپ با app_user وصل می‌شود؛ RLS به‌صورت fail-closed عمل می‌کند:
-- اگر app.current_tenant تنظیم نشده باشد، صفر ردیف دیده می‌شود.

CREATE EXTENSION IF NOT EXISTS pgcrypto;      -- gen_random_uuid برای نام فایل‌ها
-- pg_stat_statements باید ابتدا در shared_preload_libraries باشد، وگرنه خطا می‌دهد:
-- CREATE EXTENSION IF NOT EXISTS pg_stat_statements;

-- ---------------------------------------------------------------------
--  بخش ۱: توابع عمومی
-- ---------------------------------------------------------------------
CREATE OR REPLACE FUNCTION set_updated_at() RETURNS trigger AS $$
BEGIN
    NEW.updated_at = now();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

-- دسترسی به tenant جاری. NULL اگر تنظیم نشده باشد → شرط نادرست → fail-closed.
CREATE OR REPLACE FUNCTION current_tenant() RETURNS bigint AS $$
    SELECT NULLIF(current_setting('app.current_tenant', true), '')::bigint;
$$ LANGUAGE sql STABLE;

-- کاربر جاری (برای سیاست‌های مربوط به فهرست مستأجرها و سوییچ مشتری)
CREATE OR REPLACE FUNCTION current_user_id() RETURNS bigint AS $$
    SELECT NULLIF(current_setting('app.current_user', true), '')::bigint;
$$ LANGUAGE sql STABLE;

-- ---------------------------------------------------------------------
--  بخش ۲: هویت و مستأجرها  (رفع ایراد ۱)
-- ---------------------------------------------------------------------
CREATE TABLE users (
    id            BIGSERIAL PRIMARY KEY,
    full_name     TEXT        NOT NULL,
    mobile        TEXT        NOT NULL,          -- هویت اصلی (OTP پیامکی)
    mobile_verified_at TIMESTAMPTZ,
    email         TEXT,                          -- اختیاری
    password_hash TEXT,                          -- argon2id؛ NULL اگر ورود فقط با OTP باشد
    role          TEXT        NOT NULL DEFAULT 'customer'
                              CHECK (role IN ('super_admin', 'customer')),
    is_active     BOOLEAN     NOT NULL DEFAULT true,
    failed_logins INT         NOT NULL DEFAULT 0,
    locked_until  TIMESTAMPTZ,
    last_login_at TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at    TIMESTAMPTZ
);
-- یکتایی ایمیل/موبایل به‌صورت case-insensitive و فقط روی رکوردهای حذف‌نشده
-- (در migration واقعی می‌توان از CITEXT استفاده کرد؛ اینجا با ایندکس تابعی.)
CREATE UNIQUE INDEX uq_users_email  ON users (lower(email)) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX uq_users_mobile ON users (mobile)       WHERE deleted_at IS NULL;

CREATE TABLE tenants (
    id             BIGSERIAL PRIMARY KEY,
    name           TEXT        NOT NULL,
    slug           TEXT        NOT NULL UNIQUE,
    owner_user_id  BIGINT      REFERENCES users(id) ON DELETE SET NULL,
    status         TEXT        NOT NULL DEFAULT 'active'
                               CHECK (status IN ('active', 'read_only', 'suspended')),
    -- منبع یگانه حقیقت: سهمیه‌ها فقط در plans هستند و از همین‌جا خوانده می‌شوند
    plan_id            INT,
    plan_expires_at    TIMESTAMPTZ,          -- NULL برای پلن رایگان
    -- ردپای تریال (قطعی و تغییرناپذیر)
    trial_used_at      TIMESTAMPTZ,          -- یک‌بار برای همیشه
    trial_ends_at      TIMESTAMPTZ,
    trial_exams_used   INT NOT NULL DEFAULT 0,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at     TIMESTAMPTZ
);

CREATE TABLE tenant_members (
    tenant_id  BIGINT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id    BIGINT NOT NULL REFERENCES users(id)   ON DELETE CASCADE,
    role       TEXT   NOT NULL CHECK (role IN ('owner', 'admin', 'operator', 'viewer')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, user_id)
);

-- ---------------------------------------------------------------------
--  بخش ۳: پلن، اشتراک، تراکنش
-- ---------------------------------------------------------------------
-- مدل تجاری: رایگان همیشگی + آزمایشی ۱۴ روزه + اشتراکی (هر سه فقط ردیف در همین جدول)
CREATE TABLE plans (
    id                          SERIAL PRIMARY KEY,
    code                        TEXT    NOT NULL UNIQUE,   -- 'free', 'trial', 'basic', 'pro', 'annual'
    title                       TEXT    NOT NULL,
    kind                        TEXT    NOT NULL
                                CHECK (kind IN ('free', 'trial', 'paid')),
    price_toman                 BIGINT  NOT NULL DEFAULT 0 CHECK (price_toman >= 0),
    duration_days               INT     NOT NULL CHECK (duration_days > 0),
    -- قواعد لایه آزمایشی (فقط برای kind='trial' معنا دارد)
    trial_days                  INT     CHECK (trial_days > 0),
    trial_max_exams             INT     CHECK (trial_max_exams > 0),
    -- سهمیه‌ها: «فعال هم‌زمان» نه کل تاریخچه
    max_active_exams            INT     NOT NULL DEFAULT 0,
    max_participants_per_exam   INT     NOT NULL DEFAULT 0,
    max_storage_mb              INT     NOT NULL DEFAULT 0,
    max_sse_connections         INT     NOT NULL DEFAULT 5,
    -- دروازه‌های بولی (جدا از سهمیه عددی)
    can_export_results          BOOLEAN NOT NULL DEFAULT false,
    can_see_analytics           BOOLEAN NOT NULL DEFAULT false,
    can_use_live_monitor        BOOLEAN NOT NULL DEFAULT false,
    can_white_label             BOOLEAN NOT NULL DEFAULT false,
    can_send_sms                BOOLEAN NOT NULL DEFAULT false,
    features                    JSONB   NOT NULL DEFAULT '{}'::jsonb,
    is_public                   BOOLEAN NOT NULL DEFAULT true,   -- در صفحه تعرفه نمایش داده شود
    is_active                   BOOLEAN NOT NULL DEFAULT true,
    created_at                  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at                  TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO plans (code, title, kind, price_toman, duration_days,
                   trial_days, trial_max_exams,
                   max_active_exams, max_participants_per_exam, max_storage_mb,
                   max_sse_connections,
                   can_export_results, can_see_analytics, can_use_live_monitor,
                   can_white_label, can_send_sms, is_public)
VALUES
  ('free',  'رایگان',    'free',  0,       36500, NULL, NULL, 1,  30,  50,  1, false, false, false, false, false, true),
  ('trial', 'آزمایشی',   'trial', 0,       14,    14,   3,    10, 500, 1024, 5, true,  true,  true,  false, false, false),
  ('basic', 'پایه',      'paid',  990000,  30,    NULL, NULL, 5,  300, 2048, 5, true,  true,  true,  false, false, true),
  ('pro',   'حرفه‌ای',   'paid',  2490000, 30,    NULL, NULL, 20, 2000, 10240, 20, true, true, true, true,  true,  true);

ALTER TABLE tenants
    ADD CONSTRAINT fk_tenants_plan FOREIGN KEY (plan_id) REFERENCES plans(id);

-- ردپای تریال بر پایه شماره موبایل: یک شماره = یک تریال، حتی اگر حساب حذف و بازساخته شود
CREATE TABLE trial_grants (
    phone_hash      BYTEA PRIMARY KEY,           -- SHA-256(number + server salt)
    first_tenant_id BIGINT REFERENCES tenants(id) ON DELETE SET NULL,
    granted_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- کدهای یک‌بارمصرف ورود (OTP)
CREATE TABLE otp_codes (
    phone_hash  BYTEA NOT NULL,
    code_hash   BYTEA NOT NULL,
    purpose     TEXT  NOT NULL CHECK (purpose IN ('login', 'signup', 'verify')),
    attempts    INT   NOT NULL DEFAULT 0,
    expires_at  TIMESTAMPTZ NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (phone_hash, purpose)
);
CREATE INDEX ix_otp_expiry ON otp_codes (expires_at);

CREATE TABLE subscriptions (
    id         BIGSERIAL PRIMARY KEY,
    tenant_id  BIGINT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    plan_id    INT    NOT NULL REFERENCES plans(id),
    starts_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    status     TEXT NOT NULL DEFAULT 'active'
               CHECK (status IN ('active', 'grace', 'expired', 'canceled')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (expires_at > starts_at)
);
CREATE INDEX ix_subs_tenant ON subscriptions (tenant_id, expires_at DESC);
CREATE INDEX ix_subs_renewal ON subscriptions (expires_at) WHERE status = 'active';
-- هر مستأجر در هر لحظه فقط یک اشتراک فعال دارد (جلوگیری از اشتراک دوبل پس از پرداخت تکراری)
CREATE UNIQUE INDEX uq_subs_one_active ON subscriptions (tenant_id) WHERE status = 'active';

CREATE INDEX ix_tenants_plan ON tenants (plan_id);
CREATE INDEX ix_tenants_trial_expiry ON tenants (trial_ends_at) WHERE trial_ends_at IS NOT NULL;

-- ---------------------------------------------------------------------
--  منبع یگانه حقیقت برای دسترسی‌ها  (بخش ۱۱.۵ سند)
--  state مشتق می‌شود، نه ذخیره‌شده → با Cron از دست رفته هرگز واگرا نمی‌شود.
--  security_invoker=true لازم است وگرنه view با دسترسی مالک اجرا می‌شود و RLS را دور می‌زند.
-- ---------------------------------------------------------------------
CREATE OR REPLACE VIEW v_tenant_effective_plan
WITH (security_invoker = true) AS
SELECT
    t.id     AS tenant_id,
    t.plan_id,
    p.code   AS plan_code,
    p.kind   AS plan_kind,
    p.max_active_exams,
    p.max_participants_per_exam,
    p.max_storage_mb,
    p.max_sse_connections,
    p.can_export_results,
    p.can_see_analytics,
    p.can_use_live_monitor,
    p.can_white_label,
    p.can_send_sms,
    CASE
        WHEN t.deleted_at IS NOT NULL OR t.status = 'suspended' THEN 'suspended'
        WHEN t.status = 'read_only' THEN 'read_only'
        -- اشتراک فعال
        WHEN p.kind = 'paid' AND t.plan_expires_at > now() THEN 'paid'
        -- دوره ارفاق ۷ روزه پس از انقضا
        WHEN p.kind = 'paid' AND t.plan_expires_at > now() - interval '7 days' THEN 'grace'
        -- پس از ارفاق: فقط مشاهده و خروجی
        WHEN p.kind = 'paid' THEN 'read_only'
        -- تریال فعال
        WHEN p.kind = 'trial'
             AND t.trial_ends_at  > now()
             AND t.trial_exams_used < p.trial_max_exams THEN 'trial'
        -- پایان تریال → بازگشت به رایگان، داده سالم
        ELSE 'free'
    END AS state,
    CASE WHEN p.kind = 'trial'
         THEN GREATEST(0, CEIL(EXTRACT(EPOCH FROM (t.trial_ends_at - now())) / 86400))::int
    END AS trial_days_left
FROM tenants t
JOIN plans p ON p.id = t.plan_id;

CREATE TABLE transactions (
    id          BIGSERIAL PRIMARY KEY,
    tenant_id   BIGINT      NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    plan_id     INT         NOT NULL REFERENCES plans(id),
    amount      BIGINT      NOT NULL CHECK (amount >= 0),
    gateway     TEXT        NOT NULL CHECK (gateway IN ('zarinpal', 'zibal', 'idpay')),
    authority   TEXT        NOT NULL,
    ref_id      TEXT,
    status      TEXT        NOT NULL DEFAULT 'pending'
                            CHECK (status IN ('pending', 'paid', 'failed', 'refunded')),
    raw_payload JSONB,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- آخرین خط دفاع در برابر replay: یک authority در هر درگاه فقط یک ردیف
CREATE UNIQUE INDEX uq_tx_authority ON transactions (gateway, authority);
CREATE INDEX ix_tx_tenant_created  ON transactions (tenant_id, created_at DESC);
CREATE INDEX ix_tx_pending_recon   ON transactions (created_at)
    WHERE status = 'pending';

-- ---------------------------------------------------------------------
--  بخش ۴: فایل‌ها و سهمیه ذخیره‌سازی  (رفع ایراد ۲۴)
-- ---------------------------------------------------------------------
CREATE TABLE files (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   BIGINT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    kind        TEXT   NOT NULL CHECK (kind IN ('question_image', 'option_image', 'logo')),
    mime        TEXT   NOT NULL CHECK (mime IN ('image/webp')),
    width_px    INT    NOT NULL CHECK (width_px > 0 AND width_px <= 1200),
    height_px   INT    NOT NULL CHECK (height_px > 0),
    size_bytes  BIGINT NOT NULL CHECK (size_bytes > 0),
    sha256      BYTEA  NOT NULL,
    created_by  BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- ایندکس covering برای محاسبه سریع سهمیه
CREATE INDEX ix_files_tenant_quota ON files (tenant_id) INCLUDE (size_bytes);

-- ---------------------------------------------------------------------
--  بخش ۵: آزمون و سوال
-- ---------------------------------------------------------------------
CREATE TABLE exams (
    id                      BIGSERIAL PRIMARY KEY,
    tenant_id               BIGINT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    unique_code             VARCHAR(8) NOT NULL,
    title                   TEXT NOT NULL,
    description             TEXT,
    duration_minutes        INT  NOT NULL CHECK (duration_minutes BETWEEN 1 AND 600),
    starts_at               TIMESTAMPTZ NOT NULL,
    ends_at                 TIMESTAMPTZ NOT NULL,
    negative_marking_ratio  NUMERIC(4,3) NOT NULL DEFAULT 0
                            CHECK (negative_marking_ratio >= 0 AND negative_marking_ratio <= 1),
    multi_choice_policy     TEXT NOT NULL DEFAULT 'all_or_nothing'
                            CHECK (multi_choice_policy IN ('all_or_nothing', 'partial')),
    -- رفع ایراد ۳۵: تنظیمات در JSONB می‌ماند ولی فیلدهای پرکاربرد ستون مستقل دارند
    settings                JSONB NOT NULL DEFAULT '{}'::jsonb,
    content_version         INT NOT NULL DEFAULT 1,
    join_password_hash      TEXT,                       -- argon2id، اختیاری
    status                  TEXT NOT NULL DEFAULT 'draft'
                            CHECK (status IN ('draft', 'published', 'closed')),
    published_at            TIMESTAMPTZ,
    created_by              BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at              TIMESTAMPTZ,
    CHECK (ends_at > starts_at),
    -- پیش‌نیاز FK ترکیبی attempts(exam_id, tenant_id) → ناسازگاری tenant ممکن نشود
    UNIQUE (id, tenant_id)
);
CREATE UNIQUE INDEX uq_exams_code ON exams (unique_code) WHERE deleted_at IS NULL;
CREATE INDEX ix_exams_tenant_status ON exams (tenant_id, status);

CREATE TABLE questions (
    id             BIGSERIAL PRIMARY KEY,
    exam_id        BIGINT NOT NULL REFERENCES exams(id) ON DELETE CASCADE,
    type           TEXT   NOT NULL
                   CHECK (type IN ('single_choice', 'multi_choice', 'descriptive')),
    body_html      TEXT   NOT NULL,
    body_html_clean TEXT  NOT NULL,               -- رفع ایراد ۳: خروجی bluemonday
    image_file_id  UUID   REFERENCES files(id) ON DELETE SET NULL,
    -- رفع ایراد ۵ و ۴: کلید پاسخ از محتوای عمومی جدا شد
    -- options   = [ {"id":"a","text":"...","image":null}, ... ]
    -- answer_key= { "a": {"correct": true, "weight": 1} }
    options        JSONB  NOT NULL DEFAULT '[]'::jsonb,
    answer_key     JSONB  NOT NULL DEFAULT '{}'::jsonb,
    score          NUMERIC(6,2) NOT NULL CHECK (score >= 0 AND score <= 100),
    negative_ratio NUMERIC(4,3)
                   CHECK (negative_ratio >= 0 AND negative_ratio <= 1),  -- override سطح سوال
    sort_order     INT    NOT NULL,
    locked_at      TIMESTAMPTZ,                    -- رفع ایراد ۷
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at     TIMESTAMPTZ,
    -- پیش‌نیاز FK ترکیبی attempt_answers(exam_id, question_id)
    UNIQUE (id, exam_id),
    CHECK (type <> 'single_choice' OR jsonb_array_length(options) >= 2)
);
CREATE INDEX ix_questions_exam_order ON questions (exam_id, sort_order);

-- ---------------------------------------------------------------------
--  بخش ۶: تلاش‌های شرکت‌کننده
-- ---------------------------------------------------------------------
CREATE TABLE attempts (
    id                         BIGSERIAL PRIMARY KEY,
    exam_id                    BIGINT NOT NULL REFERENCES exams(id)   ON DELETE CASCADE,
    tenant_id                  BIGINT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    participant_name           TEXT   NOT NULL,
    participant_identifier     TEXT   NOT NULL,
    -- رفع ایراد ۱۹: نرمال‌شده برای یکتایی، هش‌شده برای لاگ و گزارش
    participant_identifier_norm TEXT NOT NULL,
    participant_identifier_hash BYTEA NOT NULL,
    session_token_hash         BYTEA  NOT NULL,     -- فقط هش؛ مقدار خام در کوکی
    -- رفع ایراد ۵: ترتیب گزینه‌ها هم per-attempt ذخیره می‌شود
    question_order             JSONB  NOT NULL,     -- [12, 45, 7, ...]
    option_order               JSONB  NOT NULL DEFAULT '{}'::jsonb,
    --   { "12": ["c","a","b"], "45": ["a","b"], ... }
    content_version            INT    NOT NULL DEFAULT 1,
    one_attempt_only           BOOLEAN NOT NULL DEFAULT false,  -- کپی از exam.settings
    started_at                 TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at                 TIMESTAMPTZ NOT NULL,
    submitted_at               TIMESTAMPTZ,
    graded_at                  TIMESTAMPTZ,
    score                      NUMERIC(6,2),        -- رفع ایراد ۲۵
    tab_switch_count           INT NOT NULL DEFAULT 0,
    ip                         INET,
    user_agent                 TEXT,
    -- رفع ایراد ۶: چرخه وضعیت شش‌حالته
    status                     TEXT NOT NULL DEFAULT 'in_progress'
        CHECK (status IN ('in_progress', 'submitted', 'auto_graded',
                          'pending_manual', 'graded', 'voided')),
    created_at                 TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at                 TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at                 TIMESTAMPTZ,
    UNIQUE (id, exam_id),                          -- پیش‌نیاز FK ترکیبی پاسخ‌ها
    UNIQUE (tenant_id, id),                        -- پیش‌نیاز FK ترکیبی برای صحت tenant_id
    CHECK (expires_at > started_at),
    -- تضمین می‌کند tenant_id تلاش همیشه با tenant_id آزمون یکی باشد
    FOREIGN KEY (exam_id, tenant_id) REFERENCES exams (id, tenant_id) ON DELETE CASCADE
);
-- رفع ایراد ۱۹: «یک بار شرکت» یک تنظیم است، نه محدودیت جهانی
CREATE UNIQUE INDEX uq_attempts_single
    ON attempts (exam_id, participant_identifier_norm)
    WHERE one_attempt_only AND deleted_at IS NULL;

CREATE UNIQUE INDEX uq_attempts_token ON attempts (session_token_hash);
-- رفع ایراد ۱۷: این ایندکس، اسکن کامل Worker هر ۳۰ ثانیه را حذف می‌کند
CREATE INDEX ix_attempts_expiring ON attempts (expires_at)
    WHERE status = 'in_progress' AND deleted_at IS NULL;
CREATE INDEX ix_attempts_exam_status   ON attempts (exam_id, status);
CREATE INDEX ix_attempts_tenant_created ON attempts (tenant_id, created_at DESC);
CREATE INDEX ix_attempts_participant ON attempts (exam_id, participant_identifier_hash);

-- ---------------------------------------------------------------------
--  بخش ۷: پاسخ‌ها — پارتیشن‌بندی HASH بر exam_id  (رفع ایراد ۲۷)
-- ---------------------------------------------------------------------
CREATE TABLE attempt_answers (
    exam_id          BIGINT NOT NULL,
    attempt_id       BIGINT NOT NULL,
    tenant_id        BIGINT NOT NULL,
    question_id      BIGINT NOT NULL,
    selected_options JSONB  NOT NULL DEFAULT '[]'::jsonb,  -- همیشه مرتب و یکتا
    descriptive_text TEXT,
    client_seq       BIGINT NOT NULL DEFAULT 0,            -- رفع ایراد ۹ (idempotency)
    is_correct       BOOLEAN,
    earned_score     NUMERIC(6,2) NOT NULL DEFAULT 0,
    manual_score     NUMERIC(6,2) CHECK (manual_score >= 0),
    manual_comment   TEXT,
    graded_by        BIGINT REFERENCES users(id) ON DELETE SET NULL,
    graded_at        TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- کلید اصلی باید شامل کلید پارتیشن باشد → Upsert با سه ستون انجام می‌شود
    PRIMARY KEY (exam_id, attempt_id, question_id),
    -- رفع ایراد ۴: پاسخ هرگز روی سوالِ آزمون دیگر ثبت نمی‌شود
    FOREIGN KEY (question_id, exam_id) REFERENCES questions (id, exam_id) ON DELETE CASCADE,
    FOREIGN KEY (attempt_id, exam_id)  REFERENCES attempts  (id, exam_id) ON DELETE CASCADE,
    -- تضمین صحت ستون tenant_id که سیاست RLS بر آن استوار است
    FOREIGN KEY (tenant_id, attempt_id) REFERENCES attempts (tenant_id, id) ON DELETE CASCADE
) PARTITION BY HASH (exam_id);

DO $$
BEGIN
    FOR i IN 0..15 LOOP
        EXECUTE format(
            'CREATE TABLE attempt_answers_p%s PARTITION OF attempt_answers
             FOR VALUES WITH (MODULUS 16, REMAINDER %s);', i, i);
    END LOOP;
END $$;

-- ایندکس‌های محلی (روی هر پارتیشن ساخته می‌شوند)
CREATE INDEX ix_answers_attempt ON attempt_answers (attempt_id);

-- ---------------------------------------------------------------------
--  بخش ۸: رویدادهای append-only (جایگزین UPDATE روی ردیف داغ — رفع ایراد ۹)
-- ---------------------------------------------------------------------
CREATE TABLE attempt_events (
    id         BIGSERIAL PRIMARY KEY,
    tenant_id  BIGINT NOT NULL,
    exam_id    BIGINT NOT NULL,
    attempt_id BIGINT NOT NULL REFERENCES attempts(id) ON DELETE CASCADE,
    type       TEXT   NOT NULL
               CHECK (type IN ('tab_hidden', 'tab_visible', 'reconnect', 'fullscreen_exit', 'paste')),
    meta       JSONB  NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX ix_events_attempt ON attempt_events (attempt_id, created_at DESC);
CREATE INDEX ix_events_exam    ON attempt_events (exam_id, created_at DESC);

-- ---------------------------------------------------------------------
--  بخش ۹: نشست پنل (SCS)، حسابرسی  (رفع ایراد ۳۴)
-- ---------------------------------------------------------------------
CREATE TABLE sessions (
    token  TEXT PRIMARY KEY,
    data   BYTEA   NOT NULL,
    expiry TIMESTAMPTZ NOT NULL
);
CREATE INDEX ix_sessions_expiry ON sessions (expiry);

CREATE TABLE audit_log (
    id         BIGSERIAL PRIMARY KEY,
    actor_id   BIGINT REFERENCES users(id) ON DELETE SET NULL,
    actor_role TEXT,
    tenant_id  BIGINT,                            -- بدون FK: تاریخچه پس از حذف مشتری هم می‌ماند
    action     TEXT NOT NULL,                     -- plan.change, user.block, score.override, ...
    entity     TEXT NOT NULL,
    entity_id  BIGINT,
    before     JSONB,
    after      JSONB,
    ip         INET,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX ix_audit_tenant ON audit_log (tenant_id, created_at DESC);
CREATE INDEX ix_audit_actor  ON audit_log (actor_id, created_at DESC);

-- تنظیمات سراسری سامانه (همان مهاجرت ۰۰۰۷). اولین کلید: support_contact —
-- راه تماس پشتیبانی که در صفحه ورود کنار «رمز را فراموش کردم» نشان داده می‌شود.
CREATE TABLE key_value_settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by BIGINT REFERENCES users(id) ON DELETE SET NULL
);

-- ---------------------------------------------------------------------
--  بخش ۱۰: تریگرها
-- ---------------------------------------------------------------------
DO $$
DECLARE t TEXT;
BEGIN
    FOREACH t IN ARRAY ARRAY['users','tenants','plans','subscriptions','transactions',
                             'exams','questions','attempts','attempt_answers']
    LOOP
        EXECUTE format(
            'CREATE TRIGGER trg_%1$s_updated BEFORE UPDATE ON %1$s
             FOR EACH ROW EXECUTE FUNCTION set_updated_at();', t);
    END LOOP;
END $$;

-- رفع ایراد ۷: قفل محتوا پس از انتشار آزمون
CREATE OR REPLACE FUNCTION assert_exam_editable() RETURNS trigger AS $$
DECLARE st TEXT;
BEGIN
    SELECT status INTO st FROM exams WHERE id = COALESCE(NEW.exam_id, OLD.exam_id);
    IF st = 'published' THEN
        RAISE EXCEPTION 'EXAM_LOCKED: سوالات آزمون منتشرشده قابل ویرایش نیستند'
              USING ERRCODE = '23514';
    END IF;
    RETURN COALESCE(NEW, OLD);
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trg_questions_lock
    BEFORE UPDATE OF options, answer_key, score, type, negative_ratio ON questions
    FOR EACH ROW EXECUTE FUNCTION assert_exam_editable();

-- ---------------------------------------------------------------------
--  بخش ۱۱: Row Level Security  (رفع ایراد ۲)
-- ---------------------------------------------------------------------
-- جداولی که مستقیماً ستون tenant_id دارند
ALTER TABLE subscriptions   ENABLE ROW LEVEL SECURITY;
ALTER TABLE transactions    ENABLE ROW LEVEL SECURITY;
ALTER TABLE files           ENABLE ROW LEVEL SECURITY;
ALTER TABLE exams           ENABLE ROW LEVEL SECURITY;
ALTER TABLE questions       ENABLE ROW LEVEL SECURITY;
ALTER TABLE attempts        ENABLE ROW LEVEL SECURITY;
ALTER TABLE attempt_answers ENABLE ROW LEVEL SECURITY;
ALTER TABLE attempt_events  ENABLE ROW LEVEL SECURITY;

-- FORCE: حتی مالک جدول هم مشمول سیاست است (defense in depth)
ALTER TABLE subscriptions   FORCE ROW LEVEL SECURITY;
ALTER TABLE transactions    FORCE ROW LEVEL SECURITY;
ALTER TABLE files           FORCE ROW LEVEL SECURITY;
ALTER TABLE exams           FORCE ROW LEVEL SECURITY;
ALTER TABLE questions       FORCE ROW LEVEL SECURITY;
ALTER TABLE attempts        FORCE ROW LEVEL SECURITY;
ALTER TABLE attempt_answers FORCE ROW LEVEL SECURITY;
ALTER TABLE attempt_events  FORCE ROW LEVEL SECURITY;

-- سیاست ساده و قابل ایندکس برای جداول دامنه
DO $$
DECLARE t TEXT;
BEGIN
    FOREACH t IN ARRAY ARRAY['subscriptions','transactions','files',
                             'exams','attempts','attempt_answers','attempt_events']
    LOOP
        EXECUTE format($f$
            CREATE POLICY tenant_isolation ON %1$s
              USING      (tenant_id = current_tenant())
              WITH CHECK (tenant_id = current_tenant());
        $f$, t);
    END LOOP;
END $$;

-- questions ستون tenant_id ندارد → از طریق آزمون والد کنترل می‌شود
CREATE POLICY tenant_isolation ON questions
    USING      (EXISTS (SELECT 1 FROM exams e
                         WHERE e.id = questions.exam_id AND e.tenant_id = current_tenant()))
    WITH CHECK (EXISTS (SELECT 1 FROM exams e
                         WHERE e.id = questions.exam_id AND e.tenant_id = current_tenant()));

-- ---------------------------------------------------------------------
--  فهرست مستأجرهای کاربر و سوییچ مشتری
-- ---------------------------------------------------------------------
-- ظرافت مهم: کاربر باید بتواند مستأجرهایی که عضوشان است را ببیند (سوییچ مشتری)،
-- ولی هرگز نباید فهرست کل مشتریان را ببیند. برای پرهیز از بازگشت بی‌پایان
-- سیاست‌ها (infinite recursion)، عضویت با یک تابع SECURITY DEFINER سنجیده
-- می‌شود که مالک آن (exam_owner) مشمول FORCE RLS نیست.
CREATE OR REPLACE FUNCTION app_user_in_tenant(p_tenant_id bigint)
RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public AS $$
    SELECT EXISTS (
        SELECT 1 FROM tenant_members
         WHERE tenant_id = p_tenant_id AND user_id = current_user_id()
    );
$$;

CREATE OR REPLACE FUNCTION app_user_owns_tenant(p_tenant_id bigint)
RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public AS $$
    SELECT EXISTS (
        SELECT 1 FROM tenants
         WHERE id = p_tenant_id AND owner_user_id = current_user_id()
    );
$$;

ALTER TABLE tenants        ENABLE ROW LEVEL SECURITY;
ALTER TABLE tenant_members ENABLE ROW LEVEL SECURITY;
-- این دو جدول FORCE نمی‌شوند تا تابع بالا بتواند عضویت را بخواند
-- (بررسی مجوز فقط از طریق همین دو سیاست انجام می‌شود).

-- USING شامل «مالک/عضو بودن» است تا RETURNING در ثبت‌نام هم ردیف را ببینید
CREATE POLICY tenant_visible ON tenants
    USING      (id = current_tenant()
                OR owner_user_id = current_user_id()
                OR app_user_in_tenant(id));

-- ثبت‌نام: هر کاربر فقط می‌تواند مستأجری بسازد که خودش مالک آن است
CREATE POLICY tenant_signup ON tenants FOR INSERT
    WITH CHECK (owner_user_id = current_user_id());

CREATE POLICY membership_visible ON tenant_members
    USING      (tenant_id = current_tenant()
                OR user_id = current_user_id()
                OR app_user_in_tenant(tenant_id));

CREATE POLICY membership_write ON tenant_members
    WITH CHECK (tenant_id = current_tenant()
                OR (user_id = current_user_id() AND app_user_owns_tenant(tenant_id)));

-- ---------------------------------------------------------------------
--  بخش ۱۲: دسترسی‌ها
-- ---------------------------------------------------------------------
-- این بلوک را فقط پس از ساخت نقش‌ها (بخش ۰) اجرا کنید.
-- توجه: پارتیشن‌های ساخته‌شده در بخش ۷ پیش از این GRANT ساخته شده‌اند، پس مشمول
-- «ALL TABLES» هستند. اگر بعداً پارتیشن تازه‌ای اضافه شد، دسترسی را جداگانه بدهید.
GRANT USAGE ON SCHEMA public TO app_user, app_admin;
GRANT SELECT, INSERT, UPDATE, DELETE
    ON ALL TABLES IN SCHEMA public TO app_user;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO app_user;

-- app_admin برای پنل مدیر کل: عبور از RLS + ممنوعیت نوشتن در جداول دامنه
GRANT SELECT ON ALL TABLES IN SCHEMA public TO app_admin;

-- جدول تنظیمات سامانه (key_value_settings): صفحهٔ ورود «رمز را فراموش کردم»
-- بدون احراز کاربر آن را می‌خواند و پنل مدیر آن را می‌نویسد.
GRANT SELECT, INSERT, UPDATE ON key_value_settings TO app_user, app_admin;

-- ---------------------------------------------------------------------
--  یادداشت‌های پیاده‌سازی
-- ---------------------------------------------------------------------
-- ۱) هر تراکنش اپ باید با این دو دستور شروع شود (is_local=true → ریست در پایان تراکنش):
--      SELECT set_config('app.current_tenant', $1, true);
--      SELECT set_config('app.current_user',   $2, true);   -- فقط در مسیرهای پنل
--    در موتور آزمون، current_user تنظیم نمی‌شود و tenant از کش توکن شرکت‌کننده می‌آید.
--    اگر set_config انجام نشود، RLS هیچ ردیفی برنمی‌گرداند (fail-closed) — این خطا را
--    در لایه اپ به پیام ۵۰۰ با لاگ صریح «TENANT_CONTEXT_MISSING» تبدیل کنید.
-- ۲) Upsert پاسخ‌ها:
--      INSERT INTO attempt_answers (exam_id, attempt_id, tenant_id, question_id,
--                                  selected_options, client_seq, updated_at)
--      SELECT $1,$2,$3,$4,$5,$6, now()
--       WHERE EXISTS (SELECT 1 FROM attempts
--                      WHERE id=$2 AND status='in_progress'
--                        AND now() <= expires_at + interval '10 seconds')
--      ON CONFLICT (exam_id, attempt_id, question_id) DO UPDATE
--         SET selected_options = EXCLUDED.selected_options,
--             client_seq       = EXCLUDED.client_seq,
--             updated_at       = now()
--       WHERE attempt_answers.client_seq < EXCLUDED.client_seq;
--    اگر RowsAffected == 0 باشد یعنی یا زمان تمام شده یا client_seq کهنه بوده؛
--    این دو را از هم تفکیک کنید (پاسخ 409 برای کهنه، بستن آزمون برای انقضا).
-- ۳) اتوگریدر:
--      SELECT id FROM attempts
--       WHERE status='in_progress' AND expires_at < now()
--       ORDER BY expires_at
--       LIMIT 200
--       FOR UPDATE SKIP LOCKED;
-- ۴) سهمیه فضا:
--      SELECT COALESCE(SUM(size_bytes),0) FROM files WHERE tenant_id = $1;
-- ۵) دسترسی‌ها فقط از یک جا خوانده می‌شود (و در کد به یک struct تبدیل می‌شود):
--      SELECT * FROM v_tenant_effective_plan WHERE tenant_id = $1;
--    هیچ ماژولی مستقیم plan.max_* یا plan.can_* را نمی‌خواند؛ وگرنه پنج جای مختلف
--    پنج جواب متفاوت می‌دهد و «چرا مشتری رایگان ۴۰ نفر برد» پیش می‌آید.
-- ۶) لحظه شروع تریال = اولین انتشار آزمون، نه ثبت‌نام:
--      UPDATE tenants SET trial_ends_at = now() + (SELECT trial_days FROM plans WHERE code='trial'),
--                         trial_used_at = now()
--       WHERE id = $1 AND trial_used_at IS NULL;
--      INSERT INTO trial_grants (phone_hash, first_tenant_id) VALUES ($2, $1)
--      ON CONFLICT (phone_hash) DO NOTHING;   -- اگر درج نشد: تریال دوم نمی‌دهیم
-- ۷) تریال هرگز وسط آزمون قطع نمی‌شود: مسیرهای /exam/* هیچ‌گاه این view را نمی‌خوانند؛
--    سهمیه فقط در لحظه ورود شرکت‌کننده بررسی می‌شود.
