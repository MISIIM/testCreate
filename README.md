# OmegaForm

سامانه برگزاری آزمون آنلاین (SaaS) — Go + PostgreSQL، آماده برای آزمون‌های چند هزار نفره.

## نصب روی سرور

```bash
git clone -b arena/d817e28c-testcreate https://github.com/MISIIM/testCreate.git
cd testCreate
sudo bash install.sh --domain exam.example.com --email you@example.com
```

سه روش نصب (اسکریپت / داکر / دستی): **[INSTALL.md](INSTALL.md)**

## اجرای سریع (توسعه)

```bash
# ۱) یک PostgreSQL موقت بالا بیاور (فقط برای توسعه)
python3 scripts/devdb.py            # آدرس DATABASE_URL را چاپ می‌کند

# ۲) اجرا
export DATABASE_URL='postgres://postgres@/postgres?host=/tmp/omegaform-pgdata&sslmode=disable'
export APP_ENV=development DB_SET_ROLE=exam_app
go run ./cmd/server
# → http://127.0.0.1:8080
```

مهاجرت‌ها خودکار در شروع اجرا می‌شوند. ساختار کامل دیتابیس در `schema.sql` مستند است.

## دستورات

| دستور | کار |
| :--- | :--- |
| `make build` | ساخت باینری در `dist/` |
| `make run` | اجرا |
| `make migrate` | فقط مهاجرت |
| `make check` | gofmt + vet + test |
| `make vendor` | وندور کردن وابستگی‌ها (برای نصب آفلاین) |

## معماری

| فایل | توضیح |
| :--- | :--- |
| `exam-platform-architecture.md` | سند معماری فنی (مرجع اصلی) |
| `schema.sql` | DDL مرجع PostgreSQL |
| `internal/db/migrations/` | مهاجرت‌ها (از همان DDL تولید شده) |

## وضعیت فعلی

- [x] اسکلت پروژه، بیلد، باینری واحد با دارایی‌های embed‌شده
- [x] اتصال دیتابیس + مهاجرت خودکار با قفل مشاوره‌ای
- [x] **RLS تأییدشده روی PostgreSQL واقعی**: جداسازی مستأجر، fail-closed، رد نوشتن بین‌مستأجری
- [x] دیزاین‌سیستم (روشن/تیره، RTL، فونت وزیرمتن self-hosted)
- [x] صفحه فرود، هدرهای امنیتی با CSP سخت‌گیرانه، `/healthz` `/readyz` `/metrics`
- [ ] احراز هویت (ورود با OTP موبایل)
- [ ] پنل مشتری: آزمون، بانک سوال، ایمپورت اکسل
- [ ] موتور آزمون: کش سوالات، ذخیره خودکار، تایمر سمت سرور
- [ ] پنل مدیر کل
- [ ] نصب‌کننده (اسکریپت + ویزارد وب + داکر)
- [ ] بیلینگ و اشتراک

## وابستگی‌ها

تنها یک وابستگی خارجی: `github.com/lib/pq` (درایور PostgreSQL).
همه‌چیز دیگر از کتابخانه استاندارد Go است — بدون فریم‌ورک، بدون codegen، بدون build step.
