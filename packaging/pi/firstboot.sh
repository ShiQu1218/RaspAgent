#!/usr/bin/env bash
# First boot: join the tailnet with the auth key left on the boot partition, delete the key
# immediately, then publish the Hub. Started by raspagent-firstboot.service only while the key exists.
set -euo pipefail

KEY_FILE=${RASPAGENT_AUTHKEY_FILE:-/boot/firmware/raspagent-authkey}

[ -f "$KEY_FILE" ] || exit 0
key=$(tr -d '[:space:]' < "$KEY_FILE")
# The key is removed before use: a failed join needs a new key, never a leftover one.
rm -f "$KEY_FILE"
[ -n "$key" ] || { echo "Auth key file was empty" >&2; exit 1; }

systemctl enable --now tailscaled.service
tailscale up --auth-key="$key" --hostname=raspagent
unset key

/usr/local/lib/raspagent/install.sh --finish
systemctl disable raspagent-firstboot.service
