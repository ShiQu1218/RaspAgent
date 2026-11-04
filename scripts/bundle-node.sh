#!/usr/bin/env bash
# Bundle the official LTS runtime for both release targets; never change the system Node.js.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
version=v24.22.2
mkdir -p dist
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
for target in linux-arm64.tar.xz win-x64.zip; do
  name="node-$version-$target"
  curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \
    --connect-timeout 15 --max-time 300 "https://nodejs.org/dist/$version/$name" -o "$work/$name"
done
# Pinned to the official release SHASUMS256.txt; update these with the version.
(cd "$work" && sha256sum --check <<'EOF'
eb187837a2230d4047161ac0be008584e16b46f726e9c9490ee35dc6b17d9ba8  node-v24.22.2-linux-arm64.tar.xz
ca1bff5d8ead13c9f2ea404a176db46bd430704d5b5113734049fa365e7799e2  node-v24.22.2-win-x64.zip
EOF
)
unzip -q "$work/node-$version-win-x64.zip" -d "$work"
mkdir -p dist/node-windows
cp -R "$work/node-$version-win-x64/." dist/node-windows/
# PowerShell must resolve npx.cmd even on machines whose script policy is Restricted.
rm dist/node-windows/npx.ps1 dist/node-windows/npm.ps1
cp "$work/node-$version-linux-arm64.tar.xz" dist/node-linux-arm64.tar.xz
