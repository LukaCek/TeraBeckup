#!/usr/bin/env bash
set -euo pipefail
umask 077
trap 'echo "FAIL: test stopped at line $LINENO. Do not treat this as a usable backup." >&2' ERR
cd /work
work=$(mktemp -d /work/poc-XXXXXXXXXXXX)
remote="${POC_REMOTE_ROOT:-terabox:TeraBackup-POC}/$(basename "$work")"
export RESTIC_REPOSITORY="rclone:$remote/repo"
export RESTIC_PASSWORD_FILE="$work/password"
python3 -c 'import secrets; print(secrets.token_urlsafe(32))' > "$RESTIC_PASSWORD_FILE"
r() { restic --no-cache -o rclone.connections=1 -o 'rclone.args=serve restic --stdio --transfers 1 --checkers 1' "$@"; }
echo "TEST RUN: $(basename "$work")"
echo "Upstream commit: $(cat /usr/local/share/terabox-upstream-commit.txt)"
rclone version
restic version
mkdir -p "$work/source/sub" "$work/expected-v1" "$work/expected-v2"
dd if=/dev/urandom of="$work/source/random.bin" bs=1M count=16 status=none
printf 'first version\n' > "$work/source/note.txt"
printf 'will be deleted\n' > "$work/source/sub/removed.txt"
touch "$work/source/empty.txt"
cp -a "$work/source/." "$work/expected-v1/"
echo 'TEST 1: raw upload, download, comparison and deletion of own test object'
rclone copyto "$work/source/random.bin" "$remote/probe.bin" --transfers 1 --checkers 1
rclone copyto "$remote/probe.bin" "$work/probe-download.bin" --transfers 1 --checkers 1
cmp "$work/source/random.bin" "$work/probe-download.bin"
sha256sum "$work/source/random.bin" "$work/probe-download.bin"
rclone deletefile "$remote/probe.bin"
remaining=$(rclone lsf "$remote" --files-only)
if [[ -n "$remaining" ]]; then echo 'Probe still present or unexpected files'; exit 1; fi
echo 'PASS: raw transfer and deletion'
echo 'TEST 2: initialize encrypted repo and backup v1'
r init
r backup --tag v1 "$work/source"
echo 'TEST 3: modify, delete and duplicate files, then backup v2'
printf 'second version\n' > "$work/source/note.txt"
rm "$work/source/sub/removed.txt"
cp "$work/source/random.bin" "$work/source/duplicate.bin"
dd if=/dev/urandom of="$work/source/new.bin" bs=1M count=1 status=none
cp -a "$work/source/." "$work/expected-v2/"
r backup --tag v2 "$work/source"
r snapshots
for version in v1 v2; do
  id=$(r snapshots --json --tag "$version" | python3 -c 'import json,sys; rows=json.load(sys.stdin); assert len(rows)==1; print(rows[0]["id"])')
  echo "TEST: restore $version ($id) without local cache"
  r restore "$id" --target "$work/restore-$version"
  diff -r "$work/expected-$version" "$work/restore-$version$work/source"
  echo "PASS: exact contents restored ($version)"
done
echo 'TEST: repository full integrity check'
r check --read-data
echo 'PASS: full integrity check'
echo 'PASS: basic end-to-end tests completed. Interruption and retention are NOT tested.'
echo "Test artifacts retained under $remote and $work (password file is private)."
