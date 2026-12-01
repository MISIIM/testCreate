#!/usr/bin/env bash
#
# OmegaForm — نصب‌کننده تک‌دستوری
# ---------------------------------------------------------------
#   sudo bash install.sh --domain exam.example.com --email you@example.com
#
# چه کارهایی می‌کند:
#   ۱. PostgreSQL را نصب و دیتابیس/کاربر می‌سازد
#   ۲. باینری را می‌سازد (از سورس) یا از ریلیز دانلود می‌کند
#   ۳. کلید امنیتی تولید و فایل تنظیمات را با دسترسی ۶۰۰ می‌نویسد
#   ۴. مهاجرت‌های دیتابیس را اجرا می‌کند
#   ۵. سرویس systemd را نصب و فعال می‌کند
#   ۶. اگر دامنه بدهید، Caddy و SSL خودکار را تنظیم می‌کند
#
# تکرارپذیر است: اجرای دوباره چیزی را خراب نمی‌کند.
# ---------------------------------------------------------------
set -euo pipefail

APP="omegaform"
GITHUB_REPO="${GITHUB_REPO:-MISIIM/testCreate}"
BRANCH="${BRANCH:-arena/d817e28c-testcreate}"

DOMAIN=""
ACME_EMAIL=""
DB_NAME="omegaform"
DB_USER="omegaform"
DB_PASS=""
PORT="8080"
SOURCE_DIR=""
DIRECTORY="/opt/omegaform"
CONFIG_DIR="/etc/omegaform"
DATA_DIR="/var/lib/omegaform"
SERVICE_USER="omegaform"
NO_CADDY=0
DRY_RUN=0
BIN_SRC=""

C_RESET=$'\033[0m'; C_DIM=$'\033[2m'; C_RED=$'\033[31m'
C_GRN=$'\033[32m'; C_YEL=$'\033[33m'; C_BLU=$'\033[34m'; C_BLD=$'\033[1m'

step() { printf "\n%s▸ %s%s\n" "${C_BLU}${C_BLD}" "$*" "${C_RESET}"; }
ok()   { printf "  %s✓%s %s\n" "$C_GRN" "$C_RESET" "$*"; }
warn() { printf "  %s!%s %s\n" "$C_YEL" "$C_RESET" "$*"; }
die()  { printf "\n%s✗ %s%s\n\n" "$C_RED" "$*" "$C_RESET" >&2; exit 1; }

# run: اجرای دستور با پشتیبانی از --dry-run
run() {
  if [ "$DRY_RUN" = "1" ]; then
    printf "  %s$ %s%s\n" "$C_DIM" "$*" "$C_RESET"
    return 0
  fi
  "$@"
}

usage() {
  cat <<EOF
${C_BLD}OmegaForm installer${C_RESET}

  sudo bash install.sh [گزینه‌ها]

گزینه‌ها:
  --domain <d>       دامنه (برای SSL خودکار با Caddy)، مثلاً exam.example.com
  --email <e>        ایمیل برای Let's Encrypt (با --domain لازم است)
  --port <n>         پورت داخلی برنامه (پیش‌فرض ۸۰۸۰)
  --db-name <n>      نام دیتابیس (پیش‌فرض omegaform)
  --db-user <u>      کاربر دیتابیس (پیش‌فرض omegaform)
  --db-pass <p>      رمز دیتابیس (پیش‌فرض: تولید تصادفی)
  --source <dir>     ساخت از سورس در این مسیر (پیش‌فرض: همین پوشه اسکریپت)
  --binary <path>    استفاده از باینری آماده
  --no-caddy         بدون نصب/تنظیم Caddy
  --dry-run          فقط نمایش دستورات، بدون اجرا
  -h, --help         همین پیام

مثال:
  sudo bash install.sh --domain exam.mysite.ir --email me@mysite.ir
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --domain)   DOMAIN="${2:-}"; shift 2 ;;
    --email)    ACME_EMAIL="${2:-}"; shift 2 ;;
    --port)     PORT="${2:-}"; shift 2 ;;
    --db-name)  DB_NAME="${2:-}"; shift 2 ;;
    --db-user)  DB_USER="${2:-}"; shift 2 ;;
    --db-pass)  DB_PASS="${2:-}"; shift 2 ;;
    --source)   SOURCE_DIR="${2:-}"; shift 2 ;;
    --binary)   BIN_SRC="${2:-}"; shift 2 ;;
    --no-caddy) NO_CADDY=1; shift ;;
    --dry-run)  DRY_RUN=1; shift ;;
    -h|--help)  usage; exit 0 ;;
    *) die "گزینه ناشناخته: $1" ;;
  esac
done

# ---------------------------------------------------------------
# ۰) پیش‌نیازها
# ---------------------------------------------------------------
if [ "$DRY_RUN" = "0" ] && [ "$(id -u)" != "0" ]; then
  die "این اسکریپت باید با sudo اجرا شود."
fi

if [ -z "$DB_PASS" ]; then
  DB_PASS="$(openssl rand -hex 16 2>/dev/null || head -c 32 /dev/urandom | base64 | tr -dc 'a-zA-Z0-9' | head -c 32)"
fi

echo
printf "%s  OmegaForm — نصب‌کننده%s\n" "$C_BLD" "$C_RESET"
printf "%s  سامانه برگزاری آزمون آنلاین%s\n" "$C_DIM" "$C_RESET"

# ---------------------------------------------------------------
# ۱) سیستم‌عامل و بسته‌ها
# ---------------------------------------------------------------
step "بررسی سیستم‌عامل و نصب پیش‌نیازها"

if [ ! -r /etc/os-release ]; then
  die "سیستم‌عامل شناسایی نشد. Ubuntu 22.04+ یا Debian 12+ لازم است."
fi
# shellcheck disable=SC1091
. /etc/os-release
case "${ID:-}" in
  ubuntu|debian) ok "سیستم‌عامل: ${PRETTY_NAME:-$ID}" ;;
  *) die "این نصب‌کننده برای Ubuntu/Debian نوشته شده. برای توزیع دیگر، از روش داکر استفاده کنید." ;;
esac

if [ "$DRY_RUN" = "0" ]; then
  export DEBIAN_FRONTEND=noninteractive
  run apt-get update -qq
  run apt-get install -y -qq --no-install-recommends \
    ca-certificates curl tar openssl postgresql postgresql-contrib >/dev/null
  ok "بسته‌ها نصب شدند"
else
  run apt-get install -y postgresql
fi

# ---------------------------------------------------------------
# ۲) کاربر و مسیرها
# ---------------------------------------------------------------
step "ساخت کاربر و مسیرها"

if [ "$DRY_RUN" = "0" ] && id "$SERVICE_USER" >/dev/null 2>&1; then
  ok "کاربر $SERVICE_USER از قبل وجود دارد"
else
  run useradd --system --shell /usr/sbin/nologin --home "$DATA_DIR" --create-home "$SERVICE_USER"
  ok "کاربر سیستمی $SERVICE_USER ساخته شد"
fi

for d in "$DIRECTORY" "$CONFIG_DIR" "$DATA_DIR/media"; do
  run install -d -o "$SERVICE_USER" -g "$SERVICE_USER" -m 0750 "$d"
done
ok "مسیرها آماده‌اند"

# ---------------------------------------------------------------
# ۳) PostgreSQL و دیتابیس
# ---------------------------------------------------------------
step "راه‌اندازی PostgreSQL"

run systemctl enable --now postgresql >/dev/null 2>&1 || true

if [ "$DRY_RUN" = "0" ]; then
  for _ in $(seq 1 30); do
    sudo -u postgres pg_isready -q && break
    sleep 1
  done
  sudo -u postgres pg_isready -q || die "PostgreSQL بالا نیامد"
fi
ok "PostgreSQL فعال است"

# ساخت نقش و دیتابیس — idempotent
if [ "$DRY_RUN" = "0" ]; then
  sudo -u postgres psql -v ON_ERROR_STOP=1 -q <<SQL
DO \$\$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '${DB_USER}') THEN
    CREATE ROLE ${DB_USER} LOGIN PASSWORD '${DB_PASS}';
  ELSE
    ALTER ROLE ${DB_USER} WITH LOGIN PASSWORD '${DB_PASS}';
  END IF;
END
\$\$;
SQL
  if ! sudo -u postgres psql -tAc "SELECT 1 FROM pg_database WHERE datname='${DB_NAME}'" | grep -q 1; then
    sudo -u postgres createdb -O "${DB_USER}" "${DB_NAME}"
  fi
  ok "دیتابیس «${DB_NAME}» و کاربر «${DB_USER}» آماده‌اند"
else
  run sudo -u postgres createdb "$DB_NAME"
fi

# ---------------------------------------------------------------
# ۴) باینری
# ---------------------------------------------------------------
step "آماده‌سازی باینری"

if [ -n "$BIN_SRC" ]; then
  [ -f "$BIN_SRC" ] || die "باینری پیدا نشد: $BIN_SRC"
  run install -m 0755 "$BIN_SRC" "$DIRECTORY/$APP"
  ok "باینری از $BIN_SRC نصب شد"
elif [ -z "$SOURCE_DIR" ] && [ -f "$(dirname "$0")/go.mod" ]; then
  SOURCE_DIR="$(cd "$(dirname "$0")" && pwd)"
fi

if [ ! -x "$DIRECTORY/$APP" ]; then
  if [ -z "$SOURCE_DIR" ]; then
    warn "سورس پیدا نشد؛ تلاش برای دانلود از ریلیز گیت‌هاب"
    ARCH="$(uname -m)"; case "$ARCH" in x86_64) ARCH=amd64 ;; aarch64) ARCH=arm64 ;; esac
    URL="https://github.com/${GITHUB_REPO}/releases/latest/download/${APP}-linux-${ARCH}.tar.gz"
    TMP="$(mktemp -d)"
    if run curl -fsSL "$URL" -o "$TMP/app.tgz"; then
      run tar -xzf "$TMP/app.tgz" -C "$TMP"
      run install -m 0755 "$TMP/$APP" "$DIRECTORY/$APP"
      ok "باینری از ریلیز نصب شد"
    else
      die "دانلود باینری ناموفق بود. مخزن را کلون کنید و با --source اجرا کنید."
    fi
  else
    [ -f "$SOURCE_DIR/go.mod" ] || die "مسیر سورس معتبر نیست: $SOURCE_DIR"
    if ! command -v go >/dev/null 2>&1; then
      warn "Go نصب نیست؛ نصب می‌شود (ممکن است چند دقیقه طول بکشد)"
      run apt-get install -y -qq golang-go >/dev/null
    fi
    if [ "$DRY_RUN" = "0" ]; then
      command -v go >/dev/null 2>&1 || die "Go نصب نشد. دستی نصب کنید: apt install golang-go"
    fi
    VERSION_STR="$(git -C "$SOURCE_DIR" describe --tags --always --dirty 2>/dev/null || echo dev)"
    ( cd "$SOURCE_DIR" && run go build -mod=vendor -trimpath \
        -ldflags "-s -w -X main.version=${VERSION_STR}" -o "$DIRECTORY/$APP" ./cmd/server )
    ok "باینری از سورس ساخته شد ($VERSION_STR)"
  fi
else
  ok "باینری از قبل نصب است"
fi

# ---------------------------------------------------------------
# ۵) تنظیمات
# ---------------------------------------------------------------
step "نوشتن فایل تنظیمات"

ENV_FILE="$CONFIG_DIR/env"
if [ "$DRY_RUN" = "0" ] && [ -f "$ENV_FILE" ]; then
  # تنظیمات موجود را بازنویسی نمی‌کنیم؛ فقط رمز دیتابیس هم‌گام می‌شود.
  if grep -q '^DATABASE_URL=' "$ENV_FILE"; then
    sed -i "s|^DATABASE_URL=.*|DATABASE_URL=postgres://${DB_USER}:${DB_PASS}@127.0.0.1:5432/${DB_NAME}?sslmode=disable|" "$ENV_FILE"
  fi
  if ! grep -q '^DB_SET_ROLE=' "$ENV_FILE"; then
    echo "DB_SET_ROLE=exam_app" >> "$ENV_FILE"
  fi
  if ! grep -q '^AUTO_ROLES=' "$ENV_FILE"; then
    echo "AUTO_ROLES=false" >> "$ENV_FILE"
  fi
  ok "تنظیمات موجود به‌روز شد (کلید امنیتی دست‌نخورده ماند)"
else
  APP_SECRET="$(openssl rand -hex 32)"
  BASE_URL="http://localhost:${PORT}"
  [ -n "$DOMAIN" ] && BASE_URL="https://${DOMAIN}"

  run tee "$ENV_FILE" >/dev/null <<EOF
# OmegaForm — تولیدشده توسط install.sh
APP_ENV=production
APP_ADDR=127.0.0.1:${PORT}
APP_BASE_URL=${BASE_URL}
APP_SECRET=${APP_SECRET}
DATABASE_URL=postgres://${DB_USER}:${DB_PASS}@127.0.0.1:5432/${DB_NAME}?sslmode=disable

# اپ با کاربر مالک وصل می‌شود تا مهاجرت‌ها را اجرا کند، ولی هر تراکنش را
# به نقش محدود exam_app سوییچ می‌کند تا Row Level Security واقعاً اعمال شود.
DB_SET_ROLE=exam_app
# نقش‌ها را نصب‌کننده با کاربر postgres می‌سازد (کاربر اپ مجوز CREATE ROLE ندارد)
AUTO_ROLES=false

DB_MAX_OPEN=12
DB_MAX_IDLE=4

TRUST_PROXY=true
LOG_FORMAT=json
EOF
  run chown root:"$SERVICE_USER" "$ENV_FILE"
  run chmod 0640 "$ENV_FILE"
  ok "تنظیمات نوشته شد: $ENV_FILE"
fi

# ---------------------------------------------------------------
# ۶) مهاجرت
# ---------------------------------------------------------------
# ۶) مهاجرت و نقش‌های دیتابیس
# ---------------------------------------------------------------
step "اجرای مهاجرت‌های دیتابیس و تنظیم نقش‌ها"

if [ "$DRY_RUN" = "0" ]; then
  set -a
  # shellcheck disable=SC1090
  . "$ENV_FILE"
  set +a
  if "$DIRECTORY/$APP" -migrate; then
    ok "ساختار دیتابیس به‌روز است"
  else
    die "مهاجرت ناموفق بود. لاگ بالا را ببینید."
  fi

  # نقش‌ها باید با کاربر مدیر ساخته شوند؛ کاربر اپ مجوز CREATE ROLE ندارد.
  if sudo -u postgres psql -v ON_ERROR_STOP=1 -q -d "$DB_NAME" >/dev/null <<SQL
DO \$\$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'exam_owner') THEN
    CREATE ROLE exam_owner NOLOGIN;
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'exam_app') THEN
    CREATE ROLE exam_app LOGIN NOBYPASSRLS;
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'exam_admin') THEN
    CREATE ROLE exam_admin LOGIN BYPASSRLS;
  END IF;
END
\$\$;

GRANT exam_app TO ${DB_USER};
GRANT USAGE ON SCHEMA public TO exam_app, exam_admin;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO exam_app;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO exam_app;
GRANT SELECT ON ALL TABLES IN SCHEMA public TO exam_admin;
SQL
  then
    ok "نقش exam_app ساخته شد و دسترسی‌ها تنظیم شدند"
  else
    warn "تنظیم نقش‌ها ناموفق بود — برنامه اجرا می‌شود ولی جداسازی داده تضمین نمی‌شود!"
  fi
else
  run "$DIRECTORY/$APP" -migrate
fi

# ---------------------------------------------------------------
# ۷) سرویس systemd
# ---------------------------------------------------------------
step "نصب سرویس systemd"

SERVICE_FILE="/etc/systemd/system/${APP}.service"
run tee "$SERVICE_FILE" >/dev/null <<EOF
[Unit]
Description=OmegaForm — آزمون آنلاین
Documentation=https://github.com/${GITHUB_REPO}
After=network-online.target postgresql.service
Wants=network-online.target

[Service]
Type=exec
User=${SERVICE_USER}
Group=${SERVICE_USER}
EnvironmentFile=${ENV_FILE}
Environment=GOMEMLIMIT=1GiB
WorkingDirectory=${DATA_DIR}
ExecStart=${DIRECTORY}/${APP}
Restart=always
RestartSec=1
TimeoutStopSec=25

# سخت‌سازی
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
PrivateDevices=true
ProtectKernelTunables=true
ProtectControlGroups=true
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
ReadWritePaths=${DATA_DIR}
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF

run systemctl daemon-reload
run systemctl enable "$APP" >/dev/null 2>&1 || true
run systemctl restart "$APP"
ok "سرویس ${APP} فعال شد"

# ---------------------------------------------------------------
# ۸) Caddy و SSL
# ---------------------------------------------------------------
if [ "$NO_CADDY" = "0" ] && [ -n "$DOMAIN" ]; then
  step "تنظیم Caddy و SSL برای $DOMAIN"

  case "$DOMAIN" in
    *example.com*|*example.ir*|*example.org*|localhost|127.*)
      warn "دامنه «$DOMAIN» واقعی نیست؛ SSL گرفته نمی‌شود."
      warn "بعداً با دامنه واقعی دوباره اجرا کن: bash install.sh --domain <دامنه> --email <ایمیل>"
      NO_CADDY=1
      ;;
  esac

  if [ "$NO_CADDY" = "0" ] && ! command -v caddy >/dev/null 2>&1 && [ "$DRY_RUN" = "0" ]; then
    apt-get install -y -qq debian-keyring debian-archive-keyring apt-transport-https gnupg >/dev/null 2>&1 || true

    # کلید باید dearmor شود، وگرنه apt آن را نمی‌شناسد (NO_PUBKEY).
    if curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/gpg.key' \
         | gpg --dearmor --yes -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg 2>/dev/null \
       && curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt' \
            -o /etc/apt/sources.list.d/caddy-stable.list \
       && apt-get update -qq >/dev/null 2>&1 \
       && apt-get install -y -qq caddy >/dev/null 2>&1; then
      ok "Caddy نصب شد"
    else
      warn "نصب Caddy ناموفق بود؛ نصب ادامه می‌یابد (Caddy اختیاری است)."
      rm -f /etc/apt/sources.list.d/caddy-stable.list /usr/share/keyrings/caddy-stable-archive-keyring.gpg
      apt-get update -qq >/dev/null 2>&1 || true
      NO_CADDY=1
    fi
  fi

  if [ "$NO_CADDY" = "0" ]; then
    [ -n "$ACME_EMAIL" ] || warn "بهتر است --email هم بدهید (برای Let's Encrypt)"

    run tee /etc/caddy/Caddyfile >/dev/null <<EOF
{
    email ${ACME_EMAIL}
}

${DOMAIN} {
    encode zstd gzip

    header {
        Strict-Transport-Security "max-age=31536000; includeSubDomains"
        X-Content-Type-Options nosniff
        Referrer-Policy strict-origin-when-cross-origin
        -Server
    }

    @sse path /dashboard/exams/*/live /superadmin/monitor/*
    reverse_proxy @sse 127.0.0.1:${PORT} {
        flush_interval -1
    }

    reverse_proxy 127.0.0.1:${PORT} {
        flush_interval 5s
    }
}
EOF

    run systemctl enable caddy >/dev/null 2>&1 || true
    systemctl reload caddy 2>/dev/null || systemctl restart caddy 2>/dev/null || true
    ok "Caddy تنظیم شد — گواهی SSL خودکار گرفته می‌شود"
  fi
fi

# ---------------------------------------------------------------
step "بررسی سلامت سرویس"

if [ "$DRY_RUN" = "0" ]; then
  HEALTHY=0
  for _ in $(seq 1 20); do
    if curl -fsS "http://127.0.0.1:${PORT}/healthz" >/dev/null 2>&1; then HEALTHY=1; break; fi
    sleep 1
  done
  if [ "$HEALTHY" = "1" ]; then
    ok "سرویس پاسخ می‌دهد"
  else
    warn "سرویس پاسخ نداد. لاگ را ببینید:  journalctl -u ${APP} -n 50 --no-pager"
  fi
fi

# ---------------------------------------------------------------
# خلاصه
# ---------------------------------------------------------------
echo
printf "%s  نصب کامل شد%s\n" "${C_GRN}${C_BLD}" "$C_RESET"
echo
if [ -n "$DOMAIN" ]; then
  printf "  آدرس:        %shttps://%s%s\n" "$C_BLD" "$DOMAIN" "$C_RESET"
else
  printf "  آدرس:        %shttp://<IP-سرور>:%s%s  (پورت روی 127.0.0.1 است؛ برای دسترسی عمومی Caddy لازم است)\n" "$C_BLD" "$PORT" "$C_RESET"
fi
printf "  تنظیمات:     %s\n" "$ENV_FILE"
printf "  دیتابیس:     %s@127.0.0.1:5432/%s\n" "$DB_USER" "$DB_NAME"
echo
printf "  %sدستورهای روزمره:%s\n" "$C_BLD" "$C_RESET"
printf "    وضعیت:   systemctl status %s\n" "$APP"
printf "    لاگ زنده: journalctl -u %s -f\n" "$APP"
printf "    ری‌استارت: systemctl restart %s\n" "$APP"
printf "    به‌روزرسانی: sudo bash install.sh --source <مسیر-جدید>%s\n" ""
echo
printf "  %sرمز دیتابیس (در فایل تنظیمات ذخیره شده):%s %s\n" "$C_YEL" "$C_RESET" "$DB_PASS"
echo
