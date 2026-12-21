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
# Resolve "latest" to a concrete tag once, then fetch the binary and
# SHA256SUMS from that same release; two latest/ fetches could straddle
# a release landing between them and spuriously fail verification.
# Resolve via the releases/latest page redirect (-> /releases/tag/<tag>),
# NOT latest/download/<asset>: following that chain ends at a signed
# release-assets URL with no tag in it.
effective="$(curl -fsSLI --proto '=https' --proto-redir '=https' -o /dev/null -w '%{url_effective}' "https://github.com/${OWNER}/${REPO}/releases/latest")" || effective=""
tag="$(printf '%s' "$effective" | sed -n 's|.*/releases/tag/\([^/]*\)$|\1|p')"
# Only version-shaped tags get interpolated into the download URL.
if ! printf '%s' "$tag" | grep -Eq '^v?[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$'; then
  err "Could not resolve latest release. See https://github.com/${OWNER}/${REPO}/releases"
  exit 1
fi
base="https://github.com/${OWNER}/${REPO}/releases/download/${tag}"
url="${base}/${asset}"

# Download + install.
mkdir -p "$DEST"
tmp="$(mktemp)"; trap 'rm -f "$tmp"' EXIT
printf '\033[36m↓\033[0m Downloading %s…\n' "$asset"
if ! curl -fSL --proto '=https' --proto-redir '=https' --progress-bar -o "$tmp" "$url" || [ ! -s "$tmp" ]; then
  err "Download failed ($asset). See https://github.com/${OWNER}/${REPO}/releases"
  exit 1
fi
# Verify against published SHA256SUMS, fail closed (parity with install.ps1).
sums="$(mktemp)"; trap 'rm -f "$tmp" "$sums"' EXIT
if ! curl -fsSL --proto '=https' --proto-redir '=https' -o "$sums" "${base}/SHA256SUMS"; then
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
# Keep the previous binary until the new one is in place (parity with
# install.ps1, which backs up and rolls back on failure).
bak=""
if [ -f "${DEST}/tokless" ]; then
  bak="${DEST}/tokless.bak"
  cp "${DEST}/tokless" "$bak"
fi
if ! install -m 0755 "$tmp" "${DEST}/tokless"; then
  if [ -n "$bak" ] && [ -f "$bak" ]; then mv "$bak" "${DEST}/tokless"; fi
  err "Install failed; previous binary restored."
  exit 1
fi
rm -f "$bak"
ok "installed tokless $("${DEST}/tokless" --version 2>/dev/null) → ${DEST}/tokless"

# install.json for `tokless info`
data_dir="${HOME}/.local/share/tokless"
mkdir -p "$data_dir"
json_escape() { printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g'; }
printf '{"method":"install script","path":"%s","version":"%s","at":"%s"}\n' \
  "$(json_escape "${DEST}/tokless")" \
  "$(json_escape "$("${DEST}/tokless" --version 2>/dev/null)")" \
  "$(date -u +%Y-%m-%dT%H:%M:%SZ)" > "${data_dir}/install.json"

# Do not edit shell startup files. PATH remains user-owned and process-local.
case ":${PATH}:" in
  *":${DEST}:"*) : ;;
  *) ok "Add ${DEST} to PATH if your shell does not already include it." ;;
esac

# Run now, reconnecting the keyboard via /dev/tty so the picker works under a pipe.
# `-r` is true even with no controlling tty; only opening /dev/tty proves it is usable.
if (: </dev/tty) 2>/dev/null; then
  printf '\n'
  TOKLESS_INSTALLER_RUN=1 "${DEST}/tokless" </dev/tty
else
  ok "Run: tokless"
fi
