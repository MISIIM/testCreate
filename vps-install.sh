#!/usr/bin/env bash
# OmegaForm VPS bootstrapper: run from anywhere; locates or clones the source,
# then hands off to the fully featured installer.
set -Eeuo pipefail

REPO="${OMEGAFORM_REPO:-https://github.com/MISIIM/testCreate.git}"
SOURCE=""
SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"

say() { printf 'OmegaForm: %s\n' "$*"; }
fail() { say "خطا: $*" >&2; exit 1; }

if [[ "$(id -u)" -ne 0 ]]; then
  fail "با root اجرا کنید: sudo bash vps-install.sh --domain example.com --email you@example.com"
fi

# Prefer the checkout containing this bootstrapper; otherwise search one level
# below the current directory (common when the repo was cloned into itself).
if [[ -f "$SCRIPT_DIR/install.sh" && -f "$SCRIPT_DIR/go.mod" ]]; then
  SOURCE="$SCRIPT_DIR"
elif [[ -f "$PWD/install.sh" && -f "$PWD/go.mod" ]]; then
  SOURCE="$PWD"
else
  for candidate in "$PWD"/*; do
    if [[ -d "$candidate" && -f "$candidate/install.sh" && -f "$candidate/go.mod" ]]; then
      SOURCE="$candidate"
      break
    fi
  done
fi

if [[ -z "$SOURCE" ]]; then
  command -v git >/dev/null 2>&1 || fail "git نصب نیست؛ ابتدا git را نصب کنید."
  SOURCE="/opt/omegaform-src"
  if [[ -d "$SOURCE/.git" ]]; then
    say "مخزن از قبل در $SOURCE موجود است؛ دریافت آخرین نسخه..."
    git -C "$SOURCE" pull --ff-only || fail "به‌روزرسانی مخزن ناموفق بود."
  elif [[ -e "$SOURCE" ]]; then
    fail "$SOURCE وجود دارد اما مخزن OmegaForm نیست؛ آن را جابه‌جا یا پاک کنید."
  else
    say "دریافت مخزن در $SOURCE..."
    git clone --depth 1 "$REPO" "$SOURCE" || fail "دریافت مخزن ناموفق بود؛ اتصال GitHub را بررسی کنید."
  fi
fi

[[ -f "$SOURCE/install.sh" && -f "$SOURCE/go.mod" ]] || fail "فایل‌های مخزن کامل نیستند ($SOURCE)."
say "سورس پیدا شد: $SOURCE"
exec bash "$SOURCE/install.sh" --source "$SOURCE" "$@"
