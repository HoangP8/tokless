#!/usr/bin/env bash
# tokless installer for macOS / Linux.
#   curl -fsSL https://raw.githubusercontent.com/HoangP8/tokless/main/scripts/install.sh | bash

set -euo pipefail

OWNER="HoangP8"
REPO="tokless"
DEST="${HOME}/.local/bin"

ok()  { printf '\033[32m✔\033[0m %s\n' "$*"; }
err() { printf '\033[31m✖\033[0m %s\n' "$*" >&2; }

# OS + arch -> asset name.
case "$(uname -s)" in
  Linux*)  os="linux" ;;
  Darwin*) os="darwin" ;;
  *) err "Unsupported OS. Windows: use install.ps1 (irm … | iex)."; exit 1 ;;
esac
case "$(uname -m)" in
  x86_64|amd64)  arch="x64" ;;
  arm64|aarch64) arch="arm64" ;;
  *) err "Unsupported architecture: $(uname -m)."; exit 1 ;;
esac
asset="tokless-${os}-${arch}"
url="https://github.com/${OWNER}/${REPO}/releases/latest/download/${asset}"

# Download + install.
mkdir -p "$DEST"
tmp="$(mktemp)"; trap 'rm -f "$tmp"' EXIT
printf '\033[36m↓\033[0m Downloading %s…\n' "$asset"
if ! curl -fSL --progress-bar -o "$tmp" "$url" || [ ! -s "$tmp" ]; then
  err "Download failed ($asset). See https://github.com/${OWNER}/${REPO}/releases"
  exit 1
fi
# Verify against published SHA256SUMS, fail closed (parity with install.ps1).
sums="$(mktemp)"; trap 'rm -f "$tmp" "$sums"' EXIT
if ! curl -fsSL -o "$sums" "https://github.com/${OWNER}/${REPO}/releases/latest/download/SHA256SUMS"; then
  err "Could not download SHA256SUMS; refusing to install unverified binary."
  exit 1
fi
expected="$(awk -v a="$asset" '$2 == a {print $1}' "$sums")"
if [ -z "$expected" ]; then
  err "No published SHA-256 for $asset; refusing to install."
  exit 1
fi
if command -v sha256sum >/dev/null 2>&1; then
  actual="$(sha256sum "$tmp" | awk '{print $1}')"
elif command -v shasum >/dev/null 2>&1; then
  actual="$(shasum -a 256 "$tmp" | awk '{print $1}')"
else
  err "No sha256sum/shasum available; refusing to install unverified binary."
  exit 1
fi
if [ "$actual" != "$expected" ]; then
  err "Checksum mismatch for $asset (got $actual)."
  exit 1
fi
chmod +x "$tmp"
install -m 0755 "$tmp" "${DEST}/tokless"
ok "installed tokless $("${DEST}/tokless" --version 2>/dev/null) → ${DEST}/tokless"

# install.json for `tokless info`
data_dir="${HOME}/.local/share/tokless"
mkdir -p "$data_dir"
printf '{"method":"install script","path":"%s","version":"%s","at":"%s"}\n' \
  "${DEST}/tokless" \
  "$("${DEST}/tokless" --version 2>/dev/null)" \
  "$(date -u +%Y-%m-%dT%H:%M:%SZ)" > "${data_dir}/install.json"

# Do not edit shell startup files. PATH remains user-owned and process-local.
case ":${PATH}:" in
  *":${DEST}:"*) : ;;
  *) ok "Add ${DEST} to PATH if your shell does not already include it." ;;
esac

# Run now, reconnecting the keyboard via /dev/tty so the picker works under a pipe.
if [ -r /dev/tty ]; then
  printf '\n'
  TOKLESS_INSTALLER_RUN=1 "${DEST}/tokless" </dev/tty
else
  ok "Run: tokless"
fi
