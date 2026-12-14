#!/usr/bin/env bash
# OmegaForm VPS bootstrapper: run from anywhere; locates or clones the source,
# then hands off to the fully featured installer.
set -Eeuo pipefail

REPO="${OMEGAFORM_REPO:-https://github.com/MISIIM/testCreate.git}"
SOURCE=""
SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"

say() { printf 'OmegaForm: %s\n' "$*"; }
fail() { say "Error: $*" >&2; exit 1; }

if [[ "$(id -u)" -ne 0 ]]; then
  fail "Run as root: sudo bash vps-install.sh --domain example.com --email you@example.com"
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
  command -v git >/dev/null 2>&1 || fail "git is not installed; install git first."
  SOURCE="/opt/omegaform-src"
  if [[ -d "$SOURCE/.git" ]]; then
    say "Repository already exists at $SOURCE; fetching the latest version..."
    git -C "$SOURCE" pull --ff-only || fail "Repository update failed."
  elif [[ -e "$SOURCE" ]]; then
    fail "$SOURCE exists but is not an OmegaForm repository; move it or remove it."
  else
    say "Cloning repository to $SOURCE..."
    git clone --depth 1 "$REPO" "$SOURCE" || fail "Repository clone failed; check the GitHub connection."
  fi
fi

[[ -f "$SOURCE/install.sh" && -f "$SOURCE/go.mod" ]] || fail "Repository files are incomplete ($SOURCE)."
say "Source found: $SOURCE"
exec bash "$SOURCE/install.sh" --source "$SOURCE" "$@"
