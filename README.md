# testCreate

مستندات معماری پلتفرم آزمون‌ساز آنلاین (Go + PostgreSQL + VPS).

| فایل | توضیح |
| :--- | :--- |
| `exam-platform-architecture.md` | **سند معماری فنی، نسخه ۲ (اصلاح‌شده)** — مرجع اصلی پیاده‌سازی |
| `schema.sql` | DDL مرجع PostgreSQL 16+ متناظر سند (RLS، پارتیشن‌بندی، ایندکس‌ها) |
| `review-test_artifact.md` | بررسی فنی نسخه ۱ و فهرست ۳۵ ایراد (همه در نسخه ۲ رفع شده) |
| `test_artifact.md` | *نیست* — نسخه ۱ سند به‌عنوان ورودی بررسی ارائه شد |

## خلاصه تصمیم‌های کلیدی

- Modular Monolith، تک باینری Go + `go:embed`
- pgx/v5 + sqlc (بدون ORM)، Templ + HTMX + Alpine
- جداسازی مشتری: `tenants` + **PostgreSQL RLS** (fail-closed) + دو نقش دیتابیس
- موتور آزمون: کش نسخه‌دار، تایمر سمت سرور، Auto-Save اتمی با `client_seq`
- استقرار: Caddy + systemd دو اسلات (blue/green)، pgBackRest با WAL (RPO ≈ ۵ دقیقه)
- مقیاس هدف: بیش از ۲٬۰۰۰ شرکت‌کننده هم‌زمان (طراحی برای ۵٬۰۰۰)، ≈۶۲۵ نوشتن بر ثانیه
- پهنای باند و CDN تصاویر سوال: بخش ۱۴ سند
