# گزارش اجرای تغییرات — U1…U9

راهنمای این فایل: هر بخش یک «یادداشت کار» (Unit) است. برای هر واحد: چه چیزی
تغییر کرد، چرا، و کدام فایل‌ها. انتهای فایل: فهرست کامل فایل‌های تغییرکرده،
اعداد قبل/بعد، و ریسک‌های باقی‌مانده.

مبنا: `c5f8fb58` (main). مقایسه با نسخهٔ دست‌نخورده در `/tmp/ui-review2`.

---

## U1 — صفحهٔ فرود (landing)

قبلاً صفحهٔ فرود یک قهرمان (hero) با متن کوتاه و بدون قیمت‌گذاری بود.

- قهرمان بازنویسی شد: عنوان روشن، یک پاراگراف توضیح (`.hero-lead`)، دو دکمهٔ
  عمل، و سه کارت ویژگی.
- بخش «چطور کار می‌کند» در سه گام.
- دو پرسش متداول (بدون نیاز به JS).
- جدول قیمت سه‌پلنی + `.pricing-note` برای توضیح تفاوت‌ها.
- `<meta name="description">` در `cmd/server/main.go` تنظیم شد.

پلن‌ها (از `internal/panel`): `free` (۱ آزمون فعال / ۳۰ شرکت‌کننده / ۵۰MB)،
`trial` (۱۴ روز)، `basic` «پایه» ۹۹۰٬۰۰۰ تومان (۵ / ۳۰۰ / ۲GB)،
`pro` «حرفه‌ای» ۲٬۴۹۰٬۰۰۰ تومان (۲۰ / ۲۰۰۰ / ۱۰GB).

فایل‌ها: `web/templates/landing.html`، `cmd/server/main.go`.

---

## U2 — تنظیم «راه تماس پشتیبانی» از پنل مدیر

قبلاً تنها راه تغییر متن پشتیبانی، ویرایش `SUPPORT_CONTACT` در env و
ری‌استارت سرویس بود.

- جدول `key_value_settings` (کلید/مقدار، `updated_by`، `updated_at`).
- `db.Setting` / `db.SaveSetting`.
- **اولویت دیتابیس بر env**: در استارتاپ، اگر ردیفی در جدول باشد جای مقدار
  env را می‌گیرد.
- فرم در `/admin/system`، مسیر `POST /admin/system/support`، سقف ۱۲۰ نویسه.
- **ذخیرهٔ خالی = حذف ردیف** (نه ذخیرهٔ رشتهٔ خالی) تا مقدار env دوباره اثر
  کند و راه برگشت وجود داشته باشد. رفتار پس از ذخیره با رفتار پس از ری‌استارت
  یکی است (۱۲ حالت آزمایش شد).
- فرم نشان می‌دهد مقدار فعلی از env آمده یا از دیتابیس (نشان `.b-amber`).
- `supportURLFrom`: `http(s)://` → همان نشانی؛ شمارهٔ موبایل → `wa.me/98…`؛
  وگرنه رشتهٔ خالی.
- **رفع data race**: `SupportContact` قبلاً فیلد عمومی و قابل نوشتن در زمان
  اجرا بود. حالا پشت `sync.RWMutex` با `SetSupportContact`/`Support` و فیلدهای
  خصوصی است؛ هیچ‌جا مستقیم خوانده نمی‌شود.

فایل‌ها: `internal/db/migrations/0007_settings.sql`،
`internal/db/migrations/0008_settings_grants.sql`، `internal/db/settings.go`،
`internal/admin/app.go`، `internal/auth/{auth,otp,password}.go`،
`internal/config/config.go`، `cmd/server/main.go`،
`web/templates/admin_system.html`، `schema.sql`، `.env.example`،
`.env.docker.example`، `docker-compose.yml`، `install.sh`.

**نکتهٔ مجوزها:** `0007` عمداً بدون `GRANT` ماند (اگر بعد از اجرا تغییر می‌کرد،
چک‌سام `schema_migrations` خطای «فایل پس از اجرا تغییر کرده» می‌داد). مجوز در
مهاجرت جداگانهٔ `0008` و به‌صورت صریح در `install.sh` داده می‌شود.

---

## U3 — ناوبری بین سؤال‌ها در برگهٔ آزمون

- نقشهٔ سؤال (`nav#qmap`) با دکمهٔ پرش برای هر سؤال؛ رنگ وضعیت پاسخ‌داده.
- نوار چسبان پایین (`#navbar`) با دکمهٔ قبلی/بعدی و شمارندهٔ «۳ از ۲۰».
- `IntersectionObserver` با `rootMargin: -45% 0px -45% 0px` تا شمارندهٔ موقعیت
  با اسکرول هماهنگ بماند.
- پیش‌نویس محلی (`localStorage`، کلید `of-draft-<code>`): اگر پاسخ هنوز روی
  سرور ذخیره نشده بود (debounce ۳۵۰ms) و کاربر تب را بست، در بارگذاری بعدی
  همان انتخاب برمی‌گردد. عمداً **فقط برای سؤال‌های بی‌پاسخ** و **بدون ارسال
  خودکار به سرور**.
- جهت کلیدها برای RTL: `ArrowLeft` = بعدی، `ArrowRight` = قبلی.

فایل‌ها: `web/templates/exam_take.html`، `web/static/js/exam.js`،
`web/static/css/exam.css`.

**آزمایش:** ۲۳ تست رفتاری با jsdom (۱۸ تست ناوبری + ۵ تست پیش‌نویس) — همه پاس.

---

## U4 — صفحهٔ خطای یکدست

قبلاً سه جای مختلف HTML خطا را دستی می‌ساختند؛ یکی از آن‌ها پیام خطا را
**بدون escape** داخل رشته می‌چسباند.

- `web.ErrorData` + `web.ErrorTitle(code)` (نقشهٔ کد→عنوان فارسی).
- `web/templates/error.html` (پوستهٔ سایت) و `error_admin.html` (پوستهٔ مدیر).
- امضاها: `panel.fail(w, r, code, msg)`، `admin.fail(w, r, err)`،
  `engine.notFound(w, r)`.
- اگر رندر قالب خطا هم شکست، `http.Error` با همان کد وضعیت برگردانده می‌شود
  (یعنی پاسخ HTTP همیشه درست است).
- `Cache-Control: no-store` روی همهٔ صفحه‌های خطا.
- `notfound.html` بازنویسی شد تا از همان قالب استفاده کند.

فایل‌ها: `web/error.go`، `web/templates/{error,error_admin,notfound}.html`،
`internal/panel/app.go`، `internal/admin/{app,requests}.go`،
`internal/engine/app.go`، `web/static/css/app.css` (`.err-*`).

---

## U5 — خطای فیلد در فرم‌ها

قبلاً فرم با یک پیام کلی برمی‌گشت و کاربر نمی‌دانست کدام فیلد اشتباه است؛
مقادیر واردشده هم پاک می‌شد.

- `internal/panel/form.go`: نوع `Errors` با `Add/For/First/Empty/Has` و
  توابع قالب `fieldErr`/`fieldBad`.
- همهٔ خطاها **یک‌بار جمع می‌شوند** (کاربر چند دور فرم را اصلاح نمی‌کند).
- کلاس `.is-bad` روی فیلد + `aria-invalid` + `aria-describedby` + پیام
  `.p-field-err` با `role="alert"`.
- مقادیر واردشده بازگردانده می‌شوند (`Values`/`Defaults`/`AddName`/…).

فیلدها: آزمون `title/duration_minutes/starts/ends/form`؛ سؤال
`body/score/options/form`؛ اعضا `inv_mobile/add_name/add_mobile/add_pass/form`.

**باگ رفع‌شده:** در `CreateQuestion` سؤال تشریحی با متن خالی/بارم نامعتبر
هیچ‌وقت رد نمی‌شد، چون بررسی خطاها فقط داخل شاخهٔ چندگزینه‌ای بود.

فایل‌ها: `internal/panel/form.go`، `internal/panel/{pages,members}.go`،
`web/templates/{exam_new,question_new,members}.html`، `web/static/css/app.css`.

---

## U6 — جست‌وجو و صفحه‌بندی

- `/app/exams?q&page` با ۲۵ ردیف در صفحه؛ `ILIKE` روی عنوان، کد، و وضعیت.
- `/admin/tenants?q&page` با ۳۰ ردیف؛ `ILIKE` روی نام فضا، slug، نام و شمارهٔ
  مالک.
- لینک صفحهٔ قبل/بعد عبارت جست‌وجو را حفظ می‌کند (`url.Values`).
- عبارت جست‌وجو در ۸۰ نویسه بریده می‌شود (جلوگیری از پرس‌وجوی بی‌پایان).
- شماره‌گذاری پارامترهای `$n` در کوئری صفحه‌بندی برای هر دو حالت «با q» و
  «بدون q» بررسی شد.
- `.p-search` / `.p-pager` در `app.css`.

فایل‌ها: `internal/panel/pages.go`، `internal/admin/app.go`،
`web/templates/{exams,admin_tenants}.html`، `web/static/css/app.css`.

---

## U7 — دسترس‌پذیری

- `scope="col"` روی ۴۱ سرستون جدول (قبلاً ۱۶ مورد نداشت).
- `aria-current="page"` روی ۸ لینک ناوبری فعال.
- لینک «پرش به محتوای اصلی» (`.skip-link`) در هر سه پوسته + `main#main`
  با `tabindex="-1"`.
- مودال تأیید ارسال: `role="dialog"`، `aria-modal`، تلهٔ فوکوس، بستن با
  `Escape`، بازگشت فوکوس به عنصر فراخوان.
- دکمه‌های پرش سؤال `aria-label="پرش به سؤال n"` گرفتند و `role="listitem"`
  که معنای دکمه را از بین می‌برد حذف شد.

فایل‌ها: سه پوسته، `web/static/js/exam.js`، `web/static/css/app.css`.

---

## U8 — تم و دکمه‌ها

- کنتراست نشان‌ها به ≥۴.۵:۱ رسید:

  | نشان | روشن (قبل → بعد) | تاریک |
  | :--- | :--- | :--- |
  | سبز | ۳٫۱۹ → `#0a6b3d` (۵٫۷۳) | `#6ee7b0` (۹٫۴۵) |
  | زرد | ۲٫۹۰ → `#8a4b08` (۵٫۸۶) | `#fcd34d` (۱۰٫۰۳) |
  | قرمز | → `#b91c1c` (۵٫۳۷) | `#fca5a5` (۸٫۴۳) |
  | بنفش | → `#5b21b6` (۷٫۴۹) | `#c4b5fd` (۸٫۳۴) |

- چهار سیستم دکمه به یک پایهٔ مشترک رسید: `.btn, .p-btn, .auth-submit`.
- `.p-btn.sm` از ۳۴px به ۳۶px (هدف لمسی).
- **باگ رفع‌شده:** `.btn-primary`/`.btn-ghost` به متغیرهای تعریف‌نشدهٔ
  `--btn-fg/--btn-bd/--btn-bg` ارجاع می‌دادند، یعنی رنگ دکمه عملاً اعمال
  نمی‌شد. حالا خصوصیات صریح‌اند.
- `.auth-submit:hover` فقط `filter` داشت؛ حالا پس‌زمینهٔ صریح هم دارد
  (در حالت high-contrast دیده می‌شود).

فایل‌ها: `web/static/css/{app,forms,panel,auth}.css`، `web/templates/exam_take.html`.

---

## U9 — پاک‌سازی CSS درون‌قالب

- سه بلوک `<style>` صفحات آزمون به فایل جدا رفت: `exam.css` (از
  `exam_take.html`)، `exam_join.css`، `exam_done.css`. محتوای دو فایل آخر
  با نسخهٔ قبلی **بایت‌به‌بایت** یکسان است؛ `exam.css` صفر انتخابگر از دست
  نداد و ۲۰ انتخابگر ناوبری گرفت.
- هر فایل فقط در صفحهٔ خودش بارگذاری می‌شود (`hasPrefix`/`contains` در
  `render.go`)، با کش یک‌ساله. هش دارایی‌ها (`staticHash`) همهٔ css/js را
  پوشش می‌دهد، پس شکستن کش خودکار است.
- جدول `exam_detail.html` هم به `exam_detail.css` رفت (۱۶ استایل درون‌خطی →
  کلاس معنایی `.xd-*`)، و فقط روی همان مسیر بارگذاری می‌شود.
- CSS بحرانی (۲۰۲ بایت) که در سه پوسته تکرار شده بود، به
  `partials/critical.html` منتقل شد.
- **استایل درون‌خطی: ۱۲۰ → ۳۹.** از ۳۹ مورد باقی‌مانده، ۸ مورد واقعاً پویا
  هستند (`width:{{meter …}}%`، `--p:{{…}}`) و باید بمانند؛ ۳۱ مورد تک‌کاربردِ
  صفحه‌ای‌اند که کلاس‌دارکردنشان CSS را بزرگ‌تر می‌کرد بدون حذف تکرار.
- ۲۶ کلاس هم‌استفاده (`.u-*`) ساخته شد؛ همه استفاده می‌شوند و هیچ‌کدام
  بی‌استفاده نمانده (۹ کلاس اضافی که ساخته و بعداً بی‌مصرف شده بودند حذف شدند).
- نوع مردهٔ `values` و ایمپورت `net/url` اضافی از `internal/panel/form.go`
  حذف شد.

**باگ رفع‌شده در همین مرحله:** `admin_system.html` فیلد `name="csrf"` داشت،
درحالی‌که میان‌افزار `r.FormValue("_csrf")` می‌خواند؛ ذخیرهٔ تماس پشتیبانی
همیشه ۴۰۳ می‌شد. حالا `_csrf` است (۲۵ فرم POST بررسی شد، ۰ مورد ناقص).

**خرابی رفع‌شده:** اسکریپت تبدیل خودکارِ style→class یک‌جا تگ را شکسته بود
(`class="p-textarea{{if fieldBad $d.Errors  u-ta-md"body"}}"`). یک بازرس
attribute-aware نوشته شد و کل قالب‌ها با آن دوباره بررسی شد (۰ مشکل).

فایل‌ها: `web/static/css/{exam,exam_join,exam_done,exam_detail}.css`،
`web/templates/partials/critical.html`، سه پوسته، ۱۵ قالب، `web/render.go`،
`internal/panel/form.go`.

---

## کارهای اضافی این دور (خارج از U1…U9)

- `internal/panel/members.go`: کدهای خطای عمومی (`err=input`) با کدهای
  دقیقِ هر فیلد جایگزین شد (`add_name`/`add_mobile`/`add_pass`)، و وقتی شمارهٔ
  افزوده‌شده از قبل حساب دارد پیام `ok=linked` داده می‌شود تا مدیر بداند
  رمزی که نوشته اعمال نشده است.
- `members.html`: انتخاب نقش در فرم «افزودن عضو» مقدار `AddRole` را حفظ
  می‌کند (قبلاً همیشه به «مجری» برمی‌گشت).
- `README.md` و `INSTALL.md`: دستور `git clone` به شاخهٔ حذف‌شده
  (`arena/d817e28c-testcreate`) اشاره می‌کرد؛ به clone ساده تغییر کرد.
- `docker-compose.yml` / `.env.docker.example`: `SUPPORT_CONTACT` و
  `SUPPORT_URL` اضافه شدند (compose متغیرها را صریح پاس می‌دهد، پس بدون این
  خط مقدار env هرگز به کانتینر نمی‌رسید).
- `install.sh`: `GRANT` صریح برای `key_value_settings` (با
  `to_regclass(...) IS NOT NULL` تا نصب نیمه‌کاره بی‌خطر باشد).
- `schema.sql`: همان مجوز + کامنت.

---

## اعداد قبل / بعد

| سنجه | قبل | بعد |
| :--- | ---: | ---: |
| استایل درون‌خطی در قالب‌ها | ۱۲۰ | ۳۹ (۸ پویا) |
| بلوک `<style>` درون‌قالب | ۴ | ۱ (فقط CSS بحرانی مشترک) |
| فایل CSS | ۵ | ۸ (سه صفحه‌ای + جزئیات آزمون) |
| `<th>` بدون `scope` | ۱۶ | ۰ (۴۱ سرستون با scope) |
| لینک ناوبری با `aria-current` | ۰ | ۸ |
| فرم POST بدون `_csrf` | ۱ | ۰ |
| کنتراست کمترین نشان | ۲٫۹۰:۱ | ۵٫۳۷:۱ |
| `.p-btn.sm` | ۳۴px | ۳۶px |
| سیستم دکمه | ۴ | ۱ پایهٔ مشترک |

---

## فایل‌های تغییرکرده (۷۱ فایل، شامل ۱۰ فایل تست جدید)

**Go (۱۵)**
`cmd/server/main.go`، `internal/admin/{app,requests}.go`،
`internal/auth/{auth,otp,password}.go`، `internal/config/config.go`،
`internal/db/settings.go`، `internal/engine/app.go`،
`internal/panel/{app,form,members,pages}.go`، `web/{error,render}.go`

**SQL (۴)**
`internal/db/migrations/0007_settings.sql` (جدید)،
`internal/db/migrations/0008_settings_grants.sql` (جدید)، `schema.sql`

**قالب (۲۵)**
`layout`، `panel`، `admin`، `error`*، `error_admin`*، `notfound`، `landing`،
`login`، `dashboard`، `billing`، `exams`، `exam_new`، `exam_detail`،
`exam_take`، `exam_join`، `exam_done`، `question_new`، `members`، `results`،
`admin_home`، `admin_requests`، `admin_system`، `admin_tenants`،
`partials/critical`*
(* = جدید)

**CSS (۵ تغییر + ۴ جدید)**
`app`، `forms`، `panel`، `auth`، `exam`*، `exam_join`*، `exam_done`*،
`exam_detail`*

**JS (۱)** `web/static/js/exam.js`

**تست (۱۰ جدید)** `web/{templates,render_integration,error}_test.go`،
`internal/panel/form_test.go`، `internal/auth/{support,race}_test.go`،
`internal/db/{settings_integration,role,testlog}_test.go`،
`internal/admin/{paging,hint}_test.go`

**استقرار (۶)** `install.sh`، `docker-compose.yml`، `.env.example`،
`.env.docker.example`، `README.md`، `INSTALL.md`

---

## بررسی‌های انجام‌شده

**با ابزار واقعی:**

- `go build` (CGO خاموش، vendor) — موفق
- `go vet ./...` — پاک
- `gofmt -l` — پاک (۲ فایل کد و ۱ فایل تست در طول کار قالب‌بندی شدند)
- `go test -race ./...` — ۲۷ تست در ۶ بسته، همه پاس
- PostgreSQL 16 واقعی: مهاجرت‌ها، بازاجرا، مجوز نقش
- سرور واقعی + ۵۰+ درخواست HTTP (curl)

**مکمل:**

- ۲۳ تست رفتاری jsdom روی `exam.js` (ناوبری، پیش‌نویس، مودال)
- بازرس attribute-aware روی ۲۷ قالب (توازن `{{ }}`، توکن کلاس)
- توازن براکت/پرانتز در ۸ فایل CSS؛ ۳۳۸ کلاس استفاده‌شده همه تعریف دارند
- همهٔ ۲۵ فرم POST دارای `_csrf`
- PyYAML روی `docker-compose.yml`؛ `bash -n install.sh`
- تطابق فیلد قالب↔struct برای ۶ صفحهٔ تغییرکرده

**✅ تأیید نهایی با ابزار واقعی (Go 1.27.5 + PostgreSQL 16):**

Go و PostgreSQL نصب شدند و کل زنجیره اجرا شد:

```
go build ./cmd/server        →  موفق (باینری 12MB)
go vet ./...                 →  پاک
gofmt -l internal cmd web    →  پاک
go test -race ./...          →  ۲۷ تست، همه پاس
```

**راه‌اندازی واقعی سرور:** هر ۸ مهاجرت روی PostgreSQL خالی اجرا شدند
(شامل `0007_settings` و `0008_settings_grants`). اجرای دوبارهٔ `-migrate`
هیچ مهاجرتی را تکرار نکرد و خطای چک‌سام نداد.

**چرخهٔ کامل آزمون (با curl، بدون مرورگر):**

| گام | نتیجه |
| :--- | :--- |
| ثبت‌نام `POST /login/new` | ۳۰۳ → `/app` |
| ساخت آزمون با عنوان خالی | ۲۰۰ + **۳ خطای فیلد هم‌زمان** (U5) |
| ساخت آزمون معتبر | ۳۰۳ → `/app/exams/1` |
| سؤال تشریحی با متن خالی | ۲۰۰ + خطای `body` و `score` (باگ رفع‌شده) |
| سؤال چندگزینه‌ای بدون گزینهٔ درست | ۲۰۰ + خطای `options` |
| انتشار | ۳۰۳ |
| شروع آزمون | ۳۰۳ → `/take` |
| `GET /state` | شکل JSON دقیقاً مطابق `exam.js` |
| `POST /answer` | `{"ok":true}`، `selected:["b"]` |
| `POST /submit` | `{"ok":true,"redirect":"/done"}` |
| `/done` | ۲۰۰ با `exam_done.css` |

**CSS شرطی — تأیید روی HTML واقعی:**

| مسیر | فایل بارگذاری‌شده |
| :--- | :--- |
| `/e/…/take` | `exam.css` ✅ |
| `/e/…` (join) | `exam_join.css` ✅ |
| `/e/…/done` | `exam_done.css` ✅ |
| `/app/exams/1` | `exam_detail.css` ✅ |
| `/app/exams`، `/app/exams/new`، `…/results`، `…/questions/new` | هیچ ✅ |

**U2 (پشتیبانی) — چرخهٔ واقعی:** ذخیره در پنل → ظاهر شدن در صفحهٔ ورود با
لینک خودکار `https://wa.me/989121234567` → پاک‌کردن → بازگشت به پیام
پیش‌فرض. همه بدون ری‌استارت.

**U6 (جست‌وجو):** `?q=ریاضی` → ۲ نتیجه، `?q=UNYR` → یک آزمون (ILIKE روی کد)،
`?q=zzzz` → پیام «پیدا نشد». `?q` روی عنوان و slug مشتری هم کار کرد.

**U7:** ۸ از ۸ و ۷ از ۷ سرستون `scope="col"` داشتند (شمارش `<th` با
`<thead` اشتباه می‌شد). skip-link و `main#main` و `aria-current` موجود.

**U8:** رنگ‌های جدید کنتراست واقعاً در باندل سرو‌شده هستند (۷۹۸۸۳ بایت)،
`.btn-primary` حالا `background: var(--brand-600)` صریح دارد، و
`.p-btn.sm` دقیقاً `min-height: 36px` است. صفر ارجاع به `--btn-*`.

**تست data race — با اثبات:** تست همزمانی نوشته شد، سپس قفل را موقتاً
برداشتم و تست را دوباره اجرا کردم:

```
با قفل:      PASS
بدون قفل:    WARNING: DATA RACE  →  FAIL
```

**تست مجوز نقش واقعی:** `TestSettingAsExamApp` با نقش محدود `exam_app`
(همان تنظیم production) روی جدول `key_value_settings` نوشت و خواند — یعنی
مهاجرت `0008` واقعاً کار می‌کند. این همان ریسکی بود که در گزارش قبلی
«حل‌نشده» علامت خورده بود.

### دو باگ که همین تست واقعی پیدا کرد

۱. **صفحهٔ ۴۰۴ سراسری `Cache-Control: no-store` نداشت.** بقیهٔ صفحه‌های خطا
   داشتند. اضافه شد و تأیید شد (`Cache-Control: no-store` در پاسخ ۴۰۴).
۲. **راهنمای خطای `permission denied for table` وجود نداشت.** فقط
   `permission denied to set role` پوشش داشت. هنگام تست، جدول `tenants` را
   واقعاً از `exam_admin` گرفتم تا خطا بسازم؛ صفحهٔ خطا درست رندر شد ولی
   راهنمای متنی نداشت. منطق به تابع `errorHint` استخراج شد، حالت جدید اضافه
   شد، و تست واحد گرفت. حالا `<pre>` با دستور `GRANT` در صفحه دیده می‌شود.

---

## ریسک‌های باقی‌مانده

۱. **بازبینی چشمی در مرورگر انجام نشده.** HTML و CSS سرو‌شده بررسی شدند ولی
   ظاهر واقعی (کنتراست دیده‌شده، فاصله‌ها، شکستن خطوط فارسی، حالت تاریک) با
   چشم دیده نشده. `exam.js` هم فقط با jsdom و curl تست شد، نه با
   `scrollIntoView`/`IntersectionObserver` واقعی و نه با لمس.

۲. **`schema.sql` نام نقش‌های متفاوت دارد** (`app_user`/`app_admin` در برابر
   `exam_app`/`exam_admin` در کد) — ناسازگاری از قبل، تغییر داده نشد.

۳. **ارتقای دستی بدون `install.sh`:** اگر کسی فقط باینری جدید را روی نصب
   قدیمی بگذارد و `AUTO_ROLES=false` داشته باشد، `0008` مجوز می‌دهد (چون
   نقش‌ها از قبل هستند). اگر نقشی وجود نداشته باشد `0008` بی‌اثر است و بعداً
   نصب‌کننده باید یک‌بار اجرا شود.

۴. **`go.mod` روی `go 1.22` است ولی با Go 1.27.5 ساخته شد.** سازگار است
   (Go به عقب سازگار است) ولی روی ماشین ساخت، نسخهٔ Go باید ≥۱٫۲۲ باشد.

۵. **تست‌های ادغام نیازمند دیتابیس:** `internal/db/*_test.go` بدون
   `TEST_DATABASE_URL` به‌صورت skip رد می‌شوند (طراحی‌شده)، پس در CI بدون
   دیتابیس فقط تست‌های واحد اجرا می‌شوند.
