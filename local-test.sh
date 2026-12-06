#!/usr/bin/env bash
set -euo pipefail
umask 077
export RCLONE_CONFIG="$(mktemp /work/local-rclone-XXXXXXXX.conf)"
printf '[poc-local]\ntype = local\n' > "$RCLONE_CONFIG"
mkdir -p /work/mock-cloud
export POC_REMOTE_ROOT=poc-local:/work/mock-cloud
exec terabackup-test
