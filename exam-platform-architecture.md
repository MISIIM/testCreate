# سند معماری فنی سیستم آزمون‌ساز آنلاین (SaaS) — نسخه ۲ (اصلاح‌شده)

> این نسخه، بازنویسی اصلاح‌شده سند `test_artifact.md` است. هر ۳۵ ایراد بررسی فنی (`review-test_artifact.md`) در آن رفع شده و محل رفع هر مورد در جدول ۰ مشخص شده است. فایل DDL اجرایی متناظر: **`schema.sql`**.
>
> **نسخه ۲.۱** — مدل تجاری به **فریمیوم** تغییر کرد: رایگان همیشگی + تست رایگان ۱۴ روزه + اشتراکی. بخش ۱۱ کامل بازنویسی شد و `plans`/`tenants`/`trial_grants`/`v_tenant_effective_plan` در `schema.sql` به‌روز شدند.

---

## ۰. جدول تغییرات (Issue → Fix)

| # | ایراد نسخه ۱ | اصلاح در این نسخه | بخش |
| :--- | :--- | :--- | :--- |
| ۱ | جدول `tenants` وجود نداشت | `tenants` + `tenant_members` جدا شد؛ `users` فقط هویت است | ۵.۱ |
| ۲ | جداسازی داده فقط قرارداد کد بود | PostgreSQL **RLS** + دو نقش `app_user` / `app_admin` | ۵.۲ |
| ۳ | XSS ذخیره‌شده از `body_html` | Sanitize اجباری با bluemonday در زمان نوشتن | ۷.۱ |
| ۴ | ثبت پاسخ روی سوالِ آزمون دیگر | اعتبارسنجی از `question_order` + FK ترکیبی `(exam_id, question_id)` | ۶.۲ |
| ۵ | ترتیب گزینه‌ها ذخیره نمی‌شد | ستون `attempts.option_order` | ۵.۳ |
| ۶ | سوال تشریحی با اتوگریدر `graded` می‌شد | چرخه وضعیت شش‌حالته + صف تصحیح دستی | ۶.۵ |
| ۷ | ویرایش سوال در حین آزمون زنده | قفل محتوا پس از انتشار + `content_version` + بازسازی نسخه‌دار کش | ۵.۴ |
| ۸ | اندازه pool تعیین نشده بود | اعداد صریح pgxpool + نقش PgBouncer | ۶.۷ |
| ۹ | هزینه نوشتن‌ها محاسبه نشده بود | بودجه TPS، debounce، جدول append-only رویداد، کش توکن | ۶.۳ |
| ۱۰ | اجرا با `www-data` و مسیر آپلود مبهم | کاربر `examapp` + مسیر و سخت‌سازی فایل‌ها | ۹.۱ |
| ۱۱ | بکاپ بدون PITR (RPO=24h) | pgBackRest + آرشیو WAL + تمرین بازیابی | ۹.۳ |
| ۱۲ | نبود Observability | `log/slog` + `/metrics` + `/healthz` + pprof محافظت‌شده | ۱۰ |
| ۱۳ | SSE با `WriteTimeout` کشته می‌شد | `WriteTimeout: 0` + deadline هر نوشتن + heartbeat + Caddy `flush_interval -1` | ۶.۶ |
| ۱۴ | مجوز و سقف اتصال SSE نبود | احراز هویت tenant روی هر اتصال + سقف اشتراک | ۶.۶ |
| ۱۵ | SCS/دیتابیس برای شرکت‌کننده | کوکی HMAC بی‌حالت برای شرکت‌کننده، SCS فقط برای پنل‌ها | ۶.۴ |
| ۱۶ | نبود سقف حجم درخواست | `http.MaxBytesReader` | ۷.۲ |
| ۱۷ | ایندکس‌ها مبهم بودند | ایندکس‌های صریح، از جمله partial index برای Worker | ۵.۵ |
| ۱۸ | اتوگریدر بدون قفل صف | `FOR UPDATE SKIP LOCKED` | ۶.۵ |
| ۱۹ | «یک بار شرکت» مطلق بود | partial unique + نرمال‌سازی شناسه + هش PII | ۵.۳ |
| ۲۰ | CSRF مسیر آزمون | Origin + `SameSite=Strict`؛ `hx-headers` در پنل‌ها | ۷.۳ |
| ۲۱ | کد آزمون قابل شمارش | ورود سه‌عاملی «کد + شناسه + رمز» + RateLimit اختصاصی | ۶.۱ |
| ۲۲ | بازگشت درگاه قابل replay | Verify در تراکنش با `FOR UPDATE` + Cron تطبیق | ۱۱.۱ |
| ۲۳ | درگاه ایرانی اشتراک تکرارشونده ندارد | Cron یادآوری + دوره ارفاق + لینک تمدید | ۱۱.۲ |
| ۲۴ | سهمیه فضا اعمال نمی‌شد | جدول `files` + کنترل سهمیه در لحظه آپلود | ۱۱.۳ |
| ۲۵ | NUMERIC بدون دقت + قاعده نمره منفی | دقت صریح + قاعده نمره‌دهی و clamp صفر | ۵.۳ |
| ۲۶ | مقایسه آرایه گزینه‌ها | مرتب‌سازی نرمال‌شده سمت سرور | ۶.۲ |
| ۲۷ | `attempt_answers` بدون پارتیشن | پارتیشن HASH بر `exam_id` (۱۶ پارتیشن) | ۵.۶ |
| ۲۸ | Tailwind v4 با `tailwind.config.js` | پیکربندی CSS-first (`@theme`) | ۲ |
| ۲۹ | فونت از CDN | Self-host Vazirmatn (woff2، subset، `swap`) | ۱۲ |
| ۳۰ | تبدیل شمسی سمت کلاینت | تبدیل سمت سرور (SSR) + یادداشت آفست ثابت | ۱۲ |
| ۳۱ | نبود CI و دروازه کیفیت | pipeline تست، lint، `templ generate --check` | ۱۳ |
| ۳۲ | منابع سرور خوش‌بینانه | ۴GB + `GOMEMLIMIT` + سقف صریح کش | ۹.۱ |
| ۳۳ | استقرار با قطع چندثانیه‌ای | دو اسلات blue/green + health check در Caddy | ۹.۴ |
| ۳۴ | نبود `audit_log` | جدول حسابرسی اجباری برای اقدامات حساس | ۵.۷ |
| ۳۵ | نبود `updated_at`/`deleted_at` | حذف نرم + مهر زمانی روی همه جداول دامنه | ۵.۳ |

---

## ۱. نمای کلی و الگوی معماری

سیستم با الگوی **Modular Monolith** و یک **باینری واحد Go** ساخته می‌شود. فایل‌های استاتیک با `//go:embed` درون باینری بسته‌بندی می‌شوند و مرز ماژول‌ها در سطح پکیج `internal/` جداست.

```text
                        [ کاربران / اینترنت ]
                                 │
                                 ▼
                    ┌─────────────────────────┐
                    │   Caddy (Reverse Proxy) │  Auto TLS + zstd/gzip
                    │  health-check 2 اسلات   │  flush_interval -1 برای SSE
                    └────────────┬────────────┘
                                 │ HTTP/1.1 → 127.0.0.1:8080 | 8081
                                 ▼
┌──────────────────────────────────────────────────────────────────────────┐
│                    examapp (Go Binary, systemd, کاربر examapp)            │
│                                                                          │
│  ┌────────────┐ ┌────────────┐ ┌────────────┐ ┌───────────────────────┐  │
│  │ Marketing  │ │  Tenant    │ │ SuperAdmin │ │   Exam Engine + SSE   │  │
│  │ & Billing  │ │ Dashboard  │ │   Panel    │ │  (کش نسخه‌دار + Hub)  │  │
│  └─────┬──────┘ └─────┬──────┘ └─────┬──────┘ └───────────┬───────────┘  │
│        └──────────────┴──────────────┴────────────────────┘              │
│                              │                                           │
│            ┌─────────────────┼──────────────────┐                        │
│            ▼                 ▼                  ▼                        │
│   ┌─────────────────┐ ┌──────────────┐ ┌──────────────────┐             │
│   │ Exam Cache      │ │ Attempt Token│ │ Worker Pool      │             │
│   │ (RWMutex + نسخه)│ │ Cache (TTL)  │ │ (SKIP LOCKED)    │             │
│   │ سقف حافظه صریح  │ │              │ │ + Flush رویداد   │             │
│   └─────────────────┘ └──────────────┘ └──────────────────┘             │
└────────────────────────────────┬─────────────────────────────────────────┘
                                 │ pgxpool (app_user, NOBYPASSRLS)
                    ┌────────────▼────────────┐        ┌──────────────────┐
                    │  (PgBouncer اختیاری)    │        │ /metrics :9090   │
                    │  transaction mode       │        │ (فقط localhost)  │
                    └────────────┬────────────┘        └──────────────────┘
                                 ▼
                    ┌────────────────────────────┐
                    │       PostgreSQL 16+       │
                    │  RLS + پارتیشن‌بندی + WAL  │
                    └────────────────────────────┘
```

---

## ۲. استک فنی

| لایه | تکنولوژی | یادداشت اصلاحی |
| :--- | :--- | :--- |
| بک‌اند | Go 1.23+ | همان |
| روتر | `go-chi/chi` v5 | `httprate` برای RateLimit |
| دیتابیس | PostgreSQL 16+ | RLS، پارتیشن‌بندی declarative، `pg_stat_statements` |
| درایور/کوئری | `pgx/v5` + `sqlc` | `QueryExecModeExec` برای سازگاری با PgBouncer |
| قالب | `templ` | خروجی تایپ‌سیف؛ wrapper اجباری `safeHTML` |
| Anti-XSS | `microcosm-cc/bluemonday` | **جدید** — sanitize در زمان نوشتن |
| استایل | Tailwind CSS v4 | **اصلاح شد:** پیکربندی **CSS-first** (`@import "tailwindcss"` + `@theme` در `app.css`). فایل `tailwind.config.js` حذف شد؛ در v4 فقط با دستور `@config` قابل استفاده است. |
| فرانت | HTMX + Alpine.js | Debounce اجباری؛ `hx-headers` برای CSRF |
| نشست پنل | `alexedwards/scs` (Postgres) | فقط پنل‌ها؛ شرکت‌کننده از کوکی HMAC بی‌حالت استفاده می‌کند |
| هش رمز | `argon2id` (`x/crypto/argon2`) | جایگزین bcrypt؛ پارامترها: m=64MB, t=3, p=2 |
| لاگ/متریک | `log/slog` + `prometheus/client_golang` | **جدید** |
| Migration | `goose` + `embed.FS` | اجرا در boot با قفل advisory |
| وب‌سرور | Caddy 2 | health check دو اسلات |

---

## ۳. ساختار پوشه‌بندی

```text
exam-platform/
├── cmd/
│   └── server/main.go                # wiring، اجرای migration، شروع HTTP + Worker
├── internal/
│   ├── config/                       # env با اعتبارسنجی اجباری در boot (fail fast)
│   ├── database/
│   │   ├── migrations/               # goose (embed) — schema.sql مرجع این ریپو
│   │   ├── queries/                  # SQL خام برای sqlc
│   │   └── sqlc/                     # کد تولیدشده
│   ├── tenancy/                      # **جدید** — استخراج tenant_id، WithTenant، ردیابی
│   ├── sanitize/                     # **جدید** — allowlist HTML برای body_html
│   ├── jalali/                       # **جدید** — تبدیل تقویم سمت سرور
│   ├── middleware/                   # Auth، Tenant، CSRF، RateLimit، BodyLimit، Recover، RequestID
│   ├── observability/                # **جدید** — slog، متریک، healthz، pprof محافظت‌شده
│   ├── cache/                        # کش نسخه‌دار آزمون + کش توکن شرکت‌کننده
│   ├── worker/                       # اتوگریدر (SKIP LOCKED)، flush رویداد، cron ها
│   ├── sse/                          # هاب رویداد per-tenant با سقف اتصال
│   ├── modules/
│   │   ├── marketing/  billing/  auth/  tenant/  superadmin/  exam/
│   └── storage/                      # آپلود، WebP، سهمیه، path امن
├── web/
│   ├── static/                       # css/ (خروجی Tailwind)، fonts/ (self-host)
│   ├── templates/
│   └── assets.go                     # embed.FS
├── deploy/
│   ├── Caddyfile
│   ├── examapp-blue.service
│   ├── examapp-green.service
│   ├── pgbackrest.conf
│   └── deploy.sh                     # سوییچ blue/green
├── Makefile                          # build, test, lint, templ, ci
└── go.mod
```

---

## ۴. مسیریابی و Middlewareها

| بخش | مسیر | Middlewareها | تغییر نسبت به نسخه ۱ |
| :--- | :--- | :--- | :--- |
| معرفی و فروش | `/` | `RequestID`, `RateLimit(IP)` | `BodyLimit` اضافه شد |
| پنل مشتری | `/dashboard/*` | `RequireAuth`, `RequireTenant`, `ResolveLimits`, `CheckQuota`, `RequireEntitlement`, `CSRF`, `TenantTx` | `ResolveLimits` (منبع یگانه حقیقت دسترسی‌ها) و `RequireEntitlement` جدید |
| پنل مدیر کل | `/superadmin/*` | `RequireAuth`, `RequireSuperAdmin`, `CSRF` + pool `app_admin` (BYPASSRLS) | نقش دیتابیس تفکیک شد |
| موتور آزمون | `/exam/{code}/*` | `RateLimit(IP+code)`, `AttemptAuth` (HMAC), `OriginCheck`, `BodyLimit` | `AttemptAuth` جای `RequireAttemptToken`؛ CSRF مبتنی بر Origin |
| سلامت/متریک | `/healthz`, `/readyz`, `/metrics` | — | **جدید** — فقط روی localhost |

> **قاعده:** `tenant_id` هرگز از URL/فرم/بدنه خوانده نمی‌شود. منبع آن‌ها فقط این دو است: (۱) نشست کاربر پنل، (۲) کش توکن شرکت‌کننده در موتور آزمون. در هر دو حالت مقدار پیش از هر کوئری در `context` و سپس در متغیر تراکنش دیتابیس (`app.current_tenant`) قرار می‌گیرد.

---

## ۵. طراحی دیتابیس

مرجع کامل: **`schema.sql`**. همه زمان‌ها `TIMESTAMPTZ` (UTC).

### ۵.۱ جداسازی مشتری از کاربر (رفع ایراد ۱)

```text
users          (هویت ورود: پنل مشتری، مدیر کل)
tenants        (مشتری = موسسه؛ مرز داده و مرز بیلینگ)
tenant_members (user_id × tenant_id + role: owner | admin | operator | viewer)
```

* `tenant_id` در تمام جداول دامنه به `tenants.id` اشاره می‌کند، نه `users.id`.
* یک مشتری می‌تواند چند کاربر داشته باشد؛ یک کاربر می‌تواند عضو چند مشتری باشد (مثلاً مشاور چند موسسه).
* `subscriptions`, `transactions`, `exams`, `files`, `audit_log` همگی روی `tenant_id` بسته می‌شوند.
* نقش‌ها در پنل: `owner` (بیلینگ و حذف)، `admin` (همه‌چیز جز بیلینگ)، `operator` (ساخت آزمون)، `viewer` (فقط گزارش).

### ۵.۲ جداسازی داده در سطح دیتابیس (رفع ایراد ۲)

RLS روی `exams`, `questions`, `attempts`, `attempt_answers`, `attempt_events`, `files`, `subscriptions`, `transactions`, `tenant_members` فعال و **FORCE** می‌شود:

```sql
CREATE POLICY tenant_isolation ON exams
  USING      (tenant_id = current_setting('app.current_tenant', true)::bigint)
  WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::bigint);
```

* `current_setting(..., true)` اگر متغیر تنظیم نشده باشد `NULL` برمی‌گرداند → شرط `NULL` → **هیچ ردیفی دیده نمی‌شود**. یعنی حالت پیش‌فرض «بسته» است (fail-closed) و فراموشی تنظیم tenant به خطای واضح تبدیل می‌شود، نه نشت داده.
* دو نقش دیتابیس:
  * `app_user` — `NOBYPASSRLS`، مالک هیچ جدولی نیست، فقط DML. تمام درخواست‌های پنل مشتری و موتور آزمون.
  * `app_admin` — `BYPASSRLS`، فقط از طریق pool جداگانه و **فقط** در `/superadmin/*`.
* پیاده‌سازی Go (یک تراکنش = یک واحد کار):

```go
// actor: ۰ یعنی «بدون کاربر پنل» (موتور آزمون)
func (db *DB) WithTenant(ctx context.Context, tenantID, actorID int64,
    fn func(q *sqlc.Queries) error) error {
    return pgx.BeginFunc(ctx, db.pool, func(tx pgx.Tx) error {
        // set_config با is_local=true == SET LOCAL (در پایان تراکنش ریست می‌شود)
        if _, err := tx.Exec(ctx, `
            SELECT set_config('app.current_tenant', $1, true),
                   set_config('app.current_user',   $2, true)`,
            strconv.FormatInt(tenantID, 10),
            strconv.FormatInt(actorID, 10)); err != nil {
            return err
        }
        return fn(sqlc.New(tx))
    })
}
```

* هزینه: یک رفت‌وبرگشت اضافه در هر تراکنش. قابل حذف با `pgx.Batch` (ترکیب `set_config` با اولین کوئری). عملکرد RLS روی ستون ایندکس‌شده محسوس نیست.
* در موتور آزمون، `tenant_id` **پیش از** باز شدن تراکنش از کش توکن شرکت‌کننده خوانده می‌شود (بدون کوئری دیتابیس) و `actorID = 0` است.
* **دو استثنای آگاهانه در RLS** (چون هدف سیاست، جلوگیری از دیدن فهرست کل مشتریان است، نه بستن مسیر ثبت‌نام):
  * `tenants` و `tenant_members` سیاست اختصاصی دارند: کاربر فقط مستأجرهایی را می‌بیند که مالک یا عضو آن‌ها است (سوییچ مشتری در یک اکانت چندموسسه‌ای).
  * ثبت‌نام: `INSERT` روی `tenants` فقط با `owner_user_id = current_user()` مجاز است — یک کاربر نمی‌تواند مشتری به نام دیگری بسازد.
* `tenant_members` و `tenants` عمداً `FORCE ROW LEVEL SECURITY` ندارند تا تابع `SECURITY DEFINER` سنجش عضویت، دچار بازگشت بی‌پایان سیاست نشود. جداول دامنه (آزمون، پاسخ، مالی) همگی FORCE دارند.

### ۵.۳ تغییرات ساختاری در جداول دامنه (رفع ایرادهای ۵، ۱۹، ۲۵، ۳۵)

| جدول | تغییر |
| :--- | :--- |
| همه جداول دامنه | `created_at`, `updated_at` (تریگر `set_updated_at`)، `deleted_at TIMESTAMPTZ` برای حذف نرم |
| `questions` | جدا شدن کلید پاسخ: `options JSONB` (فقط `id/text/image`) و **`answer_key JSONB`** (نگاشت `id → is_correct/weight`). کلید هرگز در پاسخ HTTP شرکت‌کننده serialize نمی‌شود. + `locked_at` و `negative_ratio NUMERIC(4,3) NULL` (override سطح سوال) |
| `questions` | `UNIQUE (id, exam_id)` — پیش‌نیاز FK ترکیبی برای رفع ایراد ۴ |
| `exams` | `content_version INT DEFAULT 1`, `join_password_hash TEXT`, `starts_at < ends_at` و `duration_minutes > 0` به‌صورت `CHECK` |
| `attempts` | `option_order JSONB` (رفع ایراد ۵)، `ip INET`, `user_agent TEXT`, `expires_at > started_at CHECK` |
| `attempt_answers` | `tenant_id`, `exam_id`, `client_seq BIGINT`, ستون‌های تصحیح دستی: `manual_score NUMERIC(6,2)`, `manual_comment TEXT`, `graded_by BIGINT`, `graded_at` |
| `plans` | `negative_marking_ratio` حذف شد (سطح آزمون است)؛ `features JSONB` باقی ماند |
| `exams.negative_marking_ratio` | `NUMERIC(4,3)` با `CHECK BETWEEN 0 AND 1` |
| `scores` | همه نمرات `NUMERIC(6,2)`؛ محاسبه با گرد کردن نیم‌به‌بالا و **clamp نهایی در صفر** |

**قواعد نمره‌دهی (صریح، در سند و در کد):**

1. تک‌گزینه‌ای: صحیح → `+score`، غلط → `-negative_marking_ratio × score` (نسبت سوال در صورت وجود، وگرنه نسبت آزمون)، بی‌پاسخ → `0`.
2. چندگزینه‌ای، سیاست `all_or_nothing`: مجموعه انتخاب‌شده باید دقیقاً برابر کلید باشد؛ هر اختلاف → نمره منفی. سیاست `partial`: `max(0, (تعداد صحیح − تعداد غلط) / تعداد کلید) × score`.
3. تشریحی: نمره اولیه `0`، نمره در `manual_score` و نمره نهایی در `attempt_answers.earned_score` پس از تصحیح.
4. مقایسه مجموعه گزینه‌ها همیشه پس از **مرتب‌سازی و حذف تکراری** سمت سرور (رفع ایراد ۲۶) — `["b","a"]` و `["a","b"]` یکسان‌اند.

**قاعده «یک بار شرکت» (رفع ایراد ۱۹):**

```sql
CREATE UNIQUE INDEX uq_attempts_single ON attempts (exam_id, participant_identifier_norm)
  WHERE one_attempt_only AND deleted_at IS NULL;
```

* `one_attempt_only` ستونی روی `attempts` است که از `exam.settings` در زمان درج کپی می‌شود (چون شرط partial index باید ستون جدول باشد، نه عبارت JSONB).
* `participant_identifier_norm`: ارقام فارسی/عربی به لاتین، حذف `-`/فاصله، `trim`. مقدار اصلی در `participant_identifier` و هش SHA-256 آن در `participant_identifier_hash` برای جست‌وجو و گزارش بدون افشای PII در لاگ‌ها.

### ۵.۴ قفل محتوا پس از انتشار (رفع ایراد ۷)

* با `status = published`، تغییر `questions.options`, `answer_key`, `score` و `exams` ممنوع می‌شود (تریگر `assert_exam_editable` → خطای `EXAM_LOCKED`).
* برای اصلاح اضطراری: `exams.content_version` افزایش می‌یابد، کش همان آزمون بی‌درنگ بازسازی می‌شود، و به شرکت‌کنندگان در حال آزمون پیام «نسخه آزمون به‌روزرسانی شد، صفحه بازخوانی می‌شود» از طریق SSE ارسال می‌شود.
* `attempts.content_version` در زمان شروع ثبت می‌شود تا نمره هر شرکت‌کننده با نسخه‌ای که دیده است تصحیح شود.

### ۵.۵ ایندکس‌های صریح (رفع ایراد ۱۷)

```sql
CREATE INDEX ix_attempts_expiring ON attempts (expires_at)
  WHERE status = 'in_progress' AND deleted_at IS NULL;          -- Worker
CREATE INDEX ix_attempts_exam_status ON attempts (exam_id, status);
CREATE INDEX ix_attempts_tenant ON attempts (tenant_id, created_at DESC);
CREATE INDEX ix_questions_exam_order ON questions (exam_id, sort_order);
CREATE INDEX ix_tx_tenant_created ON transactions (tenant_id, created_at DESC);
CREATE INDEX ix_files_tenant ON files (tenant_id) INCLUDE (size_bytes);
CREATE UNIQUE INDEX uq_tx_authority ON transactions (gateway, authority);
CREATE INDEX ix_exams_tenant_status ON exams (tenant_id, status);
CREATE INDEX ix_events_attempt ON attempt_events (attempt_id, created_at DESC);
```

### ۵.۶ پارتیشن‌بندی (رفع ایراد ۲۷)

```sql
CREATE TABLE attempt_answers (...) PARTITION BY HASH (exam_id);
DO $$ BEGIN FOR i IN 0..15 LOOP
  EXECUTE format('CREATE TABLE attempt_answers_p%s PARTITION OF attempt_answers
                  FOR VALUES WITH (MODULUS 16, REMAINDER %s);', i, i);
END LOOP; END $$;
```

* ۱۰٬۰۰۰ شرکت‌کننده × ۱۰۰ سوال = ۱ میلیون ردیف در یک آزمون. پارتیشن‌بندی HASH ایندکس‌ها را کوچک، vacuum را قابل‌مدیریت و حذف آزمون را سریع (`DROP PARTITION`) می‌کند.
* **نکته:** کلید اصلی باید شامل کلید پارتیشن باشد → `PRIMARY KEY (exam_id, attempt_id, question_id)` و Upsert باید `ON CONFLICT (exam_id, attempt_id, question_id)` بنویسد (نه دو ستون).
* آرشیو: آزمون‌های قدیمی‌تر از ۱۸ ماه به اسکیمای `archive` منتقل می‌شوند (فرایند ماهانه).

### ۵.۷ جدول حسابرسی (رفع ایراد ۳۴)

`audit_log (id, actor_id, actor_role, tenant_id, action, entity, entity_id, before JSONB, after JSONB, ip, created_at)` — الزامی برای: تغییر پلن، مسدودسازی، حذف، تغییر دستی نمره، بازسازی کلید پاسخ، دسترسی مدیر کل به داده یک مشتری (این مورد لاگ می‌شود و «دسترسی پشتیبانی» نام می‌گیرد).

---

## ۶. موتور آزمون

### ۶.۱ ورود به آزمون (رفع ایراد ۲۱)

ورود سه‌عاملی، بدون افشای وجود آزمون:

1. `RateLimit` ترکیبی IP + `unique_code` (مثلاً ۱۰ درخواست در دقیقه به ازای هر IP، ۶۰ در دقیقه به ازای هر کد).
2. اعتبارسنجی: کد آزمون → `published` است؟ زمان در بازه است؟ رمز (`argon2id` روی `join_password_hash`) درست است؟
3. سپس **یک** تراکنش: `INSERT ... ON CONFLICT (exam_id, participant_identifier_norm) DO NOTHING` روی partial unique؛ اگر درج نشد → یا آزمون اجازه چندبار شرکت می‌دهد (resume) یا خطای عمومی «امکان شرکت وجود ندارد» (بدون افشای دلیل دقیق).
4. خروجی: `session_token` تصادفی ۲۵۶ بیتی (فقط هش آن در DB، مقدار خام فقط در کوکی).

پاسخ خطا در همه حالت‌ها یکسان و با تاخیر ثابت (`150ms`) است تا شمارش کدها ممکن نشود.

### ۶.۲ ثبت پاسخ (رفع ایرادهای ۴، ۹، ۲۶)

**ترتیب اجباری اعتبارسنجی:**

```text
۱. توکن شرکت‌کننده از کوکی HMAC        → کش توکن (بدون کوئری)
۲. question_id عضو attempt.question_order باشد → در غیر این صورت 400 + لاگ امنیتی
۳. گزینه‌های ارسالی، زیرمجموعه گزینه‌های آن سوال و از option_order باشند
۴. یکتاسازی + مرتب‌سازی selected_options
۵. Upsert اتمی با بررسی زمان و ترتیب در همان دستور
```

```sql
INSERT INTO attempt_answers
    (exam_id, attempt_id, tenant_id, question_id, selected_options, client_seq, updated_at)
SELECT $1, $2, $3, $4, $5, $6, now()
WHERE EXISTS (
    SELECT 1 FROM attempts
     WHERE id = $2
       AND status = 'in_progress'
       AND now() <= expires_at + interval '10 seconds'   -- منبع حقیقت زمان: ساعت دیتابیس
)
ON CONFLICT (exam_id, attempt_id, question_id) DO UPDATE
   SET selected_options = EXCLUDED.selected_options,
       client_seq       = EXCLUDED.client_seq,
       updated_at       = now()
 WHERE attempt_answers.client_seq < EXCLUDED.client_seq;  -- بازپخش کهنه، پاسخ تازه را خراب نکند
```

* Timeout (بی‌پاسخ) با `selected_options = '[]'` ثبت نمی‌شود؛ «نبودِ ردیف» یعنی بی‌پاسخ، و نمره صفر می‌گیرد.
* زمان از **ساعت دیتابیس** خوانده می‌شود، نه `time.Now()` باینری؛ اختلاف ساعت بین نمونه‌ها یا drift VM بی‌اثر می‌شود.
* FK ترکیبی `attempt_answers (exam_id, question_id) → questions (id, exam_id)` تضمین می‌کند حتی در صورت دور زدن لایه اپلیکیشن، پاسخ روی سوال آزمون دیگر ثبت نشود.

### ۶.۳ بودجه نوشتن و مقیاس (رفع ایراد ۹)

عدد هدف اعلام‌شده در نسخه ۱ («چند هزار نفر هم‌زمان») بدون محاسبه بود. عددگذاری:

| متغیر | مقدار فرضی |
| :--- | :--- |
| شرکت‌کننده هم‌زمان | ۵٬۰۰۰ |
| میانگین فاصله پاسخ‌دهی | ۸ ثانیه |
| بار نوشتن پاسخ | ≈ ۶۲۵ Upsert/ثانیه |
| رویدادهای تب (بدترین حالت) | ≈ ۲۰۰ درج/ثانیه (append-only) |
| خواندن سوال | ≈ ۰ (کش) |
| خواندن اعتبار توکن | ≈ ۰ (کش TTL ۳۰ ثانیه) |

اقدامات لازم برای تحمل این بار:

1. **Debounce سمت کلاینت:** `hx-trigger="change delay:400ms"` — بدون آن، کلیک‌های پرشتاب چند برابر بار تولید می‌کنند.
2. **`client_seq` یکنوا** در مرورگر → نوشتن‌های تکراری/کهنه بی‌اثر می‌شوند (idempotency واقعی).
3. **جدول `attempt_events` به‌جای `UPDATE` روی ردیف داغ:** `tab_switch_count` دیگر با `UPDATE` روی `attempts` افزایش نمی‌یابد (که row-lock و WAL ایجاد می‌کند)؛ یک درج سبک در `attempt_events` انجام می‌شود و Worker هر ۱۵ ثانیه جمع تجمعی را در `attempts.tab_switch_count` می‌نویسد (یک `UPDATE` به ازای هر تلاش، نه هر رویداد).
4. **کش توکن شرکت‌کننده:** `map[tokenHash]attemptCtx` با `sync.RWMutex` و TTL؛ نامعتبرسازی در submit/بستن آزمون. هر پاسخ دیگر حتی یک `SELECT` هم نمی‌زند.
5. **`ON CONFLICT` با ایندکس پارتیشن‌شده** → درج در یک پارتیشن، بدون contention بین آزمون‌های مختلف.
6. **Sizing pool:** `MaxConns = 12`, `MinConns = 4`, `MaxConnLifetime = 30m`, `HealthCheckPeriod = 30s` برای ۲ vCPU. با PgBouncer (transaction mode) `MaxConns = 4` کافی است.
7. **سنجش قبل از انتشار:** `k6` با سناریوی ۵٬۰۰۰ کاربر مجازی و `pgbench` برای مسیر نوشتن؛ خروجی در سند پذیرش (acceptance) ثبت شود.
8. **Circus/صف:** اگر یک آزمون بزرگ (بیش از ۲۰٬۰۰۰ نفر) مورد انتظار است، `settings.write_mode = buffered` فعال می‌شود: پاسخ‌ها در یک صف درون‌حافظه‌ای بافر و هر ۵۰۰ms با `pgx.CopyFrom`/batch نوشته می‌شوند (ریسک: از دست رفتن حداکثر ۵۰۰ms داده در کرش — قابل قبول چون Auto-Save است، نه ثبت نهایی).

### ۶.۴ احراز هویت شرکت‌کننده (رفع ایراد ۱۵)

```text
Cookie: ex_attempt=<attempt_id>.<exp>.<hmac_sha256(attempt_id|exp, SERVER_SECRET)>
       HttpOnly; Secure; SameSite=Strict; Path=/exam/<code>; Max-Age=چند ساعت
```

* بی‌حالت: صفر کوئری برای اعتبارسنجی امضا، صفر اتصال به SCS/دیتابیس.
* `SERVER_SECRET` از env و چرخش‌پذیر (پذیرش دو کلید هم‌زمان در بازه چرخش).
* SCS + Postgres فقط برای پنل‌ها؛ با `IdleTimeout` و پاک‌سازی دوره‌ای جدول `sessions`.
* ورود مجدد از دستگاه دوم طبق `settings.session_policy`: `invalidate_previous` | `block_second` | `allow_multi`. (در نسخه ۱ این سیاست سخت‌کد شده بود؛ در دبیرستان‌ها «resume مجاز» پرکاربرد است.)

### ۶.۵ چرخه تصحیح (رفع ایرادهای ۶، ۱۸)

```text
in_progress ──(submit یا انقضا)──► submitted
submitted ──(اتوگریدر: تستی‌ها)──► auto_graded
auto_graded ──(دارای تشریحی؟)──► pending_manual ──(تصحیح کامل)──► graded
auto_graded ──(بدون تشریحی)──► graded
graded ──(بازگشایی توسط مشتری با دلیل)──► auto_graded   [در audit_log ثبت می‌شود]
```

* اتوگریدر هر ۳۰ ثانیه با `SELECT ... FOR UPDATE SKIP LOCKED` (آماده برای چند نمونه)، حداکثر ۲۰۰ رکورد در هر دسته، `expires_at` از ایندکس partial استفاده می‌کند.
* `show_result_immediately` فقط برای وضعیت `graded` معنا دارد؛ در حضور تشریحی، کارنامه مقدماتی با برچسب صریح «نمره تستی — قطعی نیست» نمایش داده می‌شود (یا طبق تنظیم آزمون پنهان می‌ماند).
* بازمحاسبه کامل نمره برای هر تلاش **از روی پاسخ‌ها** انجام می‌شود (نه جمع افزایشی) تا اصلاح دستی و تغییر کلید پاسخ، نمره را ناسازگار نکند.

### ۶.۶ SSE (رفع ایرادهای ۱۳، ۱۴)

```go
srv := &http.Server{
    Addr:              ":8080",
    Handler:           router,
    ReadHeaderTimeout: 5 * time.Second,
    IdleTimeout:       120 * time.Second,
    WriteTimeout:      0, // حیاتی: WriteTimeout غیرصفر اتصال SSE را می‌کشد
}
```

* در هر نوشتن: `http.NewResponseController(w).SetWriteDeadline(now.Add(20s))` — با `WriteTimeout: 0` این تنها محافظ کلاینت کند است.
* Heartbeat هر ۱۵ ثانیه: `: ping\n\n`.
* هدرها: `Content-Type: text/event-stream`, `Cache-Control: no-store`, `X-Accel-Buffering: no`, `Connection: keep-alive`.
* بازپخش: `id:` در هر رویداد + احترام به `Last-Event-ID` (بافر حلقه‌ای ۱۰۰۰ رویدادی برای هر آزمون).
* **مجوز:** اتصال `/dashboard/exams/{id}/live` ابتدا `tenant_id` نشست را با `exams.tenant_id` بررسی می‌کند و فقط به کانال همان آزمون/مشتری مشترک می‌شود. `/superadmin/monitor` فقط شمارنده‌های تجمیعی (بدون PII) می‌گیرد.
* **سقف:** حداکثر `min(پلن, ۲۰)` اتصال هم‌زمان برای هر مشتری و سقف کلی سرور؛ اتصال مازاد با `429` و پیام «از صفحه گزارش‌ها استفاده کنید» بسته می‌شود (وگرنه یک مشتری FD کل سرور را می‌گیرد).

```caddyfile
@sse path /dashboard/exams/*/live /superadmin/monitor/*
reverse_proxy @sse 127.0.0.1:8080 {
    flush_interval -1
}
reverse_proxy 127.0.0.1:8080 {
    flush_interval 5s
}
```

### ۶.۷ کش نسخه‌دار و سقف حافظه (رفع ایرادهای ۷، ۳۲)

* ساختار: `map[examID]*ExamSnapshot{version, public Questions, key Answers}` با `RWMutex` و `atomic.Value` برای نسخه.
* **دو DTO جدا** با تایپ‌های متفاوت Go (نه `map[string]any`): `PublicQuestion` هیچ فیلدی از کلید پاسخ ندارد. نشت کلید در سطح کامپایلر ناممکن می‌شود.
* هنگام publish، نسخه شرکت‌کننده یک‌بار و برای همیشه ساخته می‌شود؛ مسیر رندر فقط آن را کپی می‌کند.
* **سقف:** حداکثر ۵۰ آزمون فعال یا ۵۰MB رم (هرکدام اول رسید)؛ آزمون‌های خارج از سقف با LRU از کش خارج و با هشدار متریک گزارش می‌شوند. بدون این سقف، ۵۰۰ آزمون فعال = OOM روی ۴GB.
* `GOMEMLIMIT=3GiB` در systemd.
* در آینده چند‌نمونه‌ای: اینترفیس `SnapshotStore` (پیاده‌سازی فعلی: حافظه؛ آینده: Redis/Postgres NOTIFY با کلید نسخه).

---

## ۷. امنیت

### ۷.۱ XSS و پاک‌سازی محتوا (رفع ایراد ۳)

* `body_html` و توضیحات از مشتری می‌آیند و باید **با فرمت** نمایش داده شوند → مسیر `templ.Raw` اجتناب‌ناپذیر است. پس محافظت باید در **زمان نوشتن** باشد:

```go
var policy = bluemonday.NewPolicy().
    AllowStandardURLs().
    AllowElements("p", "br", "strong", "em", "u", "sub", "sup",
                  "ul", "ol", "li", "blockquote", "code", "pre",
                  "table", "thead", "tbody", "tr", "th", "td", "img", "span").
    AllowAttrs("src", "alt", "width", "height").OnElements("img").
    AllowAttrs("class").Matching(regexp.MustCompile(`^[a-z0-9 \-]{1,80}$`)).Globally().
    AllowURLSchemes("https").OnElements("img")
// نتیجه در body_html_clean ذخیره می‌شود؛ نسخه خام فقط برای ویرایش در پنل
```

* تمام `templ.Raw` در پروژه فقط از تابع `sanitize.Must(c)` عبور می‌کند؛ یک تست CI اطمینان می‌دهد هیچ `templ.Raw(` دیگری در کد نیست (grep به‌عنوان دروازه).
* CSP سخت‌گیرانه در Caddy: `default-src 'self'; img-src 'self' data:; script-src 'self'; style-src 'self'; frame-ancestors 'none'` (بدون `unsafe-inline`). Alpine با CSP سازگار استفاده می‌شود (`Alpine CSP build`).
* تصاویر سوال از مسیر `/media/{tenant}/{fileId}.webp` سرو می‌شوند؛ شناسه عددی + بررسی `tenant_id`، بدون هرگونه مسیر قابل ساخت توسط کاربر (رفع path traversal).

### ۷.۲ سقف درخواست و آپلود (رفع ایراد ۱۶)

* `http.MaxBytesReader`: ۱MB برای فرم‌های معمول، ۱۰MB برای آپلود تصویر، ۲۵۶KB برای `POST /answer`.
* آپلود: ابتدا `image.DecodeConfig` (فقط هدر، بدون رمزگشایی کامل) برای بررسی ابعاد و جلوگیری از بمب فشردگی؛ سپس Magic Bytes، سپس تغییر اندازه (حداکثر عرض ۱۲۰۰px) و تبدیل به WebP با کیفیت ۸۲.
* نام فایل هرگز از کاربر گرفته نمی‌شود؛ `files.id` (UUID) مبنای مسیر است.

### ۷.۳ CSRF (رفع ایراد ۲۰)

| مسیر | محافظت |
| :--- | :--- |
| پنل‌ها (POST) | توکن مضاعف در کوکی + هدر/فیلد؛ HTMX با `hx-headers='{"X-CSRF-Token": "..."}'` و پذیرش توکن از هدر در Middleware |
| موتور آزمون (POST) | کوکی شرکت‌کننده `SameSite=Strict` + بررسی `Origin`/`Sec-Fetch-Site: same-origin` + الزام هدر `X-Requested-With` برای `POST /answer` |
| درگاه پرداخت (callback) | بدون CSRF؛ اعتبارسنجی با امضا/Verify درگاه + `FOR UPDATE` |

### ۷.۴ سایر

* RateLimit: `httprate` با کلید ترکیبی در سه سطح (IP، tenant، کد آزمون) + سقف سراسری ورود به آزمون.
* هش رمزها با `argon2id`؛ سیاست رمز و قفل موقت پس از ۵ تلاش ناموفق.
* `unique_code` آزمون ۸ کاراکتر از الفبای بدون ابهام (`23456789ABCDEFGHJKLMNPQRSTUVWXYZ`).
* لاگ‌ها بدون PII: کد ملی/شناسه فقط به‌صورت هش ۸ کاراکتری.

---

## ۸. غیرفعال‌سازی/بستن آزمون و کارهای دوره‌ای

| کار | بازه | جزئیات |
| :--- | :--- | :--- |
| اتوگریدر | ۳۰ ثانیه | `SKIP LOCKED`، دسته ۲۰۰ |
| Flush رویداد تب | ۱۵ ثانیه | جمع `attempt_events` → `attempts.tab_switch_count` |
| بستن آزمون منقضی | ۱ دقیقه | `published` → `closed`؛ snapshot از کش آزاد |
| تطبیق پرداخت | ۱۵ دقیقه | بررسی تراکنش‌های `pending` قدیمی‌تر از ۳۰ دقیقه با درگاه |
| یادآوری تمدید | روزانه | انقضای اشتراک در ۳ روز آینده → SMS/ایمیل + لینک تمدید |
| پاک‌سازی نشست‌ها | روزانه | حذف `sessions` منقضی |
| آرشیو | ماهانه | انتقال تلاش‌های قدیمی‌تر از ۱۸ ماه به `archive` |
| بکاپ | پیوسته | آرشیو WAL |

همه Workerها با `context` قابل توقف، با متریک «تاخیر صف» و قفل advisory در دیتابیس (اجرای تک‌نمونه‌ای در حالت چند نمونه).

---

## ۹. استقرار روی VPS

### ۹.۱ منابع و اجرا (رفع ایرادهای ۱۰، ۳۲)

* Ubuntu 24.04 LTS، **۴ vCPU / ۸GB RAM / ۸۰GB NVMe** به‌عنوان نقطه شروع (نسخه ۱ با ۲GB برای SSE پایدار + ۶۲۵ نوشتن/ثانیه + کش آزمون‌ها تنگ بود). جدول دقیق ظرفیت در بخش ۱۴.
* کاربر اختصاصی: `examapp` (نه `www-data`؛ دامنه حمله nginx و اپ مشترک نشود).
* مسیرها: باینری `/opt/examapp/examapp`، آپلودها `/var/lib/examapp/media` (مالک `examapp`، مود `0750`، `noexec`)، تنظیمات `/etc/examapp/env` (مود `0640`).

```ini
[Unit]
Description=Exam Platform (blue)
After=network-online.target postgresql.service
Wants=network-online.target

[Service]
Type=exec
User=examapp
Group=examapp
EnvironmentFile=/etc/examapp/env
Environment=GOMEMLIMIT=3GiB
ExecStart=/opt/examapp/examapp -addr 127.0.0.1:8080
Restart=always
RestartSec=1
# سخت‌سازی
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
PrivateDevices=true
ProtectKernelTunables=true
ProtectControlGroups=true
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
ReadWritePaths=/var/lib/examapp
LimitNOFILE=65535
TimeoutStopSec=20
```

* `Graceful shutdown`: با `SIGTERM` سرور درخواست جدید نمی‌پذیرد، اتصال‌های SSE با رویداد `shutdown` بسته می‌شوند، و تا ۱۵ ثانیه منتظر اتمام نوشتن‌ها می‌ماند. (`TimeoutStopSec=20` هم‌راستا با آن.)
* `sysctl`: `net.core.somaxconn=4096`, `net.ipv4.tcp_max_syn_backlog=4096`, `fs.file-max` بالا.
* `ufw`: فقط ۲۲/۸۰/۴۴۳. پورت ۵۴۳۲ و ۸۰۸۰ و ۹۰۹۰ روی `127.0.0.1`.

### ۹.۲ Postgres

* `max_connections=100`، `shared_buffers=1GB`، `effective_cache_size=2.5GB`، `work_mem=8MB`، `maintenance_work_mem=256MB`، `wal_compression=on`، `checkpoint_timeout=15min`، `random_page_cost=1.1` (NVMe).
* `pg_stat_statements` فعال + گزارش کوئری‌های بالای ۱۰۰ms.
* نقش‌ها: `app_user` (NOBYPASSRLS) و `app_admin` (BYPASSRLS) — مالکیت جداول با نقش `exam_owner` که اپ به آن دسترسی ندارد.

### ۹.۳ بکاپ با PITR (رفع ایراد ۱۱)

* `pgBackRest` (یا WAL-G): full هفتگی + differential روزانه + **آرشیو پیوسته WAL** → RPO ≈ ۵ دقیقه، RTO ≈ ۳۰ دقیقه.
* مقصد: باکت S3 خارج از سرور، رمزنگاری `repo-cipher-type=aes-256-cbc`، retention ۳۰ روز.
* **تمرین بازیابی مستند:** ماهانه یک بازیابی واقعی روی سرور تست و ثبت زمان (بکاپ تست‌نشده بکاپ نیست).
* آپلودهای `/var/lib/examapp/media` هم با `restic` به همان باکت (نسخه‌بندی روزانه).

### ۹.۴ استقرار بدون قطعی (رفع ایراد ۳۳)

دو سرویس `examapp-blue` (۸۰۸۰) و `examapp-green` (۸۰۸۱) با یک Caddy که health check دارد:

```caddyfile
exam.example.com {
    encode zstd gzip

    @sse path /dashboard/exams/*/live /superadmin/monitor/*
    reverse_proxy @sse 127.0.0.1:8080 127.0.0.1:8081 {
        lb_policy first
        health_uri /healthz
        health_interval 5s
        health_timeout 2s
        fail_duration 15s
        flush_interval -1
    }

    reverse_proxy 127.0.0.1:8080 127.0.0.1:8081 {
        lb_policy first
        health_uri /healthz
        health_interval 5s
        health_timeout 2s
        fail_duration 15s
    }

    header {
        Strict-Transport-Security "max-age=31536000; includeSubDomains"
        X-Content-Type-Options nosniff
        Referrer-Policy strict-origin-when-cross-origin
        Content-Security-Policy "default-src 'self'; img-src 'self' data:; script-src 'self'; style-src 'self'; connect-src 'self'; frame-ancestors 'none'"
    }
}
```

`deploy.sh`: بیلد → اجرای migration (سازگار با نسخه قبل: فقط additive) → start اسلات بیکار → `/readyz` سبز شد → stop اسلات قدیم. در حین آزمون زنده، استقرار با `--freeze` قفل می‌شود.

---

## ۱۰. Observability (رفع ایراد ۱۲)

* **لاگ:** `log/slog` با `JSONHandler`؛ فیلدهای `request_id`, `tenant_id`, `user_id`, `route`, `status`, `dur_ms`, `bytes`. بدون PII. برای هر درخواست یک `RequestID` (chi middleware) و `X-Request-Id` برگشتی.
* **متریک** (`/metrics` روی 127.0.0.1:9090): `http_requests_total{route,status}`, `http_request_duration_seconds`, `exam_active_attempts{exam}`, `exam_cache_size`, `attempt_upsert_total`, `sse_connections{tenant}`, `worker_queue_lag_seconds`, `db_pool_acquire_wait_seconds`.
* **سلامت:** `/healthz` (liveness، بدون دیتابیس — برای health check کدی) و `/readyz` (DB ping + کش آزمون‌ها بارگذاری‌شده + Worker زنده).
* **پروفایل:** `net/http/pprof` زیر `/debug/pprof` با Basic Auth و فقط روی localhost.
* **هشدارها (Alert):** نرخ خطای ۵xx > ۱٪، `p95` مسیر `/answer` > ۲۰۰ms، صف اتوگریدر > ۵ دقیقه، اتصال pool اشباع > ۸۰٪، فضای دیسک > ۸۰٪، شکست بکاپ.
* صفحه «آمار سرور» پنل مدیر کل از همین متریک‌ها + `/proc` خوانده می‌شود (بدون افزونه جانبی اجباری).

---

## ۱۱. پلن، تست رایگان و بیلینگ (مدل فریمیوم)

مدل تجاری: **رایگان همیشگی + تست رایگان ۱۴ روزه + اشتراکی**. سه لایه، نه بیشتر.

### ۱۱.۱ جدول پلن‌ها و دروازه‌ها

| قابلیت | رایگان (همیشگی) | آزمایشی (۱۴ روز) | اشتراکی |
| :--- | :--- | :--- | :--- |
| حداکثر آزمون فعال هم‌زمان | ۱ | ۱۰ | بر اساس پلن |
| حداکثر شرکت‌کننده در یک آزمون | ۳۰ | ۵۰۰ | بر اساس پلن |
| فضای ذخیره‌سازی | ۵۰MB | ۱GB | بر اساس پلن |
| بانک سوال | ✅ | ✅ | ✅ |
| ایمپورت سوال از اکسل | ✅ | ✅ | ✅ |
| ذخیره خودکار + ادامه از همان‌جا | ✅ | ✅ | ✅ |
| کارنامه فوری شرکت‌کننده | ✅ | ✅ | ✅ |
| خروجی اکسل نتایج | ❌ | ✅ | ✅ |
| گزارش تحلیلی (ضریب دشواری، رتبه‌بندی) | ❌ | ✅ | ✅ |
| مانیتورینگ زنده (SSE) | ❌ | ✅ | ✅ |
| حذف برند «قدرت‌گرفته از …» | ❌ | ❌ | ✅ |
| زیردامنه اختصاصی / وای‌تبل | ❌ | ❌ | ✅ |
| پیامک اعلان | ❌ | ❌ | ✅ |

> **اصل طراحی دروازه‌ها:** محدودیت را روی **مقیاس** بگذار (تعداد نفر، فضا، برندینگ)، نه روی **جریان کار**. اگر کاربر رایگان نتواند یک آزمون ۳۰ نفره را کامل و بی‌نقص برگزار کند، هیچ‌وقت به پلن پولی نمی‌رسد. هدف لایه رایگان: یک تجربه موفق واقعی، نه یک دموی معلول.
>
> نکته دوم: **ایمپورت اکسل رایگان است.** این قابلیت بزرگ‌ترین عامل پذیرش در این بازار است؛ پشت paywall گذاشتنش یعنی کاربر حتی به مرحله ساخت سوال نمی‌رسد.

### ۱۱.۲ قواعد تست رایگان

1. **شروع تریال = اولین انتشار آزمون، نه ثبت‌نام.** (اگر از ثبت‌نام بشمارد، کاربری که یک هفته سرش شلوغ است تریالش را می‌سوزاند و دیگر برنمی‌گردد.)
2. مدت: **۱۴ روز یا ۳ آزمون** — هرکدام اول تمام شد.
3. **فقط یک بار برای هر شماره موبایل تأییدشده** — نه هر ایمیل.
4. اعلان در روز ۷ و ۱۲ با آمار واقعی استفاده.
5. پایان تریال: **خودکار به لایه رایگان** با داده سالم. هرگز قفل یا حذف.
6. پلن آزمایشی به‌صورت خودکار برای همه مستأجرهای تازه فعال می‌شود (بدون کارت بانکی، بدون درخواست).

### ۱۱.۳ مقابله با سوءاستفاده (مهم‌ترین ریسک فریمیوم در ایران)

ریسک اصلی: یک موسسه با ۵ ایمیل، ۵ آزمون رایگان برگزار می‌کند. دفاع‌ها:

* **هویت با موبایل، نه ایمیل.** ثبت‌نام و ورود با OTP پیامکی؛ ایمیل اختیاری است.
* جدول `trial_grants` با کلید `phone_hash` (SHA-256 با salt سرور): یک شماره = یک تریال، برای همیشه.
  * به `user_id` گره نمی‌خورد، چون کاربر می‌تواند حساب و مستأجر را حذف و دوباره بسازد.
* اگر مستأجر حذف شود، تریال بازنمی‌گردد.
* Rate limit روی ثبت‌نام بر اساس IP و اثر انگشت دستگاه.
* هزینه واقعی خرید انبوه سیمکارت در ایران، خودش مانع طبیعی است — به همین دلیل موبایل از ایمیل قوی‌تر است.
* **لایه رایگان را مسدود نکن.** کاربر رایگانِ فعال، مشتری بالقوه است؛ کاربر بسته‌شده، مشتری ازدست‌رفته.

### ۱۱.۴ چرخه عمر وضعیت‌ها

```text
                  (ثبت‌نام)
                      │
                      ▼
                    free ──────────────┐
                      │                │
            (اولین انتشار آزمون)        │
                      ▼                │
                    trial ──(پرداخت)──► paid ──(انقضا)──► grace ──► read_only ──► suspended
                      │                 ▲                   (۷ روز)
        (۱۴ روز یا ۳ آزمون)              │
                      ▼                 │
                    free ───────────────┘  (تمدید)
                  (داده سالم می‌ماند)
```

**سه قاعده غیرقابل مذاکره:**

1. **آزمون در حال اجرا هرگز به‌دلیل بیلینگ قطع نمی‌شود.** مسیرهای `/exam/*` هیچ‌گاه وضعیت اشتراک را بررسی نمی‌کنند؛ سهمیه فقط در لحظه «ورود به آزمون» خوانده می‌شود. اگر تریال وسط آزمون تمام شد، آزمون تا آخر ادامه می‌یابد و کارنامه صادر می‌شود. (قطع کردن آزمون ۳۰ دانش‌آموز به‌خاطر ۵۰۰ هزار تومان، بدترین تبلیغ ممکن است.)
2. **کاهش پلن، داده را حذف نمی‌کند.** فقط «ایجاد آزمون جدید» بسته می‌شود. خروجی گرفتن از داده‌های موجود در حالت `read_only` هم باز می‌ماند.
3. هر تغییر پلن، تریال، یا تمدید دستی در `audit_log` ثبت می‌شود.

### ۱۱.۵ منبع یگانه حقیقت برای دسترسی‌ها

بزرگ‌ترین باگ کلاسیک SaaS اشتراکی: پنج جای مختلف، پنج محاسبه متفاوت از «این مشتری چه اجازه‌ای دارد». نتیجه: «چرا فلانی با پلن رایگان ۴۰ نفر برد؟»

```go
// یک بار در هر درخواست ساخته می‌شود؛ هیچ ماژولی مستقیم plan.max_* را نمی‌خواند.
type Limits struct {
    State             string // free | trial | paid | grace | read_only | suspended
    MaxActiveExams    int
    MaxParticipants   int
    MaxStorageBytes   int64
    CanExportResults  bool
    CanSeeAnalytics   bool
    CanUseLiveMonitor bool
    CanWhiteLabel     bool
    TrialDaysLeft     int
}
func Resolve(ctx context.Context, tenantID int64) (Limits, error) // تنها منبع حقیقت
```

* سمت دیتابیس هم view متناظر `v_tenant_effective_plan` وجود دارد تا گزارش‌های پنل مدیر کل و لایه اپ هر دو یک عدد ببینند.
* قوانین در یک پکیج (`internal/entitlements`) با تست واحد پوشش داده می‌شوند: ماتریس «وضعیت × قابلیت».

### ۱۱.۶ طراحی دروازه‌های ارتقا (تبدیل کاربر)

* **هشدار پیش از برخورد، نه هنگام برخورد:** در ۲۵ شرکت‌کننده از ۳۰ پیام «۵ ظرفیت باقی مانده» نشان بده؛ هرگز وسط ورود شرکت‌کننده ۳۱ام او را متوقف نکن.
* **paywall نرم با پیش‌نمایش:** نمودار تحلیلی تار/نیمه‌نمایان + دکمه ارتقا. پیش‌نمایش ارزش، چند برابر بهتر از آیکون قفل تبدیل می‌کند.
* پایان تریال: پیامک/ایمیل با **آمار واقعی خودش**: «۳ آزمون، ۲۴۷ شرکت‌کننده، ۱٬۸۰۰ پاسخ ثبت‌شده» + یک لینک تمدید.
* CTA صفحه اصلی: «**یک آزمون ۳۰ نفره رایگان، بدون کارت بانکی**» — این جمله برای موسسات از هر متن تبلیغاتی دیگری بهتر کار می‌کند.
* پلن سالانه با تخفیف (۲ ماه رایگان): چون درگاه‌های ایرانی تمدید خودکار ندارند، سالانه بهترین ابزار کاهش ریزش است.

### ۱۱.۷ پرداخت و idempotency (رفع ایراد ۲۲)

```go
// در callback درگاه — تمام مراحل در یک تراکنش
tx.Begin()
row := SELECT * FROM transactions
        WHERE gateway=$1 AND authority=$2 FOR UPDATE   // قفل ردیف: دو callback هم‌زمان سریال می‌شوند
if row.status == "paid" { return ok }                   // بازپخش: همان نتیجه قبلی
verify := gateway.Verify(authority, amount)             // تماس با درگاه
if !verify.OK { UPDATE ... status='failed'; return }
UPDATE transactions SET status='paid', ref_id=$3
UPDATE subscriptions SET expires_at = expires_at + plan.duration_days, status='active'
tx.Commit()
```

* تطبیق روزانه: تراکنش‌های `pending` قدیمی‌تر از ۳۰ دقیقه با API درگاه بررسی و در صورت پرداخت موفق، همان مسیر idempotent اجرا می‌شود.
* `UNIQUE (gateway, authority)` در دیتابیس، به‌عنوان آخرین خط دفاع.
* `UNIQUE (tenant_id) WHERE status='active'` روی اشتراک‌ها: هر مستأجر در هر لحظه یک اشتراک فعال.

### ۱۱.۸ یادآوری تمدید (رفع ایراد ۲۳)

درگاه‌های داخلی (زرین‌پال/زیبال/…) شارژ خودکار ندارند، پس تمدید باید «کاربر را وادار به اقدام» کند:

* Cron روزانه: انقضا در ۷، ۳ و ۱ روز آینده → پیامک/ایمیل با لینک تمدید یک‌کلیکی.
* **دوره ارفاق ۷ روزه (`grace`):** پنل باز است، انتشار آزمون جدید بسته؛ آزمون‌های در حال اجرا هرگز قطع نمی‌شوند.
* پس از ارفاق: `read_only` (مشاهده و خروجی) → سپس `suspended`. داده حداقل ۹۰ روز نگه داشته می‌شود.

### ۱۱.۹ اعمال سهمیه‌ها (رفع ایراد ۲۴)

همه بررسی‌ها از `Limits` می‌آیند و در چهار نقطه اعمال می‌شوند:

1. **انتشار آزمون:** `COUNT(exams WHERE status='published') < MaxActiveExams` — محدودیت روی «هم‌زمان فعال»، نه کل تاریخچه (وگرنه مشتری قدیمی گیر می‌کند).
2. **ورود شرکت‌کننده:** شمارش اتمی داخل همان تراکنش درجAttempt؛ عبور از سقف → پیام روشن به شرکت‌کننده («ظرفیت این آزمون تکمیل است») و اعلان ارتقا به مدیر.
3. **آپلود:** `SUM(size_bytes) + newSize <= MaxStorageBytes` (ایندکس covering).
4. **قابلیت‌ها:** میان‌افزار `RequireEntitlement("export_results" | "analytics" | "live_monitor" | "white_label")` — بولی، بدون شمارش.

عبور از سهمیه → `403` با کد ماشین‌خوان (`QUOTA_PARTICIPANTS`) تا فرانت‌اند بتواند پیام و لینک ارتقای مناسب را نشان دهد، نه یک صفحه خطای عمومی.

---

## ۱۲. لایه نمایش

* **تقویم شمسی سمت سرور** (رفع ایراد ۳۰): پکیج `internal/jalali` تبدیل را انجام می‌دهد و Templ تاریخ آماده را رندر می‌کند. دلیل: صفحات بازاریابی/بلاگ باید SEO شوند و رندر تاریخ سمت کلاینت باعث فلیکر و محتوای خالی برای خزنده می‌شود.
* **یادداشت منطقه زمانی:** ایران از ۲۰۲۲ ساعت تابستانی ندارد؛ `Asia/Tehran` عملاً آفست ثابت `+03:30` است. پس ذخیره UTC + تبدیل ثابت کافی است و ریسک DST وجود ندارد. (اگر بازارهای دیگر اضافه شد، همین لایه با `time.LoadLocation` توسعه می‌یابد.)
* **فونت self-host** (رفع ایراد ۲۹): `Vazirmatn` با `woff2`، زیرمجموعه فارسی+لاتین، `font-display: swap`, `preload` برای وزن ۴۰۰. بدون CDN خارجی (تاخیر/قطعی و اثر منفی بر CLS).
* **RTL:** `<html lang="fa" dir="rtl">`، منطق فاصله‌گذاری با `margin-inline`/`padding-inline`، اعداد فارسی فقط در لایه نمایش (نه در مقادیر فرم).
* **Tailwind v4** (رفع ایراد ۲۸): `web/static/css/app.css` شامل `@import "tailwindcss";` و بلوک `@theme` برای رنگ‌ها/فونت/شعاع؛ بدون `tailwind.config.js`. ساخت با `@tailwindcss/cli` در Makefile و خروجی embed‌شده.
* **دسترس‌پذیری آزمون:** ناوبری کامل با کیبورد، `aria-live` برای تایمر و اعلان ذخیره، و حالت «کم‌مصرف» (قطع انیمیشن) — برای آزمون‌های طولانی مهم است.

---

## ۱۳. کیفیت و CI (رفع ایراد ۳۱)

`Makefile` و pipeline (GitHub Actions) با این دروازه‌ها — هر PR باید همه را پاس کند:

```text
1. go build ./... && go vet ./...
2. golangci-lint run               (errcheck, staticcheck, govet, gosec, sqlclosecheck)
3. templ generate && git diff --exit-code   (قالب تولیدشده همگام باشد)
4. sqlc generate && git diff --exit-code
5. go test ./... -race -count=1
6. grep -r 'templ.Raw(' | فقط از طریق sanitize.Must   (دروازه XSS)
7. goose validate                  (مهاجرت‌ها فقط additive در همان نسخه)
8. تست‌های الزامی حوزه حساس:
   - محاسبه expires_at (سه حالت مرزی)
   - الگوریتم نمره (تک/چندگزینه‌ای، نمره منفی، clamp صفر، تشریحی)
   - جداسازی tenant (تست نشت: tenant A هیچ ردیفی از B نمی‌بیند، حتی با کوئری بدون WHERE)
   - idempotency پرداخت (دو callback هم‌زمان)
   - بازپخش کهنه پاسخ با client_seq
```

تست جداسازی tenant با یک دیتابیس واقعی (testcontainers) اجرا می‌شود؛ این تنها روش اثبات RLS است.

---

## ۱۴. ظرفیت، پهنای باند و آماده‌سازی روز آزمون

> تصمیم‌های تأییدشده: **VPS + Go + هدف بیش از ۲٬۰۰۰ شرکت‌کننده هم‌زمان** (با طراحی برای ۵٬۰۰۰).

### ۱۵.۱ جدول ظرفیت

| هم‌زمان | vCPU | RAM | توپولوژی |
| :--- | :--- | :--- | :--- |
| تا ۲٬۰۰۰ | ۲–۴ | ۴GB | یک نمونه |
| تا ۵٬۰۰۰ | ۴–۸ | ۸GB | یک نمونه + پایش دقیق pool و صف |
| بیش از ۸٬۰۰۰ | ۸ | ۱۶GB | یک نمونه (عمودی) — چون کش آزمون در RAM یک مزیت است، نه محدودیت |
| بیش از ۱۵٬۰۰۰ | ۲ نمونه | ۸GB هرکدام | نیازمند «چسبندگی آزمون به نمونه» در Caddy |

نکته: افقی‌سازی (چند نمونه) برای این محصول **آخرین گزینه** است، چون کش سوالات در RAM هر نمونه قرار دارد و چند نمونه یعنی هم‌ترازی کش و پیچیدگی. ابتدا عمودی بزرگ کن.

### ۱۵.۲ پهنای باند — ریسکی که معمولاً فراموش می‌شود

محاسبه واقعی برای ۵٬۰۰۰ نفر و آزمون ۱۰۰ سوالی:

```text
۳۰٪ سوالات تصویردار × ۴۰KB          →  ≈ ۱٫۲MB به ازای هر شرکت‌کننده
۱۰۰٪ سوالات تصویردار                 →  ≈ ۴MB به ازای هر شرکت‌کننده
۵٬۰۰۰ نفر                            →  ۶ تا ۲۰GB در یک بازه
توزیع‌شده روی ۶۰ دقیقه               →  ۱۳ تا ۴۶ Mbps پایدار
دقیقه اول اگر همه همزمان وارد شوند    →  چند صد Mbps لحظه‌ای
```

uplink ارزان‌ترین VPSهای ایرانی معمولاً ۱۰۰ Mbps اشتراکی است — یعنی **بدون CDN، روز آزمون به دیوار پهنای باند می‌خوری، نه به CPU**. اقدامات الزامی:

1. **کل بسته سوال در یک درخواست** (JSON فشرده با `zstd`/`gzip`)، نه ۱۰۰ درخواست جدا. روی اینترنت ناپایدار موبایل، یک درخواست ۱MB به‌مراتب بهتر از صد درخواست ۱۰KB است.
2. **پیش‌بارگذاری تصاویر** بلافاصله پس از ورود، پیش از شروع تایمر.
3. **CDN (آروان/ابرآروان) برای تصاویر سوال و استاتیک** با `Cache-Control: public, max-age=31536000, immutable`. تصویر سوال هرگز از VPS سرو نشود.
4. **بررسی uplink واقعی سرویس‌دهنده پیش از فروش** — عدد قراردادی را بگیر، نه ادعای تبلیغاتی.
5. صفحه آزمون زیر ۳۰KB HTML/CSS/JS؛ بدون فونت اضافی، بدون فریمورک.

### ۱۵.۳ مسیر نوشتن

* فقط برای Upsert پاسخ‌ها: `SET LOCAL synchronous_commit = off` در همان تراکنش. یعنی پاسخ‌ها بدون انتظار fsync تأیید می‌شوند — بهره‌دهی چند برابر روی NVMe.
  * ریسک: در قطع برق، حداکثر ~۲۰۰ms آخرین پاسخ‌ها از دست می‌رود. چون ذخیره خودکار است و «نبود ردیف = بی‌پاسخ»، قابل قبول است.
  * **هرگز** برای ثبت نهایی، پرداخت، یا تغییر پلن اعمال نشود.
* ثبت نهایی شرکت‌کننده یک `UPDATE` سبک است (`status = submitted`)؛ تصحیح **آسنکرون** توسط Worker انجام می‌شود تا موج پایان آزمون، دیتابیس را قفل نکند.

### ۱۵.۴ موج شروع آزمون

* **پنجره ورود ۳۰ دقیقه قبل از شروع** و تایمر از لحظه ورود هر فرد (نه از ساعت شروع آزمون) — تا ۵٬۰۰۰ درخواست در ۶۰ ثانیه متمرکز نشود.
* سقف هم‌زمانی درخواست‌های «ساخت تلاش» با یک `semaphore`؛ مازاد با `503 + Retry-After: 2` و پیام «لطفاً چند لحظه صبر کنید» — صف بی‌نهایت بدتر از پاسخ صریح است.

### ۱۵.۵ SSE در مقیاس

* بدون تجمیع: ۵۰ معلم × ۶۲۵ رویداد/ثانیه = **۳۱٬۰۰۰ پیام در ثانیه** — غیرممکن.
* راه‌حل: هر اتصال SSE هر **۱ ثانیه یک snapshot تجمیعی** می‌گیرد (تعداد حاضر، توزیع پیشرفت، ناهنجاری‌ها) نه رویداد تک‌تک. بار به سقف «تعداد اتصال × ۱ در ثانیه» تبدیل می‌شود.

### ۱۵.۶ دروازه پذیرش (قبل از فروش اولین مشتری بزرگ)

```text
k6: ۵٬۰۰۰ VU، سناریو = ورود → پاسخ هر ۸ ثانیه → ثبت نهایی
معیار قبولی:
  p95 زمان پاسخ /answer   < ۳۰۰ms
  p99                     < ۸۰۰ms
  نرخ خطا                 < ۰٫۱٪
  انتظار برای اتصال pool  < ۵ms
  بدون افت اتصال SSE در طول آزمون
  پهنای باند خروجی        < ۷۰٪ uplink قراردادی
```

بدون این تست، فروش آزمون ۵٬۰۰۰ نفره یک ریسک تجاری است، نه ریسک فنی.

---

## ۱۵. خلاصه تصمیم‌های قطعی

| موضوع | تصمیم |
| :--- | :--- |
| مرز داده | `tenants` + RLS + دو نقش دیتابیس |
| مرز کد | Modular Monolith، `internal/modules/*`، اینترفیس برای کش |
| منبع حقیقت زمان | ساعت دیتابیس (`now()`) در همان دستور نوشتن |
| ترتیب سوال و گزینه | هر دو per-attempt در `attempts` |
| کلید پاسخ | ستون جدا `answer_key` + DTO تایپ‌شده (نشت در سطح کامپایلر ناممکن) |
| Aut-save | Upsert اتمی + `client_seq` + Debounce ۴۰۰ms |
| تصحیح | شش‌حالته، `SKIP LOCKED`، بازمحاسبه کامل از پاسخ‌ها |
| SSE | `WriteTimeout: 0` + deadline هر نوشتن + `flush_interval -1` + احراز هویت per-tenant |
| شرکت‌کننده | کوکی HMAC بی‌حالت (بدون دیتابیس) |
| استقرار | دو اسلات blue/green + health check + migration سازگار |
| بکاپ | pgBackRest + WAL (RPO ۵ دقیقه) + تمرین بازیابی ماهانه |
| مدل تجاری | فریمیوم: `free` (۱ آزمون فعال، ۳۰ نفر) + `trial` (۱۴ روز / ۳ آزمون) + `paid` |
| هویت کاربر | موبایل + OTP (نه ایمیل) — پایه مقابله با سوءاستفاده از تریال |
| دسترسی‌ها | فقط از `v_tenant_effective_plan`؛ هیچ ماژولی مستقیم `plan.max_*` نمی‌خواند |
| قطع سرویس | آزمون در حال اجرا هرگز به‌دلیل بیلینگ قطع نمی‌شود |
| مقیاس هدف | ۲٬۰۰۰+ (طراحی برای ۵٬۰۰۰)، ۶۲۵ نوشتن/ثانیه، pool=12، سنجش با k6 |
