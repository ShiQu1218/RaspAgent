#!/usr/bin/env bash
# Optional: installs a pinned Hermes agent for the raspagent-exec account only.
# Never run by the base install. Usage:
#   sudo HERMES_REF=<git tag or commit> bash install-hermes.sh --yes
# The code lives in root-owned /opt/hermes (executable by raspagent-exec, not writable by it);
# the agent's state lives in raspagent-exec's own home. There is no auto-update: to change the
# version, run this script again with another HERMES_REF.
set -euo pipefail

REPO_URL=https://github.com/NousResearch/hermes-agent.git
PREFIX=/opt/hermes

[ "$(id -u)" -eq 0 ] || { echo "Run as root" >&2; exit 1; }
[ "${1:-}" = "--yes" ] || { echo "Pass --yes to install Hermes for raspagent-exec" >&2; exit 1; }
[ -n "${HERMES_REF:-}" ] || { echo "Set HERMES_REF to the exact tag or commit to install" >&2; exit 1; }
id raspagent-exec >/dev/null 2>&1 || { echo "Run install.sh first" >&2; exit 1; }

apt-get install -y -qq git python3-venv >/dev/null
[ -e "$PREFIX" ] && echo "raspagent: replacing existing $PREFIX"
rm -rf "$PREFIX"
git clone --quiet "$REPO_URL" "$PREFIX/src"
git -C "$PREFIX/src" -c advice.detachedHead=false checkout --quiet "$HERMES_REF"
python3 -m venv "$PREFIX/venv"
"$PREFIX/venv/bin/pip" install --quiet "$PREFIX/src"
chown -R root:root "$PREFIX"
chmod -R go-w,a+rX "$PREFIX"
ln -sf "$PREFIX/venv/bin/hermes" /usr/local/bin/hermes

sudo -n -u raspagent-exec env HOME="$(getent passwd raspagent-exec | cut -d: -f6)" /usr/local/bin/hermes --version
echo "raspagent: Hermes $HERMES_REF installed for raspagent-exec"
