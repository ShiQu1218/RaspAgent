#!/usr/bin/env bash
# Verifies the Pi account separation and exposure rules. Run as root on the Pi.
set -u

CONFIG=/etc/raspagent/hub.yaml
fail=0
ok() { echo "PASS  $1"; }
bad() { echo "FAIL  $1"; fail=1; }
check() { local desc=$1; shift; if "$@" >/dev/null 2>&1; then ok "$desc"; else bad "$desc"; fi; }
refuse() { local desc=$1; shift; if "$@" >/dev/null 2>&1; then bad "$desc"; else ok "$desc"; fi; }

[ "$(id -u)" -eq 0 ] || { echo "Run as root" >&2; exit 2; }

yaml_value() { sed -n "s/^$1:[[:space:]]*//p" "$CONFIG" 2>/dev/null | tr -d "\"'" | head -n1; }
DB=$(yaml_value db_path); DB=${DB:-/var/lib/raspagent/hub.db}
SOCKET=$(yaml_value socket_path); SOCKET=${SOCKET:-/run/raspagent/hub.sock}
TOKEN="$(dirname "$DB")/agent-token.json"

check "user raspagent exists" id raspagent
check "user raspagent-exec exists" id raspagent-exec
check "execution account can run bundled Node.js 22+ and npx" \
  sudo -n -u raspagent-exec -- /bin/sh -c 'PATH="/usr/local/lib/raspagent/node/bin:$PATH"; export PATH; node -e "process.exit(parseInt(process.versions.node) >= 22 ? 0 : 1)" && npx --version'

check "raspagent belongs to video" bash -c 'id -nG raspagent | tr " " "\n" | grep -qx video'
refuse "raspagent-exec does not belong to video" bash -c 'id -nG raspagent-exec | tr " " "\n" | grep -qx video'
for device in /dev/v4l/by-id/usb-*-video-index0; do
  [ -e "$device" ] || continue
  refuse "raspagent-exec cannot open $device" sudo -n -u raspagent-exec python3 -c 'import os,sys; fd=os.open(sys.argv[1], os.O_RDONLY | os.O_NONBLOCK); os.close(fd)' "$device"
done
check "raspagent belongs to dialout" bash -c 'id -nG raspagent | tr " " "\n" | grep -qx dialout'
refuse "raspagent-exec does not belong to dialout" bash -c 'id -nG raspagent-exec | tr " " "\n" | grep -qx dialout'
for device in /dev/serial/by-id/usb-*; do
  [ -e "$device" ] || continue
  real=$(readlink -f "$device")
  check "$device is group dialout and not world-accessible" bash -c 'mode=$(stat -c "%G %a" "$1"); [ "${mode% *}" = "dialout" ] && [ "$((8#${mode#* } & 7))" -eq 0 ]' _ "$real"
  refuse "raspagent-exec cannot open $device" sudo -n -u raspagent-exec python3 -c 'import os,sys; fd=os.open(sys.argv[1], os.O_RDWR | os.O_NONBLOCK); os.close(fd)' "$device"
done
refuse "no brltty unit is active (would claim CH340 USB serial)" bash -c 'systemctl list-units "brltty*" --state=active --no-legend 2>/dev/null | grep -q .'

# Hub data files must be 0600 owned by raspagent (the 0644 database finding).
for f in "$DB" "$DB-wal" "$DB-shm" "$TOKEN"; do
  [ -e "$f" ] || { echo "SKIP  $f does not exist yet"; continue; }
  check "$f is 0600 owned by raspagent" test "$(stat -c '%a %U' "$f")" = "600 raspagent"
done
check "state directory is 0700 owned by raspagent" test "$(stat -c '%a %U' "$(dirname "$DB")")" = "700 raspagent"
check "service sets UMask=0077" test "$(systemctl show -p UMask --value raspagent-hub 2>/dev/null)" = "0077"
check "service permits switching to the execution account" test "$(systemctl show -p NoNewPrivileges --value raspagent-hub 2>/dev/null)" = "no"

refuse "raspagent-exec cannot read the database" sudo -n -u raspagent-exec cat "$DB"
[ ! -e "$TOKEN" ] || refuse "raspagent-exec cannot read the Agent token" sudo -n -u raspagent-exec cat "$TOKEN"

check "Hub socket exists with mode 600" test "$(stat -c '%a' "$SOCKET" 2>/dev/null)" = "600"
refuse "raspagent-exec cannot connect to the Hub socket" \
  sudo -n -u raspagent-exec python3 -c 'import socket,sys; s=socket.socket(socket.AF_UNIX); s.connect(sys.argv[1])' "$SOCKET"

# Every sudo rule for raspagent must run as raspagent-exec and nothing else.
rules=$(sudo -l -U raspagent 2>/dev/null | sed -n 's/^[[:space:]]*(\([^)]*\)).*/\1/p')
if [ -n "$rules" ] && [ "$(printf '%s\n' "$rules" | sort -u)" = "raspagent-exec" ]; then
  ok "sudo allows raspagent to run only as raspagent-exec"
else
  bad "sudo allows raspagent to run only as raspagent-exec (got: ${rules:-none})"
fi

# The Hub must hold no TCP listener at all (loopback or LAN).
refuse "Hub has no TCP listener" bash -c "ss -H -ltnp | grep -q raspagent-hub"

exit "$fail"
