#!/usr/bin/env bash
# Installs the RaspAgent Hub on a Raspberry Pi. Safe to run again.
#   install.sh           full install (needs network); joins nothing, expects tailscale to be logged in
#   install.sh --finish  write hub_url from tailscale, publish with tailscale serve, start the Hub
# RASPAGENT_IMAGE_BUILD=1 installs files only (used by the pi-gen stage).
# Files are taken from the script's directory, else downloaded from the latest release and
# verified against its SHA256SUMS.
set -euo pipefail

REPO=${RASPAGENT_RELEASE_REPOSITORY:-ShiQu1218/RaspAgent}
BASE="https://github.com/$REPO/releases/latest/download"
SRC=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
CONFIG=/etc/raspagent/hub.yaml
SOCKET=/run/raspagent/hub.sock
LIB=/usr/local/lib/raspagent

say() { echo "raspagent: $*"; }
[ "$(id -u)" -eq 0 ] || { echo "Run as root: sudo bash install.sh" >&2; exit 1; }

# Print what will be replaced before replacing it.
put() { # put <mode> <source-name> <destination>
  if [ -e "$3" ] && ! cmp -s "$WORK/$2" "$3"; then say "replacing existing $3"; fi
  install -D -m "$1" "$WORK/$2" "$3"
}

fetch_all() {
  WORK=$(mktemp -d); trap 'rm -rf "$WORK"' EXIT
  local name
  local downloaded=()
  for name in "$@"; do
    if [ -f "$SRC/$name" ]; then
      cp "$SRC/$name" "$WORK/$name"
    else
      curl -fsSL -o "$WORK/$name" "$BASE/$name"
      downloaded+=("$name")
    fi
  done
  [ "${#downloaded[@]}" -gt 0 ] || return 0
  curl -fsSL -o "$WORK/SHA256SUMS" "$BASE/SHA256SUMS"
  for name in "${downloaded[@]}"; do
    local want; want=$(awk -v n="$name" '$2 == n || $2 == "*" n {print $1}' "$WORK/SHA256SUMS")
    [ -n "$want" ] && [ "$(sha256sum "$WORK/$name" | cut -d' ' -f1)" = "$want" ] || { echo "Checksum mismatch for $name" >&2; exit 1; }
  done
}

finish() {
  command -v tailscale >/dev/null && tailscale status >/dev/null 2>&1 || { echo "Tailscale is not logged in; run 'tailscale up' first" >&2; exit 1; }
  local dns hub_url
  dns=$(tailscale status --json | jq -r '.Self.DNSName' | sed 's/\.$//')
  [ -n "$dns" ] && [ "$dns" != "null" ] || { echo "Could not read Self.DNSName from tailscale" >&2; exit 1; }
  hub_url="https://$dns"
  if [ -f "$CONFIG" ] && grep -q '^hub_url:' "$CONFIG"; then
    grep -q "^hub_url: *\"\?$hub_url\"\?\$" "$CONFIG" || say "updating hub_url in $CONFIG to $hub_url"
    sed -i "s|^hub_url:.*|hub_url: $hub_url|" "$CONFIG"
  else
    say "writing $CONFIG"
    local nic; nic=$(ip -o route show default | awk '{for (i=1;i<NF;i++) if ($i=="dev") {print $(i+1); exit}}')
    install -d -m 0755 /etc/raspagent
    cat > "$CONFIG" <<YAML
db_path: /var/lib/raspagent/hub.db
socket_path: $SOCKET
hub_url: $hub_url
lan_interface: ${nic:-eth0}
identity_mode: serve-socket
YAML
  fi
  chmod 0644 "$CONFIG"
  systemctl enable raspagent-hub.service raspagent-update.path
  systemctl restart raspagent-hub.service
  for _ in $(seq 20); do [ -S "$SOCKET" ] && break; sleep 0.5; done
  [ -S "$SOCKET" ] || { echo "Hub socket did not appear; see 'journalctl -u raspagent-hub'" >&2; exit 1; }
  tailscale serve --bg "unix:$SOCKET"
  say "Hub is published at $hub_url"
}

if [ "${1:-}" = "--finish" ]; then finish; exit 0; fi

say "installing packages"
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y -qq ca-certificates curl jq sudo python3 xz-utils >/dev/null
if ! command -v tailscale >/dev/null; then
  say "installing Tailscale"
  curl -fsSL https://tailscale.com/install.sh | sh
fi

getent group raspagent >/dev/null || groupadd --system raspagent
id raspagent >/dev/null 2>&1 || useradd --system --gid raspagent --no-create-home --shell /usr/sbin/nologin raspagent
id raspagent-exec >/dev/null 2>&1 || useradd --create-home --shell /usr/sbin/nologin raspagent-exec
# The Hub state must stay closed to raspagent-exec.
install -d -m 0700 -o raspagent -g raspagent /var/lib/raspagent /var/lib/raspagent/update
chmod 0700 /var/lib/raspagent /var/lib/raspagent/update
for f in /var/lib/raspagent/hub.db* /var/lib/raspagent/agent-token.json; do
  [ -e "$f" ] && chmod 0600 "$f" && chown raspagent:raspagent "$f"
done

fetch_all raspagent-hub node-linux-arm64.tar.xz raspagent-hub.service raspagent-update.service raspagent-update.path \
  raspagent-firstboot.service sudoers-raspagent install.sh firstboot.sh
say "installing bundled Node.js and npx"
install -d -m 0755 "$LIB/node"
tar --extract --xz --file "$WORK/node-linux-arm64.tar.xz" --directory "$LIB/node" --strip-components=1 --no-same-owner
sudo -n -u raspagent-exec -- /bin/sh -c 'PATH="/usr/local/lib/raspagent/node/bin:$PATH"; export PATH; node --version && npx --version'
put 0755 raspagent-hub /usr/local/bin/raspagent-hub
put 0644 raspagent-hub.service /etc/systemd/system/raspagent-hub.service
put 0644 raspagent-update.service /etc/systemd/system/raspagent-update.service
put 0644 raspagent-update.path /etc/systemd/system/raspagent-update.path
put 0644 raspagent-firstboot.service /etc/systemd/system/raspagent-firstboot.service
put 0755 install.sh "$LIB/install.sh"
put 0755 firstboot.sh "$LIB/firstboot.sh"

visudo -cf "$WORK/sudoers-raspagent" >/dev/null || { echo "sudoers rule failed validation" >&2; exit 1; }
put 0440 sudoers-raspagent /etc/sudoers.d/raspagent
visudo -c >/dev/null || { rm -f /etc/sudoers.d/raspagent; echo "sudoers validation failed; rule removed" >&2; exit 1; }

systemctl daemon-reload
if [ "${RASPAGENT_IMAGE_BUILD:-}" = "1" ]; then
  systemctl enable raspagent-firstboot.service
  exit 0
fi
finish
say "done; run packaging/pi/verify.sh as root to check the setup"
