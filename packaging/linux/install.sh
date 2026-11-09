#!/usr/bin/env bash
# Installs the RaspAgent node on Linux.
# Usage: sudo bash install.sh --user <name>
set -euo pipefail

usage() {
  echo "Usage: sudo bash install.sh --user <name>" >&2
  exit 1
}

USER_NAME=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --user)
      [ "$#" -ge 2 ] || usage
      USER_NAME="$2"
      shift 2
      ;;
    --user=*)
      USER_NAME="${1#--user=}"
      shift
      ;;
    *)
      usage
      ;;
  esac
done

[ -n "$USER_NAME" ] || usage

if [ "$(id -u)" -ne 0 ]; then
  echo "raspagent: install.sh must be run as root (try: sudo bash install.sh --user $USER_NAME)" >&2
  exit 1
fi

if ! id "$USER_NAME" >/dev/null 2>&1; then
  echo "raspagent: user '$USER_NAME' does not exist" >&2
  exit 1
fi
USER_GROUP=$(id -gn "$USER_NAME")

if ! command -v tailscale >/dev/null 2>&1 || ! tailscale status >/dev/null 2>&1; then
  echo "raspagent: Tailscale is not running or not logged in; run 'sudo tailscale up' first" >&2
  exit 1
fi

status_json=$(tailscale status --json)
if command -v jq >/dev/null 2>&1; then
  dns=$(printf '%s\n' "$status_json" | jq -r '.Self.DNSName // empty' | sed 's/\.$//')
  cert_check=$(printf '%s\n' "$status_json" | jq -r 'if has("CertDomains") and ((.CertDomains | length) == 0) then "disabled" else "ok" end')
else
  dns=$(printf '%s\n' "$status_json" | tr -d '\n' | sed -n 's/.*"Self"[^{]*{[^}]*"DNSName"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | sed 's/\.$//')
  if printf '%s\n' "$status_json" | tr -d '[:space:]' | grep -Eq '"CertDomains":(\[\]|null)'; then
    cert_check="disabled"
  else
    cert_check="ok"
  fi
fi

if [ -z "$dns" ]; then
  echo "raspagent: MagicDNS is not enabled on this tailnet; enable MagicDNS and HTTPS certificates in the Tailscale admin console" >&2
  exit 1
fi
if [ "$cert_check" = "disabled" ]; then
  echo "raspagent: HTTPS certificates are not enabled on this tailnet; enable HTTPS certificates in the Tailscale admin console" >&2
  exit 1
fi

SRC=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
REPO=${RASPAGENT_RELEASE_REPOSITORY:-ShiQu1218/RaspAgent}
BASE="https://github.com/$REPO/releases/latest/download"

case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *)
    echo "raspagent: unsupported architecture $(uname -m)" >&2
    exit 1
    ;;
esac

WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

fetch_release_file() {
  local name=$1
  local dest=$2
  curl -fsSL --proto '=https' --proto-redir '=https' -o "$dest" "$BASE/$name"
  if [ ! -f "$WORK/SHA256SUMS" ]; then
    curl -fsSL --proto '=https' --proto-redir '=https' -o "$WORK/SHA256SUMS" "$BASE/SHA256SUMS"
  fi
  local want actual
  want=$(awk -v n="$name" '$2 == n || $2 == "*" n {print $1}' "$WORK/SHA256SUMS")
  actual=$(sha256sum "$dest" | cut -d' ' -f1)
  if [ -z "$want" ] || [ "$actual" != "$want" ]; then
    echo "raspagent: checksum mismatch for $name" >&2
    exit 1
  fi
}

BIN_SRC=""
for candidate in \
  "${RASPAGENT_BINARY:-}" \
  "$SRC/raspagent" \
  "$SRC/raspagent-linux-$ARCH" \
  "./raspagent" \
  "./raspagent-linux-$ARCH" \
  "$SRC/../../dist/raspagent-linux-$ARCH"; do
  if [ -n "$candidate" ] && [ -f "$candidate" ]; then
    BIN_SRC="$candidate"
    break
  fi
done

if [ -z "$BIN_SRC" ]; then
  BIN_SRC="$WORK/raspagent-linux-$ARCH"
  fetch_release_file "raspagent-linux-$ARCH" "$BIN_SRC"
fi

UNIT_SRC=""
for candidate in \
  "$SRC/raspagent.service" \
  "./raspagent.service"; do
  if [ -f "$candidate" ]; then
    UNIT_SRC="$candidate"
    break
  fi
done

if [ -z "$UNIT_SRC" ]; then
  UNIT_SRC="$WORK/raspagent.service"
  fetch_release_file "raspagent.service" "$UNIT_SRC"
fi

install -D -m 0755 "$BIN_SRC" /usr/local/bin/raspagent

install -d -m 0700 -o "$USER_NAME" -g "$USER_GROUP" /var/lib/raspagent
chown "$USER_NAME:$USER_GROUP" /var/lib/raspagent

install -d -m 0755 /etc/raspagent
if [ ! -f /etc/raspagent/node.yaml ]; then
  printf '%s\n' 'data_dir: /var/lib/raspagent' \
    '# Optional plugins; remove the leading # to switch one on, then restart raspagent.' \
    '# plugins:' \
    '#   monitor: true          # show this computer'"'"'s CPU and memory' \
    '#   wol:' \
    '#     interface: eth0      # wake other computers on this LAN' \
    '#   capture: true          # HDMI capture card on this computer' > /etc/raspagent/node.yaml
fi
chown "$USER_NAME:$USER_GROUP" /etc/raspagent/node.yaml
chmod 0640 /etc/raspagent/node.yaml

tailscale set --operator="$USER_NAME"

sed -e "s/^User=.*/User=$USER_NAME/" -e "s/^Group=.*/Group=$USER_GROUP/" "$UNIT_SRC" > "$WORK/raspagent.service.rendered"
install -D -m 0644 "$WORK/raspagent.service.rendered" /etc/systemd/system/raspagent.service

systemctl daemon-reload
systemctl enable raspagent.service
systemctl restart raspagent.service

echo "https://${dns}:8443"
