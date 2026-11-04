#!/usr/bin/env bash
# Tests only temporary cmdline files, never host configuration or devices.
set -euo pipefail
SRC=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
source <(sed -n '/^capture_cmdline()/,/^}/p' "$SRC/install.sh")
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT
for initial in 'console=tty1 root=/dev/mmcblk0p2' 'console=tty1 usbcore.quirks=1234:5678:u' 'usbcore.quirks=07ca:0553:c console=tty1' 'usbcore.quirks=07ca:0553:u usbcore.quirks=1234:5678:g'; do
  rm -f "$WORK/cmdline.txt.bak"
  printf '%s\n' "$initial" > "$WORK/cmdline.txt"
  capture_cmdline "$WORK/cmdline.txt"
  cp "$WORK/cmdline.txt" "$WORK/once"
  capture_cmdline "$WORK/cmdline.txt"
  cmp "$WORK/once" "$WORK/cmdline.txt"
  [ "$(wc -l < "$WORK/cmdline.txt")" -eq 1 ]
  [ "$(cat "$WORK/cmdline.txt.bak")" = "$initial" ]
  grep -q '07ca:0553:.*c' "$WORK/cmdline.txt"
  [ "$(grep -o 'usbcore.quirks=' "$WORK/cmdline.txt" | wc -l)" -eq 1 ]
done
printf 'console=tty1\nroot=PARTUUID=test\n' > "$WORK/cmdline.txt"
capture_cmdline "$WORK/cmdline.txt"
[ "$(wc -l < "$WORK/cmdline.txt")" -eq 1 ]
capture_cmdline "$WORK/missing"
echo 'PASS capture cmdline merge (6 cases, including idempotence and backup)'
