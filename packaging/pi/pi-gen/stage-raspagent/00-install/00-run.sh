#!/bin/bash -e
# Runs inside pi-gen. CI copies the release files (see release.yml) into ./files first.

[ -f files/raspagent-hub ] || { echo "files/raspagent-hub is missing; copy the release files first" >&2; exit 1; }

install -d "${ROOTFS_DIR}/tmp/raspagent"
cp files/* "${ROOTFS_DIR}/tmp/raspagent/"
on_chroot << EOF
RASPAGENT_IMAGE_BUILD=1 bash /tmp/raspagent/install.sh
rm -rf /tmp/raspagent
EOF
