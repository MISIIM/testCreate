# راهنمای نصب OmegaForm

سه روش نصب، از ساده به قابل کنترل. همه روی **Ubuntu 22.04+** یا **Debian 12+**
تست‌پذیرند (معماری `amd64` یا `arm64`).

---

## پیش‌نیازها

| مورد | حداقل | توضیح |
| :--- | :--- | :--- |
| سیستم‌عامل | Debian 12 / Ubuntu 22.04 | اسکریپت با `apt` کار می‌کند |
| دسترسی | `root` یا `sudo` | برای نصب بسته‌ها و سرویس systemd |
| رم | ۵۱۲ مگابایت | برای چند صد آزمون هم‌زمان کافی است |
| دامنه | اختیاری | بدون دامنه هم بالا می‌آید، فقط SSL ندارد |
| Go | ۱٫۲۲ یا بالاتر | **فقط برای ساخت از سورس**؛ اسکریپت خودش نصب می‌کند |

> **نکتهٔ مهم دربارهٔ Go:** `apt install golang-go` روی Debian 12 نسخهٔ **۱٫۱۹**
> و روی Ubuntu 22.04 نسخهٔ **۱٫۱۸** می‌دهد — کمتر از حد نیاز (کد از
> `r.PathValue` استفاده می‌کند که از Go 1.22 آمده).
> `install.sh` این را تشخیص می‌دهد و در صورت نیاز باینری رسمی را از `go.dev`
> نصب می‌کند. اگر سرور به `go.dev` دسترسی ندارد، از روش `--binary` استفاده کن
> (پایین‌تر).

---

## روش ۱ — اسکریپت نصب (پیشنهادی)

روی VPS با کاربر root:

```bash
# یک‌بار مخزن را دریافت کن
git clone https://github.com/MISIIM/testCreate.git
cd testCreate

# نصب‌کنندهٔ ساده؛ مسیر مخزن را خودش پیدا می‌کند
sudo bash vps-install.sh --domain exam.example.com --email you@example.com
```

بدون دامنه (فقط برای آزمایش، روی پورت ۸۰۸۰):

```bash
sudo bash vps-install.sh --no-caddy
```

`vps-install.sh` اگر از ریشهٔ مخزن یا پوشهٔ والد اجرا شود، مسیر مخزن را
خودکار پیدا می‌کند؛ اگر سورس پیدا نشود، آن را در `/opt/omegaform-src` دریافت
می‌کند. بنابراین لازم نیست مسیر `install.sh` را دستی حدس بزنید. در ترمینال،
نشانی‌ها را ساده و بدون کروشه/پرانتز وارد کنید؛ مثلا `./install.sh`.

اسکریپت این کارها را انجام می‌دهد:

| مرحله | کار |
| :--- | :--- |
| ۱ | نصب PostgreSQL و راه‌اندازی سرویس |
| ۲ | ساخت کاربر سیستمی `omegaform` و مسیرهای `/opt`، `/etc`، `/var/lib` |
| ۳ | ساخت دیتابیس و کاربر دیتابیس با رمز تصادفی |
| ۴ | ساخت باینری از سورس (وندور شده — بدون نیاز به پروکسی Go) |
| ۵ | تولید `APP_SECRET` و نوشتن `/etc/omegaform/env` با دسترسی ۶۴۰ |
| ۶ | اجرای مهاجرت‌های دیتابیس |
| ۷ | نصب سرویس systemd با سخت‌سازی امنیتی |
| ۸ | نصب و تنظیم Caddy برای SSL خودکار |

**تکرارپذیر است**: اجرای دوباره، کلید امنیتی و داده‌ها را دست نمی‌زند.

پس از نصب:

```bash
systemctl status omegaform     # وضعیت
journalctl -u omegaform -f     # لاگ زنده
```

### گزینه‌های اسکریپت

```text
--domain <d>     دامنه (برای SSL خودکار)
--email <e>      ایمیل Let's Encrypt
--admin-phone <p>  شمارهٔ مدیر کل (دسترسی /admin)
--port <n>       پورت داخلی (پیش‌فرض ۸۰۸۰)
--db-name <n>    نام دیتابیس
--db-user <u>    کاربر دیتابیس
--db-pass <p>    رمز دیتابیس (پیش‌فرض: تصادفی)
--binary <path>  استفاده از باینری آماده (بدون Go، بدون دانلود)
--source <dir>   ساخت از سورس در این مسیر
--no-caddy       بدون Caddy
--no-firewall    تنظیم فایروال انجام نشود
--dry-run        نمایش دستورات بدون اجرا
--doctor         عیب‌یابی و تعمیر خودکار نصب موجود
--status         نمایش وضعیت سرویس و آخرین خطاها
--update         فقط به‌روزرسانی (pull + build + restart)
```

### اگر سرور به go.dev دسترسی ندارد (یا Go نمی‌خواهی)

باینری را روی یک ماشین دیگر (همان معماری) بساز و روی سرور کپی کن:

```bash
# روی ماشین دیگر (با Go ≥ 1.22 در دسترس):
git clone https://github.com/MISIIM/testCreate.git
cd testCreate
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
  go build -mod=vendor -trimpath -ldflags "-s -w" -o omegaform-linux-amd64 ./cmd/server
# روی arm64 → GOARCH=arm64

# روی سرور:
scp omegaform-linux-amd64 user@server:/tmp/
sudo bash install.sh --binary /tmp/omegaform-linux-amd64 --domain exam.example.com --email you@example.com
```

با `--binary` هیچ‌وقت Go نصب نمی‌شود و از GitHub هم دانلود نمی‌کند؛ فقط
همان فایل را در `/opt/omegaform/omegaform` می‌گذارد و ادامه می‌دهد.

برای اینکه مطمئن شوی باینری برای معماری درست است:

```bash
file omegaform-linux-amd64      # باید "ELF 64-bit ... x86-64" یا "ARM aarch64"
```

---

## روش ۲ — داکر

اگر داکر داری، ساده‌ترین مسیر:

```bash
cp .env.docker.example .env
# APP_SECRET و DB_PASS را پر کن:
openssl rand -hex 32   # خروجی را در APP_SECRET بگذار

docker compose up -d
# → http://<IP>:8080
```

بررسی:

```bash
docker compose ps
docker compose logs -f app
```

برای دامنه، `deploy/Caddyfile` را ببین؛ Caddy را جلوی پورت ۸۰۸۰ بگذار.

---

## روش ۳ — نصب دستی (کنترل کامل)

```bash
# ۱) دیتابیس
sudo -u postgres createuser --login omegaform
sudo -u postgres createdb -O omegaform omegaform

# ۲) ساخت
make build            # → dist/omegaform

# ۳) تنظیمات
sudo mkdir -p /etc/omegaform
sudo cp .env.example /etc/omegaform/env
sudo nano /etc/omegaform/env     # DATABASE_URL و APP_SECRET را پر کن

# ۴) مهاجرت
set -a; . /etc/omegaform/env; set +a
./dist/omegaform -migrate

# ۵) اجرا
./dist/omegaform
```

سرویس systemd و Caddyfile نمونه در `deploy/` هستند.

---

## ویزارد نصب وب

در حال ساخت است و همراه با بخش احراز هویت منتشر می‌شود: پس از نصب باینری،
با باز کردن آدرس سایت، صفحه راه‌اندازی اولیه (اتصال دیتابیس، ساخت مدیر کل،
نام برند) نمایش داده می‌شود — بدون نیاز به ترمینال.

---

## رفع اشکال

| نشانه | علت | راه‌حل |
| :--- | :--- | :--- |
| سرویس بالا نمی‌آید | `APP_SECRET` خالی است | در `/etc/omegaform/env` مقدار بگذار |
| `db unavailable` در `/readyz` | رمز دیتابیس اشتباه | `DATABASE_URL` را اصلاح کن و ری‌استارت بده |
| خطای `pg_hba.conf` | احراز هویت محلی | مطمئن شو `host all all 127.0.0.1/32 scram-sha-256` فعال است |
| SSL گرفته نمی‌شود | DNS به سرور اشاره نمی‌کند | رکورد A دامنه را بررسی کن، پورت ۸۰ و ۴۴۳ باز باشند |
| صفحه سفید | خطای قالب | `journalctl -u omegaform -n 50` |
| `go.mod requires go >= 1.22` هنگام ساخت | Go سیستم قدیمی است | `sudo bash install.sh --update` (خودش Go را به‌روز می‌کند) یا از `--binary` استفاده کن |
| `دانلود Go ناموفق بود` | سرور به `go.dev` دسترسی ندارد | باینری آماده بده: `--binary` (بخش روش ۱) |
| `permission denied for table` در `/admin` | مجوز جدول به نقش مدیر نرسیده | `sudo bash install.sh` دوباره، یا `sudo bash install.sh --doctor` |

### پیش‌نیازهای پورت و فایروال

```bash
sudo ufw allow 22,80,443/tcp
sudo ufw enable
```

پورت ۵۴۳۲ (PostgreSQL) و ۸۰۸۰ (برنامه) نباید از بیرون باز باشند.

---

## به‌روزرسانی

```bash
cd testCreate && git pull
sudo bash install.sh --domain exam.example.com --email you@example.com
```

مهاجرت‌ها خودکار اجرا می‌شوند و سرویس با نهایتاً چند ثانیه قطعی ری‌استارت می‌شود.

### به‌روزرسانی روزمره — یک دستور، چند ثانیه

بعد از نصب اول، دیگر `install.sh` ساده را اجرا نکن (آن مسیر apt و Caddy و
فایروال را هم دوباره بررسی می‌کند و کند است). برای گرفتن نسخه جدید فقط:

```bash
cd ~/testCreate
sudo bash install.sh --update
```

این دستور: `git pull` → ساخت باینری → ری‌استارت → بررسی `/healthz`. چیزی
نمی‌پرسد، به apt دست نمی‌زند، رمز و تنظیمات را لمس نمی‌کند، و اگر برنامه بعد
از ری‌استارت بالا نیاید **خودکار به نسخه قبلی برمی‌گردد** و ۲۰ خط آخر لاگ را
نشان می‌دهد. اگر نسخه‌ای برای نصب نباشد، در کسری از ثانیه می‌گوید «کاری لازم نبود».

## رمز عبور مدیر

رمز «پیش‌فرض» وجود ندارد؛ رمز پیش‌فرض یعنی حفره امنیتی. مدیر با **شماره موبایل**
شناخته می‌شود (`SUPER_ADMIN_PHONE`). دو راه برای تعیین رمز:

**۱) از روی سایت (بار اول):** در `/login` همان شماره را بزن؛ فرم «ساخت حساب»
می‌آید و رمز را خودت تعیین می‌کنی.

**۲) از روی سرور (تعیین یا فراموشی رمز):**

```bash
cd ~/testCreate
sudo bash install.sh --set-admin-password
```

شماره و رمز جدید را می‌پرسد، حساب را می‌سازد (یا رمز را عوض می‌کند)، نقش
`super_admin` می‌دهد و سرویس را ری‌استارت می‌کند.

اگر شماره از قبل رمز داشته باشد، **رمز دوباره پرسیده نمی‌شود**؛ همان رمز حفظ
می‌شود و فقط نقش مدیر کل تأیید می‌شود (اجرای دوباره نصب/به‌روزرسانی هم دست به
رمز نمی‌زند). برای تغییر عمدی رمز:

```bash
sudo bash install.sh --set-admin-password --force
```

قالب شماره: ۱۱ رقم و به شکل `091…`؛ قالب‌های `+98…`، `0098…`، ارقام فارسی و
شمارهٔ ۹ رقمی بدون صفر ابتدایی خودکار یکدست می‌شوند. بررسی وضعیت:

```bash
sudo bash install.sh --status     # بخش «مدیر کل (دسترسی /admin)»
```

اگر این بخش `✗` بدهد، با همان شماره هیچ‌کس نقش مدیر کل نمی‌گیرد و `/admin`
«دسترسی ندارید» می‌دهد.

معادل دستی:

```bash
read -r -s -p "رمز جدید: " P; echo
printf '%s' "$P" | ( set -a; . /etc/omegaform/env; set +a; /opt/omegaform/omegaform -set-password 09121234567 )
```

## فهرست شرکت‌کنندگان و پیامک آزمون

هنگام ساخت آزمون می‌توان دسترسی آزاد، فهرست مجاز با رمز یا فهرست مجاز با OTP را انتخاب کرد. فایل XLSX را در صفحه جزئیات آزمون بارگذاری کنید. سطر نخست باید ستون‌های `name`، `mobile`، `identifier` و در صورت تمایل `password` داشته باشد. نام‌های فارسی «نام و نام خانوادگی»، «موبایل»، «کد ملی» و «رمز عبور» هم پذیرفته می‌شوند؛ نام و نام‌خانوادگی جداگانه نیز پشتیبانی می‌شود. سقف فعلی ۵۰۰ شرکت‌کننده است. رمزهای خالی با رمز تصادفی شش‌رقمی پر می‌شوند و پس از import یک فایل CSV محرمانهٔ اطلاعات ورود دانلود می‌شود؛ آن را به‌صورت امن به شرکت‌کنندگان برسانید.

برای OTP، سرویس SMS.ir و الگوی تأیید آن را فعال کنید. در `/etc/omegaform/env` تنظیم کنید:

```sh
SMS_ENABLED=true
SMSIR_API_KEY=کلید_API
SMSIR_LINE_NUMBER=شماره_خط
SMSIR_TEMPLATE_ID=شناسه_الگوی_تأیید
SMSIR_OTP_PARAMETER=Code
```

نام `SMSIR_OTP_PARAMETER` باید دقیقاً با متغیر الگوی تأیید SMS.ir مطابقت داشته باشد. سرویس با `SMS_ENABLED=true` و تنظیمات ناقص شروع نمی‌شود.
