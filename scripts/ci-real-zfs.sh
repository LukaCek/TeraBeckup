#!/usr/bin/env bash
# GitHub-hosted ephemeral runner only. Never run on a NAS or self-hosted runner.
set -euo pipefail
[[ "${GITHUB_ACTIONS:-}" == true && "${RUNNER_ENVIRONMENT:-}" == github-hosted ]] || {
  echo "Refusing: requires GitHub-hosted disposable runner." >&2; exit 1;
}
: "${RUNNER_TEMP:?}"
work=$(mktemp -d "$RUNNER_TEMP/terabeckup-zfs.XXXXXXXX")
pool="tbci_$(openssl rand -hex 8)"
dataset="$pool/data"
source="/mnt/$pool/data"
name="terabeckup-1-$(openssl rand -hex 12)"
container="tbci-$(openssl rand -hex 8)"
created=0
container_started=0
cleanup() {
  rc=$?
  trap - EXIT
  set +e
  if [[ "$container_started" == 1 ]]; then
    docker rm -f "$container" >/dev/null 2>&1 || rc=1
  fi
  if [[ "$created" == 1 ]]; then
    sudo zpool destroy "$pool" || { echo "Disposable pool cleanup failed"; exit 1; }
  fi
  rm -f "$work/vdev.img"
  rmdir "$work" || true
  exit "$rc"
}
trap cleanup EXIT
# No force flag, no physical disks, no pre-existing pool.
truncate -s 512M "$work/vdev.img"
sudo zpool create -O mountpoint=none -O atime=off "$pool" "$work/vdev.img"
created=1
sudo zfs create -o mountpoint="$source" "$dataset"
sudo chmod 0755 "$source"
printf 'before-snapshot\n' | sudo tee "$source/note.txt" >/dev/null
sudo chmod 0644 "$source/note.txt"
# Explicitly arrange propagation on this disposable mount, not the host root.
sudo mount --make-shared "$source"
docker run -d --name "$container" --network none --read-only --cap-drop ALL \
  --security-opt no-new-privileges --tmpfs /tmp:rw,nosuid,nodev,size=128m,mode=1777 \
  --mount "type=bind,src=$source,dst=$source,readonly,bind-propagation=rslave" \
  --mount "type=bind,src=$RUNNER_TEMP/real-zfs.test,dst=/real-zfs.test,readonly" \
  -e "TRUENAS_REAL_ZFS_SOURCE=$source" -e "TRUENAS_REAL_ZFS_DATASET=$dataset" \
  -e "TRUENAS_REAL_ZFS_SNAPSHOT=$name" terabeckup:zfs-ci sleep 600
container_started=1
# Snapshot is created AFTER starting the nonprivileged container.
sudo zfs snapshot "$dataset@$name"
printf 'after-snapshot\n' | sudo tee "$source/note.txt" >/dev/null
# Access from the host triggers ZFS automount. The container must see the
# propagated mount read-only; a directory lookalike or missing mount fails.
sudo stat "$source/.zfs/snapshot/$name/note.txt" >/dev/null
docker exec "$container" /real-zfs.test -test.v -test.run '^TestRealZFSContainerRoundTrip$' -test.timeout=120s
