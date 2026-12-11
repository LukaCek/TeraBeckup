#!/usr/bin/env bash
# Render the registry install file from the same hardened TrueNAS template.
set -euo pipefail
image=${1:?GHCR reference with sha256 digest required}
out=${2:?output path required}
if [[ ! "$image" =~ ^ghcr\.io/[a-z0-9_.-]+/[a-z0-9_.-]+@sha256:[a-f0-9]{64}$ ]]; then
  printf '%s\n' 'Use ghcr.io/owner/image@sha256: followed by the exact 64-character digest.' >&2
  exit 1
fi
root=$(cd -- "$(dirname -- "$0")/.." && pwd)
sed -e "s|^    image: .*|    image: $image|" \
  -e 's|^    pull_policy: never$|    pull_policy: missing|' \
  "$root/compose.truenas.rc.yaml" >"$out"
grep -Fxq "    image: $image" "$out"
grep -Fxq "    pull_policy: missing" "$out"
