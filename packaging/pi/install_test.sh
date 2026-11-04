#!/usr/bin/env bash
# Check mixed local/release assets without root, a network connection or installing anything.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")"
eval "$(sed -n '/^fetch_all() {/,/^}/p' install.sh)"
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT
mkdir "$fixture/local" "$fixture/release"
printf hub > "$fixture/local/raspagent-hub"
printf runtime > "$fixture/release/node-linux-arm64.tar.xz"
(cd "$fixture/release" && sha256sum node-linux-arm64.tar.xz > SHA256SUMS)
SRC="$fixture/local"
BASE="$fixture/release"
curl() { cp -- "$4" "$3"; }
(fetch_all raspagent-hub node-linux-arm64.tar.xz)
printf tampered > "$fixture/release/node-linux-arm64.tar.xz"
if (fetch_all raspagent-hub node-linux-arm64.tar.xz); then
  echo 'FAIL: mixed local/downloaded assets bypassed checksum verification' >&2
  exit 1
fi
(fetch_all raspagent-hub)
echo 'PASS: local assets and mixed assets; corrupted download rejected'
