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
    email         TEXT        NOT NULL,
    mobile        TEXT,
    password_hash TEXT        NOT NULL,          -- argon2id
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
CREATE UNIQUE INDEX uq_users_mobile ON users (mobile)       WHERE deleted_at IS NULL AND mobile IS NOT NULL;

CREATE TABLE tenants (
    id             BIGSERIAL PRIMARY KEY,
    name           TEXT        NOT NULL,
    slug           TEXT        NOT NULL UNIQUE,
    owner_user_id  BIGINT      REFERENCES users(id) ON DELETE SET NULL,
    status         TEXT        NOT NULL DEFAULT 'active'
                               CHECK (status IN ('active', 'grace', 'read_only', 'suspended')),
    -- سهمیه‌ها از پلن کپی می‌شوند تا تغییر پلن، سهمیه مشتری فعلی را عوض نکند
    max_exams                   INT NOT NULL DEFAULT 0,
    max_participants_per_exam   INT NOT NULL DEFAULT 0,
    max_storage_mb              INT NOT NULL DEFAULT 0,
    max_sse_connections         INT NOT NULL DEFAULT 5,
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
CREATE TABLE plans (
    id                          SERIAL PRIMARY KEY,
    title                       TEXT    NOT NULL,
    price_toman                 BIGINT  NOT NULL CHECK (price_toman >= 0),
    duration_days               INT     NOT NULL CHECK (duration_days > 0),
    max_exams                   INT     NOT NULL DEFAULT 0,
    max_participants_per_exam   INT     NOT NULL DEFAULT 0,
    max_storage_mb              INT     NOT NULL DEFAULT 0,
    max_sse_connections         INT     NOT NULL DEFAULT 5,
    features                    JSONB   NOT NULL DEFAULT '{}'::jsonb,
    is_active                   BOOLEAN NOT NULL DEFAULT true,
    created_at                  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at                  TIMESTAMPTZ NOT NULL DEFAULT now()
);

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
