#!/usr/bin/env bash
#
# OmegaForm — نصب‌کننده تک‌دستوری
# ---------------------------------------------------------------
#   نصب اول:  sudo bash install.sh --domain exam.example.com --email you@example.com
#   به‌روزرسانی: sudo bash install.sh --update        ← چند ثانیه، بدون apt و بدون پرسش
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
set -Eeuo pipefail
trap 'on_error "$LINENO" "$BASH_COMMAND"' ERR

APP="omegaform"
GITHUB_REPO="${GITHUB_REPO:-MISIIM/testCreate}"

DOMAIN=""
ACME_EMAIL=""
ADMIN_PHONE=""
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
DOCTOR=0
APT_BROKEN=0
NO_FIREWALL=0
BIN_SRC=""
SET_ADMIN_PASSWORD=0
FORCE_PASSWORD=0
UPDATE=0
STATUS=0

C_RESET=$'\033[0m'; C_DIM=$'\033[2m'; C_RED=$'\033[31m'
C_GRN=$'\033[32m'; C_YEL=$'\033[33m'; C_BLU=$'\033[34m'; C_BLD=$'\033[1m'

on_error() {
  local code=$?
  printf "\n%s✗ خطا در خط %s%s\n  دستور: %s\n  کد خروج: %s\n" \
    "$C_RED" "$1" "$C_RESET" "$2" "$code" >&2
  printf "  %sاین خروجی را برای پشتیبانی بفرست.%s\n\n" "$C_DIM" "$C_RESET" >&2
  exit "$code"
}

step() { printf "\n%s▸ %s%s\n" "${C_BLU}${C_BLD}" "$*" "${C_RESET}"; }
ok()   { printf "  %s✓%s %s\n" "$C_GRN" "$C_RESET" "$*"; }
warn() { printf "  %s!%s %s\n" "$C_YEL" "$C_RESET" "$*"; }
die()  { printf "\n%s✗ %s%s\n\n" "$C_RED" "$*" "$C_RESET" >&2; exit 1; }

# ---------------------------------------------------------------
#  Go: حداقل نسخه لازم
# ---------------------------------------------------------------
# go.mod نیاز به Go 1.22 دارد و کد از r.PathValue استفاده می‌کند که در
# net/http قدیمی نیست. golang-go در apt:
#   Debian 12 → 1.19 ❌   Ubuntu 22.04 → 1.18 ❌   Ubuntu 24.04 → 1.22 ✅
# پس نسخهٔ apt به‌تنهایی کافی نیست؛ در این حالت باینری رسمی Go نصب می‌شود.
GO_MIN="1.22"
# نسخه‌ای که در صورت قدیمی بودن Go سیستم نصب می‌شود. می‌توان با
# GO_INSTALL_VERSION=1.24.0 sudo bash install.sh عوضش کرد.
GO_INSTALL_VERSION="${GO_INSTALL_VERSION:-1.23.4}"
GO_DIR="/usr/local/go"

# نسخهٔ نصب‌شده را به شکل قابل مقایسه چاپ می‌کند (مثلاً 1.23)؛ خالی = هیچ.
go_version_now() {
  command -v go >/dev/null 2>&1 || return 0
  go version 2>/dev/null | sed -n 's/^go version go\([0-9]*\.[0-9]*\).*/\1/p'
}

# آیا نسخهٔ نصب‌شده ≥ GO_MIN است؟
go_ok() {
  local v; v="$(go_version_now)"
  [ -n "$v" ] || return 1
  local vmaj="${v%%.*}" vmin="${v##*.}"
  local rmaj="${GO_MIN%%.*}" rmin="${GO_MIN##*.}"
  # هر سه باید عدد باشند؛ وگرنه مقایسه در bash خطا می‌دهد.
  case "$vmaj" in ''|*[!0-9]*) return 1 ;; esac
  case "$vmin" in ''|*[!0-9]*) return 1 ;; esac
  case "$rmaj" in ''|*[!0-9]*) return 1 ;; esac
  case "$rmin" in ''|*[!0-9]*) return 1 ;; esac
  [ "$vmaj" -gt "$rmaj" ] && return 0
  [ "$vmaj" -eq "$rmaj" ] && [ "$vmin" -ge "$rmin" ] && return 0
  return 1
}

# Go ≥ GO_MIN را تضمین می‌کند: apt را امتحان می‌کند، بعد باینری رسمی.
ensure_go_toolchain() {
  if go_ok; then
    ok "Go $(go_version_now) موجود است"
    return 0
  fi

  local have; have="$(go_version_now)"
  if [ -n "$have" ]; then
    warn "Go $have قدیمی است (حداقل ${GO_MIN} لازم است)؛ نسخهٔ رسمی نصب می‌شود"
  else
    warn "Go نصب نیست؛ نصب می‌شود"
  fi

  # ۱) اگر توزیع نسخهٔ کافی دارد، همان ارجح است (مدیریت‌شده با apt).
  if [ "$DRY_RUN" = "0" ]; then
    apt-get install -y -qq golang-go >/dev/null 2>&1 || true
    if go_ok; then
      ok "Go $(go_version_now) از apt نصب شد"
      return 0
    fi
  fi

  # ۲) باینری رسمی از go.dev (تنها منبعی که همیشه آخرین نسخه را دارد).
  local arch tarball url
  case "$(uname -m)" in
    x86_64|amd64)  arch="amd64" ;;
    aarch64|arm64) arch="arm64" ;;
    armv7l)        arch="armv6l" ;;
    *) die "معماری پشتیبانی‌نشده برای Go: $(uname -m)" ;;
  esac
  tarball="go${GO_INSTALL_VERSION}.linux-${arch}.tar.gz"
  url="https://go.dev/dl/${tarball}"

  step "نصب Go ${GO_INSTALL_VERSION} از go.dev"
  if [ "$DRY_RUN" = "1" ]; then
    printf '  %s·%s curl -fsSL %s | tar -xz -C /usr/local\n' "$C_DIM" "$C_RESET" "$url"
    return 0
  fi

  local tmp; tmp="$(mktemp -d)"
  if ! curl -fsSL --max-time 300 -o "$tmp/$tarball" "$url"; then
    rm -rf "$tmp"
    die "دانلود Go ناموفق بود (${url}).
   اگر سرور به go.dev دسترسی ندارد، یکی از این دو را انجام بده:
     الف) باینری را از جای دیگر روی سرور بگذار و بگو: --binary /path/to/omegaform
     ب)  sudo bash install.sh --binary ...  (بدون نیاز به Go)"
  fi

  # اگر /usr/local/go از قبل هست، کنارش نگه می‌داریم تا اگر کپی شکست بخورد.
  local backup=""
  if [ -d "$GO_DIR" ]; then
    backup="${GO_DIR}.old.$$"
    mv "$GO_DIR" "$backup" || die "جابه‌جایی /usr/local/go ناموفق بود"
  fi
  rm -rf "$GO_DIR"
  if ! tar -xzf "$tmp/$tarball" -C /usr/local; then
    rm -rf "$tmp"
    [ -n "$backup" ] && mv "$backup" "$GO_DIR"
    die "باز کردن آرشیو Go ناموفق بود"
  fi
  rm -rf "$tmp" "$backup"

  # مسیر و PATH برای همین اسکریپت و برای شل‌های بعدی کاربر.
  export PATH="$GO_DIR/bin:$PATH"
  hash -r 2>/dev/null || true

  if ! go_ok; then
    die "Go نصب شد ولی نسخهٔ درست دیده نمی‌شود (PATH؟). مقدار فعلی: $(go_version_now)"
  fi
  ok "Go $(go_version_now) نصب شد"
}

build_version() {
  local src="$1" ver
  ver="$(head -1 "$src/VERSION" 2>/dev/null | tr -d ' \r\n')"
  [ -n "$ver" ] || ver="0.0.0"
  echo "$ver"
}
build_commit() {
  local src="$1"
  git -C "$src" rev-parse --short HEAD 2>/dev/null || echo local
}
ldflags_for() {
  local src="$1"
  echo "-s -w -X main.version=$(build_version "$src") -X main.commit=$(build_commit "$src") -X main.buildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
}

# یکدست‌سازی شماره موبایل: ارقام فارسی، فاصله/خط تیره و پیش‌شماره‌های
# +98، 0098، 98 و قالب ۹ رقمی بدون صفر را به شکل 09xxxxxxxxx درمی‌آورد.
norm_phone() {
  printf '%s' "${1:-}" |
    sed -e 's/۰/0/g; s/۱/1/g; s/۲/2/g; s/۳/3/g; s/۴/4/g' \
        -e 's/۵/5/g; s/۶/6/g; s/۷/7/g; s/۸/8/g; s/۹/9/g' \
        -e 's/[^0-9]//g' |
    awk '{ p=$0
           if (substr(p,1,4)=="0098") p = "0" substr(p,5)
           else if (substr(p,1,2)=="98" && length(p)==12) p = "0" substr(p,3)
           else if (substr(p,1,1)=="9" && length(p)==10) p = "0" p
           print p }'
}

# شماره موبایل ایران: ۱۱ رقم که با 09 شروع شود.
valid_phone() { printf '%s' "${1:-}" | grep -qE '^09[0-9]{9}$'; }

# run: اجرای دستور با پشتیبانی از --dry-run
run() {
  if [ "$DRY_RUN" = "1" ]; then
    printf "  %s$ %s%s\n" "$C_DIM" "$*" "$C_RESET"
    return 0
  fi
  "$@"
}

# ---------------------------------------------------------------
# توابع کمکی: مخازن، فایروال، DNS
# ---------------------------------------------------------------

# پاک‌سازی مخازن خراب شناخته‌شده (مثل کلید GPG ناقص Caddy)
cleanup_broken_repos() {
  local removed=0
  if [ -f /etc/apt/sources.list.d/caddy-stable.list ] && \
     [ ! -s /usr/share/keyrings/caddy-stable-archive-keyring.gpg ]; then
    rm -f /etc/apt/sources.list.d/caddy-stable.list
    removed=1
  fi
  if [ -f /etc/apt/sources.list.d/caddy-stable.list ] && \
     ! gpg --no-default-keyring --keyring /usr/share/keyrings/caddy-stable-archive-keyring.gpg \
         --list-keys >/dev/null 2>&1; then
    rm -f /etc/apt/sources.list.d/caddy-stable.list /usr/share/keyrings/caddy-stable-archive-keyring.gpg
    removed=1
  fi
  if [ "$removed" = "1" ]; then
    ok "مخزن خراب Caddy پاک شد"
  fi
  return 0
}

# تغییر میرور اوبونتو به یک آدرس دیگر (هم http و هم https)
switch_ubuntu_mirror() {
  local base="$1"
  for f in /etc/apt/sources.list.d/ubuntu.sources /etc/apt/sources.list; do
    [ -f "$f" ] || continue
    sed -i "s|http://[a-z0-9.]*archive.ubuntu.com/ubuntu|${base}|g; \
            s|https://[a-z0-9.]*archive.ubuntu.com/ubuntu|${base}|g; \
            s|http://security.ubuntu.com/ubuntu|${base}|g; \
            s|https://security.ubuntu.com/ubuntu|${base}|g" "$f"
  done
}

# تعمیر خودکار apt: از https و میرورهای ایران استفاده می‌کند تا کار کند
preflight_apt() {
  step "بررسی مخازن بسته‌ها"
  if [ "$DRY_RUN" = "1" ]; then
    run apt-get update -qq
    return 0
  fi

  cleanup_broken_repos

  if apt-get update -qq >/dev/null 2>&1; then
    ok "مخازن بسته‌ها سالم هستند"
    return 0
  fi

  warn "apt update ناموفق بود — تلاش برای تعمیر خودکار"

  # ۱) همان آدرس‌ها با HTTPS (پورت ۸۰ اغلب بسته است)
  switch_ubuntu_mirror "https://archive.ubuntu.com/ubuntu"
  if apt-get update -qq >/dev/null 2>&1; then
    ok "با HTTPS درست شد"
    return 0
  fi

  # ۲) میرورهای داخل ایران
  local m
  for m in https://mirror.arvancloud.ir/ubuntu \
           https://mirror.iranserver.com/ubuntu \
           https://ubuntu.pardisco.co/ubuntu; do
    switch_ubuntu_mirror "$m"
    apt-get update -qq >/dev/null 2>&1 && { ok "میرور ${m} جواب داد"; return 0; }
    warn "میرور ${m} جواب نداد"
  done

  warn "مخازن بسته‌ها تعمیر نشدند؛ نصب ادامه می‌یابد ولی ممکن است بسته‌ای نصب نشود."
  APT_BROKEN=1
  return 0
}

# تنظیم فایروال بدون خطر قطع SSH (پورت واقعی نشست فعلی را باز می‌کند)
configure_firewall() {
  if [ "$NO_FIREWALL" = "1" ]; then
    warn "تنظیم فایروال رد شد (--no-firewall)"
    return 0
  fi

  step "تنظیم فایروال"

  if [ "$DRY_RUN" = "0" ] && ! command -v ufw >/dev/null 2>&1; then
    if apt-get install -y -qq ufw >/dev/null 2>&1; then
      ok "ufw نصب شد"
    else
      warn "ufw نصب نشد؛ فایروال را از پنل ارائه‌دهنده تنظیم کن."
      return 0
    fi
  fi

  # پورت SSH: اول از نشست فعلی، بعد از تنظیمات sshd
  local ssh_port=""
  if [ -n "${SSH_CONNECTION:-}" ]; then
    ssh_port="$(echo "$SSH_CONNECTION" | awk '{print $4}')"
  fi
  if [ -z "$ssh_port" ] && command -v sshd >/dev/null 2>&1; then
    ssh_port="$(sshd -T 2>/dev/null | awk '/^port /{print $2; exit}')"
  fi
  if [ -z "$ssh_port" ]; then
    ssh_port="$(awk '/^[[:space:]]*Port[[:space:]]+[0-9]+/{print $2; exit}' /etc/ssh/sshd_config 2>/dev/null)"
  fi
  [ -z "$ssh_port" ] && ssh_port=22

  run ufw default deny incoming >/dev/null 2>&1 || true
  run ufw default allow outgoing >/dev/null 2>&1 || true
  run ufw allow "${ssh_port}/tcp" >/dev/null 2>&1 || true
  run ufw allow 80/tcp >/dev/null 2>&1 || true
  run ufw allow 443/tcp >/dev/null 2>&1 || true
  ok "پورت‌های ${ssh_port}، 80، 443 مجاز شدند"

  if [ "$DRY_RUN" = "0" ]; then
    if [ -n "${SSH_CONNECTION:-}" ]; then
      if ufw --force enable >/dev/null 2>&1; then
        ok "فایروال فعال شد"
      else
        warn "فعال‌سازی فایروال ناموفق بود"
      fi
    else
      warn "نشست SSH شناسایی نشد؛ قوانین اضافه شدند ولی فایروال فعال نشد."
      warn "برای فعال‌سازی دستی: ufw --force enable"
    fi
  fi
  return 0
}

# بررسی اینکه دامنه به این سرور اشاره می‌کند
check_dns() {
  if [ -z "$DOMAIN" ]; then
    return 0
  fi
  step "بررسی DNS دامنه"

  local domain_ip server_ip
  domain_ip="$(getent ahostsv4 "$DOMAIN" 2>/dev/null | awk '{print $1; exit}')"
  server_ip="$(curl -fsS --max-time 8 https://api.ipify.org 2>/dev/null || \
               curl -fsS --max-time 8 https://ifconfig.me 2>/dev/null || true)"

  if [ -z "$domain_ip" ]; then
    warn "دامنه ${DOMAIN} به هیچ IP‌ای اشاره نمی‌کند. رکورد A را تنظیم کن."
    return 0
  fi
  ok "دامنه ${DOMAIN} → ${domain_ip}"

  if [ -n "$server_ip" ] && [ "$domain_ip" != "$server_ip" ]; then
    warn "این سرور IP ${server_ip} دارد ولی دامنه به ${domain_ip} اشاره می‌کند."
    warn "تا این مغایرت رفع نشود، SSL صادر نمی‌شود."
  fi
  return 0
}

usage() {
  cat <<EOF
${C_BLD}OmegaForm installer${C_RESET}

  sudo bash install.sh [گزینه‌ها]

گزینه‌ها:
  --domain <d>       دامنه (برای SSL خودکار با Caddy)، مثلاً exam.example.com
  --email <e>        ایمیل برای Let's Encrypt (با --domain لازم است)
  --admin-phone <p>  شماره موبایل مدیر کل (با ورود این شماره، پنل /admin باز می‌شود)
  --port <n>         پورت داخلی برنامه (پیش‌فرض ۸۰۸۰)
  --db-name <n>      نام دیتابیس (پیش‌فرض omegaform)
  --db-user <u>      کاربر دیتابیس (پیش‌فرض omegaform)
  --db-pass <p>      رمز دیتابیس (پیش‌فرض: تولید تصادفی)
  --source <dir>     ساخت از سورس در این مسیر (پیش‌فرض: همین پوشه اسکریپت)
  --binary <path>    استفاده از باینری آماده
  --no-caddy         بدون نصب/تنظیم Caddy
  --doctor           عیب‌یابی و تعمیر خودکار نصب موجود
  --status           نمایش وضعیت سرویس و آخرین خطاها (برای عیب‌یابی) و خروج
  -u, --update       فقط به‌روزرسانی: pull + build + restart (چند ثانیه، بدون apt)
  --set-admin-password  تعیین رمز مدیر کل (اگر رمز دارد، دست‌نخورده می‌ماند) و خروج
  --force            همراه --set-admin-password: رمز را حتی اگر وجود دارد عوض کن
  --no-firewall      تنظیم فایروال انجام نشود
  --verbose          نمایش کامل دستورات (برای عیب‌یابی)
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
    --admin-phone) ADMIN_PHONE="${2:-}"; shift 2 ;;
    --port)     PORT="${2:-}"; shift 2 ;;
    --db-name)  DB_NAME="${2:-}"; shift 2 ;;
    --db-user)  DB_USER="${2:-}"; shift 2 ;;
    --db-pass)  DB_PASS="${2:-}"; shift 2 ;;
    --source)   SOURCE_DIR="${2:-}"; shift 2 ;;
    --binary)   BIN_SRC="${2:-}"; shift 2 ;;
    --no-caddy) NO_CADDY=1; shift ;;
    --dry-run)  DRY_RUN=1; shift ;;
    --doctor)   DOCTOR=1; shift ;;
    --verbose)  set -x; shift ;;
    --no-firewall) NO_FIREWALL=1; shift ;;
    --set-admin-password) SET_ADMIN_PASSWORD=1; shift ;;
    --force)    FORCE_PASSWORD=1; shift ;;
    -u|--update) UPDATE=1; shift ;;
    --status)   STATUS=1; shift ;;
    -h|--help)  usage; exit 0 ;;
    *) die "گزینه ناشناخته: $1" ;;
  esac
done

# شماره مدیر کل پیش از هر تغییری بررسی می‌شود تا مقدار خراب در env نوشته نشود.
if [ -n "$ADMIN_PHONE" ]; then
  RAW_PHONE="$ADMIN_PHONE"
  ADMIN_PHONE="$(norm_phone "$RAW_PHONE")"
  if ! valid_phone "$ADMIN_PHONE"; then
    die "شماره مدیر کل نامعتبر است: «${RAW_PHONE}»
   باید ۱۱ رقم و به شکل 09xxxxxxxxx باشد (مثال: 09121234567)."
  fi
  [ "$ADMIN_PHONE" != "$RAW_PHONE" ] && warn "شماره یکدست شد: ${RAW_PHONE} → ${ADMIN_PHONE}"
fi

# ---------------------------------------------------------------
#  حالت ویژه: گزارش وضعیت (بدون تغییر چیزی)
# ---------------------------------------------------------------
if [ "$STATUS" = "1" ]; then
  line() { printf '%s\n' "-------------------------------------------------------------"; }
  printf '\n%s  وضعیت OmegaForm%s\n' "$C_BLD" "$C_RESET"; line

  printf '%sسرویس‌ها%s\n' "$C_BLD" "$C_RESET"
  for svc in "$APP" caddy postgresql; do
    st="$(systemctl is-active "$svc" 2>/dev/null || true)"
    [ -z "$st" ] && st="نصب‌نشده"
    printf '  %-12s %s\n' "$svc" "$st"
  done
  line

  printf '%sپورت‌ها%s\n' "$C_BLD" "$C_RESET"
  ss -ltnp 2>/dev/null | grep -E ':80 |:443 |:'"$PORT"' ' || echo "  هیچ‌کدام از 80/443/${PORT} باز نیست"
  line

  printf '%sپاسخ محلی%s\n' "$C_BLD" "$C_RESET"
  CODE="$(curl -s -o /dev/null -m 3 -w '%{http_code}' "http://127.0.0.1:${PORT}/healthz" 2>/dev/null || true)"
  printf '  http://127.0.0.1:%s/healthz → %s\n' "$PORT" "${CODE:-بی‌پاسخ}"
  if [ -f "$CONFIG_DIR/env" ]; then
    D="$(grep -m1 '^APP_BASE_URL=' "$CONFIG_DIR/env" 2>/dev/null | cut -d= -f2- | tr -d '"' || true)"
    if [ -n "$D" ]; then
      printf '  %s → %s\n' "$D" \
        "$(curl -s -o /dev/null -m 8 -w '%{http_code}' "$D" 2>/dev/null || echo بی‌پاسخ)"
    fi
  fi
  line

  printf '%sمدیر کل (دسترسی /admin)%s\n' "$C_BLD" "$C_RESET"
  if [ -f "$CONFIG_DIR/env" ]; then
    SP="$(grep -m1 '^SUPER_ADMIN_PHONE=' "$CONFIG_DIR/env" 2>/dev/null | cut -d= -f2- || true)"
    SP="$(norm_phone "$SP")"
    if [ -z "$SP" ]; then
      echo "  تعیین نشده — بده: sudo bash install.sh --admin-phone 09xxxxxxxxx"
    elif valid_phone "$SP"; then
      echo "  ✓ ${SP}"
    else
      echo "  ✗ «${SP}» شماره موبایل معتبر نیست (۱۱ رقم و به شکل 09xxxxxxxxx لازم است)"
      echo "    با این مقدار هیچ‌کس نقش مدیر کل نمی‌گیرد و /admin «دسترسی ندارید» می‌دهد."
      echo "    رفع: sudo bash install.sh --admin-phone 09xxxxxxxxx"
      echo "    یا:  sudo sed -i 's|^SUPER_ADMIN_PHONE=.*|SUPER_ADMIN_PHONE=09xxxxxxxxx|' /etc/omegaform/env && sudo systemctl restart $APP"
    fi
  else
    echo "  فایل تنظیمات نیست: $CONFIG_DIR/env"
  fi
  line

  printf '%sنسخه نصب‌شده%s\n' "$C_BLD" "$C_RESET"
  if [ -x "$DIRECTORY/$APP" ]; then
    echo "  $("$DIRECTORY/$APP" -version 2>/dev/null || echo ناشناخته)"
  else
    echo "  باینری نیست: $DIRECTORY/$APP"
  fi
  line

  printf '%sمنطقه زمانی و فضا%s\n' "$C_BLD" "$C_RESET"
  printf '  زمان سرور: %s\n' "$(date '+%Y-%m-%d %H:%M:%S %Z')"
  df -h / | awk 'NR==2{printf "  دیسک ریشه: %s از %s آزاد (%s)\n",$4,$2,$5}'
  line

  printf '%sآخرین خطوط لاگ سرویس %s%s\n' "$C_BLD" "$APP" "$C_RESET"
  journalctl -u "$APP" -n 30 --no-pager -o cat 2>/dev/null || echo "  لاگی نیست"
  line

  printf '%sپیکربندی Caddy%s\n' "$C_BLD" "$C_RESET"
  if command -v caddy >/dev/null 2>&1 && [ -f /etc/caddy/Caddyfile ]; then
    if ERR="$(caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile 2>&1)"; then
      echo "  ✓ Caddyfile معتبر است"
    else
      echo "  ✗ Caddyfile نامعتبر است — Caddy هرگز بالا نمی‌آید (سایت از دسترس خارج می‌شود):"
      echo "$ERR" | tail -3 | sed 's/^/    /'
      echo "  رفع: sudo bash install.sh --domain <دامنه> --email <ایمیل>"
    fi
  else
    echo "  Caddy نصب نیست یا Caddyfile وجود ندارد"
  fi
  line

  printf '%sآخرین خطوط لاگ Caddy%s\n' "$C_BLD" "$C_RESET"
  journalctl -u caddy -n 15 --no-pager -o cat 2>/dev/null || echo "  لاگی نیست"
  line

  printf '%sتنظیمات (بدون نمایش رمزها)%s\n' "$C_BLD" "$C_RESET"
  if [ -f "$CONFIG_DIR/env" ]; then
    grep -vE '^(APP_SECRET|DATABASE_URL)=' "$CONFIG_DIR/env" || true
    grep -q '^APP_SECRET=' "$CONFIG_DIR/env" && echo "APP_SECRET=<مخفی، $(grep -m1 '^APP_SECRET=' "$CONFIG_DIR/env" | wc -c) بایت>"
    grep -m1 '^DATABASE_URL=' "$CONFIG_DIR/env" | sed -E 's#(://[^:]+:)[^@]*@#\1***@#' || true
  else
    echo "  فایل تنظیمات نیست: $CONFIG_DIR/env"
  fi
  line
  printf '\nاین خروجی را برای پشتیبانی بفرست.\n\n'
  exit 0
fi

# ---------------------------------------------------------------
#  حالت ویژه: به‌روزرسانی سریع (بدون apt، بدون پرسش، با بازگشت خودکار)
# ---------------------------------------------------------------
if [ "$UPDATE" = "1" ]; then
  [ "$(id -u)" = "0" ] || die "این اسکریپت باید با sudo اجرا شود."
  SRC="${SOURCE_DIR:-$(cd "$(dirname "${BASH_SOURCE[0]}")" 2>/dev/null && pwd)}"
  [ -f "$SRC/go.mod" ] || die "سورس پیدا نشد: ${SRC} (با --source مسیر مخزن را بده)"

  START_TS="$(date +%s)"
  # نسخه = فایل VERSION + هش کامیت کوتاه + زمان ساخت؛ با هر آپدیت عوض می‌شود.

restart_service() { systemctl restart "$APP" 2>/dev/null || warn "ری‌استارت سرویس ناموفق بود"; }
  healthy() {
    curl -fsS -m 2 -o /dev/null "http://127.0.0.1:${PORT}/healthz" 2>/dev/null
  }

  OLD_VER="n/a"
  [ -x "$DIRECTORY/$APP" ] && OLD_VER="$("$DIRECTORY/$APP" -version 2>/dev/null | awk '{print $2"-"$3}' | tr -d '()')"

  printf '\n%s  به‌روزرسانی OmegaForm%s  (نسخه فعلی: %s)\n\n' "$C_BLD" "$C_RESET" "$OLD_VER"

  step "گرفتن آخرین تغییرات"
  if [ -d "$SRC/.git" ]; then
    git -C "$SRC" pull --ff-only --quiet \
      || die "git pull نشد. اگر تغییر محلی داری: git -C $SRC status  ← یا: git stash"
    ok "سورس به‌روز است"
  else
    warn "مخزن گیت نیست؛ از همین فایل‌ها استفاده می‌شود"
  fi

  NEW_VER="$(build_version "$SRC")-$(build_commit "$SRC")"

  if [ "$NEW_VER" = "$OLD_VER" ] && [ -x "$DIRECTORY/$APP" ] && healthy; then
    ok "همین حالا روی نسخه ${NEW_VER} است؛ کاری لازم نبود (${SECONDS:-0}s)"
    exit 0
  fi

  step "ساخت باینری (${NEW_VER})"
  ensure_go_toolchain

  TMP_BIN="$(mktemp)"
  ( cd "$SRC" && go build -mod=vendor -trimpath \
      -ldflags "$(ldflags_for "$SRC")" -o "$TMP_BIN" ./cmd/server ) \
    || { rm -f "$TMP_BIN"; die "ساخت باینری ناموفق بود (خروجی خطای بالا)."; }
  ok "باینری ساخته شد"

  # نسخه قبلی نگه داشته می‌شود تا در صورت خرابی برگردیم.
  PREV=""
  if [ -x "$DIRECTORY/$APP" ]; then
    PREV="$DIRECTORY/.${APP}.previous"
    cp -p "$DIRECTORY/$APP" "$PREV"
  fi
  install -m 0755 "$TMP_BIN" "$DIRECTORY/$APP"
  rm -f "$TMP_BIN"

  step "ری‌استارت و بررسی سلامت"
  restart_service
  UP=0
  for _ in $(seq 1 40); do
    if healthy; then UP=1; break; fi
    sleep 0.25
  done

  if [ "$UP" = "1" ]; then
    ok "سالم است: نسخه ${OLD_VER} → ${NEW_VER} در $(( $(date +%s) - START_TS )) ثانیه"
    BASE_URL="$(grep -m1 '^APP_BASE_URL=' "$CONFIG_DIR/env" 2>/dev/null | cut -d= -f2- | tr -d '"' || true)"
    if [ -n "${BASE_URL:-}" ]; then
      printf '\n  %s  ←  همین حالا قابل استفاده است\n\n' "$BASE_URL"
    fi
    exit 0
  fi

  # سلامت برنگشت: بازگشت به نسخه قبلی تا سایت پایین نماند.
  printf '\n'
  warn "برنامه بالا نیامد؛ بازگشت به نسخه قبلی…"
  if [ -n "$PREV" ] && [ -f "$PREV" ]; then
    install -m 0755 "$PREV" "$DIRECTORY/$APP"
    restart_service
    sleep 2
    if healthy; then
      ok "نسخه قبلی (${OLD_VER}) دوباره فعال شد"
    else
      warn "نسخه قبلی هم بالا نیامد"
    fi
  fi
  printf '\n%sآخرین ۲۰ خط لاگ سرویس:%s\n' "$C_BLD" "$C_RESET"
  journalctl -u "$APP" -n 20 --no-pager -o cat 2>/dev/null || echo "  لاگی نیست"
  die "به‌روزرسانی انجام نشد. لاگ بالا را بفرست."
fi

# ---------------------------------------------------------------
#  حالت ویژه: تعیین رمز عبور مدیر کل
# ---------------------------------------------------------------
if [ "$SET_ADMIN_PASSWORD" = "1" ]; then
  [ "$(id -u)" = "0" ] || die "این اسکریپت باید با sudo اجرا شود."
  [ -x "$DIRECTORY/$APP" ] || die "برنامه نصب نشده است؛ ابتدا نصب را اجرا کن."
  [ -f "$CONFIG_DIR/env" ] || die "فایل تنظیمات پیدا نشد: $CONFIG_DIR/env"

  ENV_PHONE="$(grep -m1 '^SUPER_ADMIN_PHONE=' "$CONFIG_DIR/env" 2>/dev/null | cut -d= -f2- || true)"
  PHONE="${ADMIN_PHONE:-$ENV_PHONE}"

  printf '\n%s  تعیین رمز مدیر کل%s\n\n' "$C_BLD" "$C_RESET"

  # --- باینری نصب‌شده باید این پرچم را بشناسد ---
  # اگر از نسخه قدیمی باشد (مثلاً پیش از افزوده‌شدن -set-password)، اول از
  # سورس بازسازی می‌شود؛ وگرنه با «flag provided but not defined» شکست مي‌خورد.
  bin_supports_flag() {
    [ -x "$DIRECTORY/$APP" ] || return 1
    "$DIRECTORY/$APP" -h 2>&1 | grep -q -- "$1"
  }

  if ! bin_supports_flag '-set-password'; then
    SRC="${SOURCE_DIR:-$(cd "$(dirname "${BASH_SOURCE[0]}")" 2>/dev/null && pwd)}"
    printf '  %s!%s باینری نصب‌شده قدیمی است؛ از سورس بازسازی می‌شود…\n' "$C_YEL" "$C_RESET"
    [ -n "$SRC" ] && [ -f "$SRC/go.mod" ] || die "سورس پیدا نشد. مخزن را به‌روز کن: git pull"

    ensure_go_toolchain

    VER="$(build_version "$SRC")-$(build_commit "$SRC")"
    ( cd "$SRC" && go build -mod=vendor -trimpath \
        -ldflags "$(ldflags_for "$SRC")" -o "${DIRECTORY}/.${APP}.new" ./cmd/server ) \
      || die "بازسازی باینری ناموفق بود."
    install -m 0755 "${DIRECTORY}/.${APP}.new" "$DIRECTORY/$APP"
    rm -f "${DIRECTORY}/.${APP}.new"
    printf '  %s✓%s باینری بازسازی شد (%s)\n' "$C_GRN" "$C_RESET" "$VER"
  fi

  # فایل env را source نمی‌کنیم: اگر مقدارها کوتیشن نداشته باشند و کاراکتر
  # ویژه داشته باشند (مثل & در رشته اتصال)، source کردن کل فایل را می‌شکند.
  env_val() {
    grep -m1 "^$1=" "$CONFIG_DIR/env" 2>/dev/null | cut -d= -f2- \
      | sed -e 's/^"//' -e 's/"$//' -e "s/^'//" -e "s/'$//"
  }

  # اجرای باینری با همان تنظیمات سرویس (برای -has-password / -set-password)
  run_admin_cmd() {
    APP_ENV="$(env_val APP_ENV)" \
    APP_ADDR="$(env_val APP_ADDR)" \
    APP_SECRET="$(env_val APP_SECRET)" \
    DATABASE_URL="$(env_val DATABASE_URL)" \
    DB_SET_ROLE="$(env_val DB_SET_ROLE)" \
    AUTO_ROLES="$(env_val AUTO_ROLES)" \
    SUPER_ADMIN_PHONE="$(env_val SUPER_ADMIN_PHONE)" \
    LOG_FORMAT=text \
    "$DIRECTORY/$APP" "$@"
  }

  PHONE="$(norm_phone "$PHONE")"
  if [ -z "$PHONE" ] || ! valid_phone "$PHONE"; then
    PHONE_TYPED=0
    while :; do
      if [ "$PHONE_TYPED" = "1" ] || [ -z "$PHONE" ]; then
        read -r -p "  شماره موبایل مدیر کل: " _in || true
      else
        read -r -p "  شماره موبایل مدیر کل [${PHONE}]: " _in || true
      fi
      if [ -n "${_in:-}" ]; then PHONE="$(norm_phone "$_in")"; fi
      if [ -z "$PHONE" ]; then die "شماره را وارد کن."; fi
      if valid_phone "$PHONE"; then break; fi
      printf '  %s✗ شماره نامعتبر: «%s» — باید ۱۱ رقم و با 09 شروع شود (مثال: 09121234567)%s\n' \
        "$C_RED" "$PHONE" "$C_RESET" >&2
      PHONE_TYPED=1
    done
  fi

  # شماره در فایل تنظیمات ثبت می‌شود تا با ورود همان شماره پنل مدیر باز شود.
  if grep -q '^SUPER_ADMIN_PHONE=' "$CONFIG_DIR/env"; then
    sed -i "s|^SUPER_ADMIN_PHONE=.*|SUPER_ADMIN_PHONE=${PHONE}|" "$CONFIG_DIR/env"
  else
    echo "SUPER_ADMIN_PHONE=${PHONE}" >> "$CONFIG_DIR/env"
  fi

  # اگر این شماره از قبل رمز دارد، دیگر پرسیده نمی‌شود؛ همان رمز می‌ماند و
  # فقط نقش مدیر کل تأیید می‌شود. برای تغییر عمدی رمز: --force
  if [ "$FORCE_PASSWORD" != "1" ] && bin_supports_flag '-has-password'; then
    HAS_PW="$(run_admin_cmd -has-password "$PHONE" 2>/dev/null | tr -d '[:space:]' || true)"
    if [ "${HAS_PW:-}" = "yes" ]; then
      ok "شماره ${PHONE} از قبل رمز عبور دارد؛ همان رمز حفظ می‌شود."
      run_admin_cmd -ensure-admin "$PHONE" || die "تأیید نقش مدیر کل ناموفق بود."
      systemctl restart "$APP" 2>/dev/null || true
      printf '\n%s  ✓ آماده است%s\n  ورود: /login با شماره %s و همان رمز قبلی\n' \
        "$C_GRN" "$C_RESET" "$PHONE"
      printf '  برای تغییر رمز: %ssudo bash install.sh --set-admin-password --force%s\n\n' \
        "$C_DIM" "$C_RESET"
      exit 0
    fi
  fi

  read -r -s -p "  رمز جدید (حداقل ۸ کاراکتر): " PW || true
  echo
  read -r -s -p "  تکرار رمز: " PW2 || true
  echo
  if [ "${PW:-}" != "${PW2:-}" ]; then
    die "دو رمز یکسان نیستند."
  fi
  if [ "${#PW}" -lt 8 ]; then
    die "رمز باید حداقل ۸ کاراکتر باشد."
  fi

  # رمز از طریق متغیر محیطی به برنامه داده می‌شود تا در فهرست پردازه‌ها دیده نشود
  # و برنامهٔ مقصد لازم نباشد از stdin بخواند.
  OMEGAFORM_NEW_PASSWORD="$PW" run_admin_cmd -set-password "$PHONE"
  unset OMEGAFORM_NEW_PASSWORD

  systemctl restart "$APP" 2>/dev/null || true
  printf '\n%s  ✓ آماده است%s\n  ورود: https://<دامنه>/login با شماره %s\n\n' \
    "$C_GRN" "$C_RESET" "$PHONE"
  exit 0
fi

# ---------------------------------------------------------------
# ۰) پیش‌نیازها
# ---------------------------------------------------------------
if [ "$DRY_RUN" = "0" ] && [ "$(id -u)" != "0" ]; then
  die "این اسکریپت باید با sudo اجرا شود."
fi

# در حالت --doctor، اگر دامنه داده نشود از تنظیمات فعلی خوانده می‌شود
if [ -z "$DOMAIN" ] && [ "$DOCTOR" = "1" ] && [ -f "$CONFIG_DIR/env" ]; then
  _host="$(grep -m1 '^APP_BASE_URL=' "$CONFIG_DIR/env" 2>/dev/null | cut -d= -f2- | sed 's|https\?://||; s|/.*||; s|:.*||')"
  case "$_host" in
    ""|localhost|127.*) : ;;
    *)
      if getent ahostsv4 "$_host" >/dev/null 2>&1; then
        DOMAIN="$_host"
      else
        warn "دامنه ثبت‌شده در تنظیمات («${_host}») به هیچ IP‌ای اشاره نمی‌کند."
        warn "با --domain دامنه واقعی را مشخص کن."
      fi
      ;;
  esac
fi

# اگر نصب قبلی وجود دارد، همان رمز دیتابیس را نگه می‌داریم
if [ -z "$DB_PASS" ] && [ -f "$CONFIG_DIR/env" ]; then
  _url="$(grep -m1 '^DATABASE_URL=' "$CONFIG_DIR/env" 2>/dev/null | cut -d= -f2-)"
  if [ -n "$_url" ]; then
    DB_PASS="$(printf '%s' "$_url" | sed -n 's|^postgres://[^:]*:\([^@]*\)@.*|\1|p')"
  fi
fi

if [ -z "$DB_PASS" ]; then
  DB_PASS="$(openssl rand -hex 16 2>/dev/null || head -c 32 /dev/urandom | base64 | tr -dc 'a-zA-Z0-9' | head -c 32)"
fi

echo
if [ "$DOCTOR" = "1" ]; then
  printf "%s  OmegaForm — عیب‌یابی و تعمیر%s\n" "$C_BLD" "$C_RESET"
else
  printf "%s  OmegaForm — نصب‌کننده%s\n" "$C_BLD" "$C_RESET"
fi
printf "%s  سامانه برگزاری آزمون آنلاین%s\n" "$C_DIM" "$C_RESET"

if [ -x "$DIRECTORY/$APP" ] && [ "$DRY_RUN" = "0" ] && [ "$DOCTOR" = "0" ]; then
  warn "این سرور از قبل نصب شده است."
  warn "اگر فقط می‌خواهی نسخه را عوض کنی، این خیلی سریع‌تر است: sudo bash install.sh --update"
fi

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

check_dns || true

# نصب دوباره روی سروری که همه‌چیزش هست نباید apt را اجرا کند (این مرحله
# کندترین بخش بود: apt update و تعمیر مخازن). فقط اگر چیزی کم است اجرا می‌شود.
MISSING=""
for _c in curl tar openssl psql; do
  command -v "$_c" >/dev/null 2>&1 || MISSING="${MISSING} ${_c}"
done

if [ "$DRY_RUN" = "0" ] && [ -z "$MISSING" ]; then
  ok "پیش‌نیازها از قبل نصب‌اند؛ بدون apt ادامه می‌دهیم"
elif [ "$DRY_RUN" = "0" ]; then
  warn "این‌ها نیستند:${MISSING} — نصب از apt"
  export DEBIAN_FRONTEND=noninteractive
  preflight_apt || true
  run apt-get install -y -qq --no-install-recommends \
    ca-certificates curl tar openssl postgresql postgresql-contrib >/dev/null
  ok "بسته‌ها نصب شدند"
else
  run apt-get install -y postgresql
fi

# ---------------------------------------------------------------
# ۲) کاربر و مسیرها
# ---------------------------------------------------------------
configure_firewall || true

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
  # کار تمام است: نه Go لازم است نه دانلود از GitHub. بدون این پرچم، شرط
  # پایین «سورس نیست → از ریلیز دانلود کن» اجرا می‌شد و نصب بی‌دلیل شکست می‌خورد.
  BIN_INSTALLED=1
elif [ -z "$SOURCE_DIR" ] && [ -f "$(dirname "$0")/go.mod" ]; then
  SOURCE_DIR="$(cd "$(dirname "$0")" && pwd)"
fi
BIN_INSTALLED="${BIN_INSTALLED:-0}"

# اگر سورس موجود است ولی باینری نصب‌شده از کامیت قدیمی است، بازسازی کن.
REBUILD=0
if [ -x "$DIRECTORY/$APP" ] && [ -n "$SOURCE_DIR" ] && [ -d "$SOURCE_DIR/.git" ]; then
  HEAD_VER="$(git -C "$SOURCE_DIR" describe --tags --always 2>/dev/null || echo dev)"
  BIN_VER="$("$DIRECTORY/$APP" -version 2>/dev/null | awk '{print $2}' || echo none)"
  if [ "$HEAD_VER" != "$BIN_VER" ]; then
    REBUILD=1
    warn "باینری نصب‌شده (${BIN_VER:-؟}) با سورس (${HEAD_VER}) فرق دارد؛ بازسازی می‌شود"
  fi
fi

if [ "$BIN_INSTALLED" = "1" ]; then
  : # باینری دستی نصب شد؛ ساخت/دانلود لازم نیست.
elif [ ! -x "$DIRECTORY/$APP" ] || [ "$REBUILD" = "1" ]; then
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
    ensure_go_toolchain
    VERSION_STR="$(build_version "$SOURCE_DIR")-$(build_commit "$SOURCE_DIR")"
    ( cd "$SOURCE_DIR" && run go build -mod=vendor -trimpath \
        -ldflags "$(ldflags_for "$SOURCE_DIR")" -o "$DIRECTORY/$APP" ./cmd/server )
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
  # رمز واقعی دیتابیس را از فایل موجود برمی‌داریم تا رمز عوض نشود
  # تنظیمات موجود را بازنویسی نمی‌کنیم؛ فقط رمز دیتابیس هم‌گام می‌شود.
  if grep -q '^DATABASE_URL=' "$ENV_FILE"; then
    sed -i "s|^DATABASE_URL=.*|DATABASE_URL=\"postgres://${DB_USER}:${DB_PASS}@127.0.0.1:5432/${DB_NAME}?sslmode=disable\"|" "$ENV_FILE"
  fi
  if ! grep -q '^DB_SET_ROLE=' "$ENV_FILE"; then
    echo "DB_SET_ROLE=exam_app" >> "$ENV_FILE"
  fi
  if ! grep -q '^AUTO_ROLES=' "$ENV_FILE"; then
    echo "AUTO_ROLES=false" >> "$ENV_FILE"
  fi
  if ! grep -q '^EXPOSE_OTP=' "$ENV_FILE"; then
    echo "EXPOSE_OTP=false" >> "$ENV_FILE"
  fi
  if ! grep -q '^MEDIA_DIR=' "$ENV_FILE"; then
    echo "MEDIA_DIR=${DATA_DIR}/media" >> "$ENV_FILE"
  fi
  if ! grep -q '^SMS_ENABLED=' "$ENV_FILE"; then
    echo "SMS_ENABLED=false" >> "$ENV_FILE"
  fi
  # شماره مدیر کل: با ورود این شماره، نقش super_admin داده می‌شود و /admin باز می‌شود.
  if [ -n "$ADMIN_PHONE" ]; then
    if grep -q '^SUPER_ADMIN_PHONE=' "$ENV_FILE"; then
      sed -i "s|^SUPER_ADMIN_PHONE=.*|SUPER_ADMIN_PHONE=${ADMIN_PHONE}|" "$ENV_FILE"
    else
      echo "SUPER_ADMIN_PHONE=${ADMIN_PHONE}" >> "$ENV_FILE"
    fi
    ok "مدیر کل تنظیم شد: ${ADMIN_PHONE}"
  fi
  # اگر دامنه تغییر کرده، آدرس پایه را هم‌گام کن (وگرنه لینک‌های مطلق غلط می‌شوند)
  if [ -n "$DOMAIN" ]; then
    if grep -q '^APP_BASE_URL=' "$ENV_FILE"; then
      sed -i "s|^APP_BASE_URL=.*|APP_BASE_URL=https://${DOMAIN}|" "$ENV_FILE"
    else
      echo "APP_BASE_URL=https://${DOMAIN}" >> "$ENV_FILE"
    fi
    ok "آدرس پایه به https://${DOMAIN} به‌روز شد"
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
APP_SECRET="${APP_SECRET}"
DATABASE_URL="postgres://${DB_USER}:${DB_PASS}@127.0.0.1:5432/${DB_NAME}?sslmode=disable"

# اپ با کاربر مالک وصل می‌شود تا مهاجرت‌ها را اجرا کند، ولی هر تراکنش را
# به نقش محدود exam_app سوییچ می‌کند تا Row Level Security واقعاً اعمال شود.
DB_SET_ROLE=exam_app
# نقش‌ها را نصب‌کننده با کاربر postgres می‌سازد (کاربر اپ مجوز CREATE ROLE ندارد)
AUTO_ROLES=false

DB_MAX_OPEN=12
DB_MAX_IDLE=4
MEDIA_DIR=${DATA_DIR}/media

TRUST_PROXY=true
LOG_FORMAT=json

# ورود با شماره موبایل و کد یک‌بارمصرف است. این شماره نقش مدیر کل می‌گیرد.
SUPER_ADMIN_PHONE=${ADMIN_PHONE}
# ورود پیش‌فرض با «شماره موبایل + رمز عبور» است؛ به پیامک نیازی ندارد.
# پس از اتصال سرویس پیامک، SMS_ENABLED را true کن تا ورود با کد هم فعال شود.
SMS_ENABLED=false
# در production کد پیامکی در صفحه نمایش داده نمی‌شود.
EXPOSE_OTP=false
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

-- اپ در هر تراکنش به یکی از این دو نقش سوییچ می‌کند؛ بدون این دو GRANT
-- دستور SET LOCAL ROLE با «permission denied to set role» شکست می‌خورد.
GRANT exam_app   TO ${DB_USER};
GRANT exam_admin TO ${DB_USER};
GRANT USAGE ON SCHEMA public TO exam_app, exam_admin;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO exam_app;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO exam_app;
-- پنل مدیر باید پلن و وضعیت را تغییر دهد، پس فقط SELECT کافی نیست.
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO exam_admin;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO exam_admin;
-- جدول تنظیمات سامانه (مهاجرت ۰۰۰۷): صفحه ورود بدون احراز آن را می‌خواند.
-- صریح نوشته می‌شود تا مستقل از ترتیب «ALL TABLES» باشد؛ شرط وجود جدول
-- نصب‌های نیمه‌کاره را هم بی‌خطر می‌کند.
DO \$\$
BEGIN
  IF to_regclass('public.key_value_settings') IS NOT NULL THEN
    GRANT SELECT, INSERT, UPDATE ON key_value_settings TO exam_app, exam_admin;
  END IF;
END
\$\$;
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
# هرگز به‌خاطر چند شکست پشت‌سرهم تسلیم نشو: اگر دیتابیس دیر بالا بیاید
# یا مهاجرت لحظه‌ای قفل باشد، سرویس باید خودش دوباره تلاش کند، نه اینکه
# برای همیشه «failed» بماند و سایت از دسترس خارج شود.
StartLimitIntervalSec=0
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
RestartSec=2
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

    # نکته: اگر ایمیل خالی باشد، نوشتن «email» بدون آرگومان کل Caddyfile را
    # نامعتبر می‌کند و Caddy بالا نمی‌آید (سایت از دسترس خارج می‌شود).
    # پس بلوک سراسری فقط وقتی نوشته می‌شود که ایمیل داشته باشیم.
    CADDY_NEW="$(mktemp /tmp/omegaform-caddy.XXXXXX)"
    if [ -n "${ACME_EMAIL:-}" ]; then
      {
        echo '{'
        echo "    email ${ACME_EMAIL}"
        echo '}'
        echo
      } > "$CADDY_NEW"
    fi
    if [ -z "${ACME_EMAIL:-}" ]; then
      warn "ایمیل Let's Encrypt داده نشده؛ گواهی بدون ایمیل صادر می‌شود (هشدار انقضا نمی‌آید)."
    fi
    cat >> "$CADDY_NEW" <<EOF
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

    # پیش از جای‌گذاری، اعتبار پیکربندی سنجیده می‌شود تا هرگز سایتی که
    # بالا هست با یک Caddyfile نادرست از کار نیفتد.
    if command -v caddy >/dev/null 2>&1 && \
       ! caddy validate --config "$CADDY_NEW" --adapter caddyfile >/dev/null 2>&1; then
      warn "پیکربندی Caddy معتبر نیست؛ فایل فعلی دست‌نخورده ماند."
      caddy validate --config "$CADDY_NEW" --adapter caddyfile 2>&1 | tail -3 || true
      rm -f "$CADDY_NEW"
    else
      if [ -f /etc/caddy/Caddyfile ]; then
        run cp -a /etc/caddy/Caddyfile "/etc/caddy/Caddyfile.bak.$(date +%s)"
      fi
      run install -m 0644 "$CADDY_NEW" /etc/caddy/Caddyfile
      rm -f "$CADDY_NEW"
    fi

    run systemctl enable caddy >/dev/null 2>&1 || true
    systemctl reload caddy 2>/dev/null || systemctl restart caddy 2>/dev/null || true
    ok "Caddy تنظیم شد — گواهی SSL خودکار گرفته می‌شود"
  fi
fi

# ---------------------------------------------------------------
step "بررسی نهایی"

if [ "$DRY_RUN" = "0" ]; then
  R_OS=0; R_PG=0; R_DB=0; R_ROLES=0; R_SVC=0; R_LOCAL=0; R_PUBLIC=0

  ok "سیستم‌عامل: ${PRETTY_NAME:-$ID}"; R_OS=1

  if systemctl is-active --quiet postgresql; then ok "PostgreSQL فعال"; R_PG=1
  else warn "PostgreSQL فعال نیست"; fi

  if sudo -u postgres psql -tAc "SELECT 1 FROM pg_database WHERE datname='${DB_NAME}'" 2>/dev/null | grep -q 1; then
    ok "دیتابیس ${DB_NAME} موجود است"; R_DB=1
  else warn "دیتابیس ${DB_NAME} نیست"; fi

  if sudo -u postgres psql -tAc "SELECT 1 FROM pg_roles WHERE rolname='exam_app'" -d "${DB_NAME}" 2>/dev/null | grep -q 1; then
    ok "نقش امنیتی exam_app (RLS) فعال است"; R_ROLES=1
  else warn "نقش exam_app وجود ندارد — جداسازی داده تضمین نمی‌شود"; fi

  # پنل مدیر با SET ROLE exam_admin کار می‌کند؛ بدون عضویت، /admin خطا می‌دهد.
  if sudo -u postgres psql -tAc \
      "SELECT pg_has_role('${DB_USER}','exam_admin','MEMBER')" 2>/dev/null | grep -q t; then
    ok "دسترسی پنل مدیر (exam_admin) برقرار است"
  else
    warn "کاربر ${DB_USER} عضو نقش exam_admin نیست — پنل /admin خطا می‌دهد"
  fi

  if systemctl is-active --quiet "$APP"; then ok "سرویس ${APP} در حال اجرا"; R_SVC=1
  else warn "سرویس ${APP} اجرا نمی‌شود"; fi

  CODE=""
  for _ in $(seq 1 20); do
    CODE="$(curl -fsS -o /dev/null -w '%{http_code}' --max-time 3 "http://127.0.0.1:${PORT}/healthz" 2>/dev/null || true)"
    [ "$CODE" = "200" ] && break
    sleep 1
  done
  if [ "$CODE" = "200" ]; then ok "پاسخ محلی سالم است"; R_LOCAL=1
  else warn "پاسخ محلی سالم نیست (کد: ${CODE:-بی‌پاسخ})"; fi

  if [ -n "$DOMAIN" ] && [ "$NO_CADDY" = "0" ]; then
    PCODE=""
    for _ in $(seq 1 30); do
      PCODE="$(curl -fsS -o /dev/null -w '%{http_code}' --max-time 5 "https://${DOMAIN}/" 2>/dev/null || true)"
      [ "$PCODE" = "200" ] && break
      sleep 2
    done
    if [ "$PCODE" = "200" ]; then ok "دسترسی عمومی با HTTPS سالم است"; R_PUBLIC=1
    else warn "هنوز در دسترس نیست — صدور SSL ممکن است چند دقیقه طول بکشد"; fi
  fi

  echo
  HEALTHY=$((R_OS+R_PG+R_DB+R_ROLES+R_SVC+R_LOCAL))
  if [ "$HEALTHY" -ge 6 ]; then
    printf "  %sهمه اجزای سرویس سالم هستند%s\n" "${C_GRN}${C_BLD}" "$C_RESET"
  else
    printf "  %sبرخی اجزا سالم نیستند (%d از ۶)%s\n" "${C_YEL}${C_BLD}" "$HEALTHY" "$C_RESET"
    printf "  %sلاگ: journalctl -u %s -n 50 --no-pager%s\n" "$C_DIM" "$APP" "$C_RESET"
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
