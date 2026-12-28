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
rescue="/mnt/$pool/rescue"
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
sudo install -d -m 0777 "$source/write-probe"
# A second disposable filesystem for read-only emergency recovery. The
# permission-denied synthetic file proves partial outcomes without disk damage.
sudo zfs create -o mountpoint="$rescue" "$pool/rescue"
sudo chmod 0755 "$rescue"
sudo install -d -m 0777 "$rescue/write-probe"
printf 'readable emergency file\n' | sudo tee "$rescue/readable.txt" >/dev/null
sudo chmod 0644 "$rescue/readable.txt"
printf 'synthetically unreadable\n' | sudo tee "$rescue/unreadable.txt" >/dev/null
sudo chmod 0000 "$rescue/unreadable.txt"
# Explicitly arrange propagation on this disposable mount, not the host root.
sudo mount --make-shared "$source"
start_container() {
  docker run -d --name "$container" --network none --read-only --cap-drop ALL \
    --security-opt no-new-privileges --tmpfs /tmp:rw,nosuid,nodev,size=128m,mode=1777 \
    --mount "type=bind,src=$source,dst=$source,readonly,bind-propagation=rslave" \
    --mount "type=bind,src=$rescue,dst=$rescue,readonly" \
    --mount "type=bind,src=$RUNNER_TEMP/real-zfs.test,dst=/real-zfs.test,readonly" \
    -e "TRUENAS_REAL_ZFS_SOURCE=$source" -e "TRUENAS_REAL_ZFS_DATASET=$dataset" \
    -e "TRUENAS_REAL_ZFS_SNAPSHOT=$name" -e "TRUENAS_REAL_ZFS_RESCUE=$rescue" terabeckup:zfs-ci sleep 600
  container_started=1
}

show_mounts() {
  echo "=== HOST: dataset and snapshot mountinfo ==="
  sudo awk -v p="$source" 'index($0,p) {print}' /proc/self/mountinfo
  echo "=== CONTAINER: before snapshot path access ==="
  docker exec "$container" cat /proc/self/mountinfo | awk -v p="$source" 'index($0,p) {print}'
  docker exec "$container" stat -L "$source/.zfs/snapshot/$name/note.txt" || true
  echo "=== CONTAINER: after snapshot path access ==="
  docker exec "$container" cat /proc/self/mountinfo | awk -v p="$source" 'index($0,p) {print}'
}

run_test() {
  docker exec "$container" /real-zfs.test -test.v -test.run '^TestRealZFSContainerRoundTrip$' -test.timeout=120s
}

start_container
# Create snapshot after startup, mutate the live file, and trigger host automount.
sudo zfs snapshot "$dataset@$name"
printf 'after-snapshot\n' | sudo tee "$source/note.txt" >/dev/null
sudo stat "$source/.zfs/snapshot/$name/note.txt" >/dev/null
show_mounts
if run_test; then
  echo "PASS: dynamic snapshot propagation"
else
  echo "FAIL: dynamic snapshot propagation; trying independent static-mount control"
  # This control cannot turn the dynamic failure into a pass. It distinguishes
  # propagation from a mount identity / Restic problem without changing policy.
  docker rm -f "$container" >/dev/null
  container_started=0
  sudo stat "$source/.zfs/snapshot/$name/note.txt" >/dev/null
  start_container
  show_mounts
  if run_test; then
    echo "PASS: static control only; dynamic propagation is still unresolved"
  else
    echo "FAIL: static mount control"
  fi
  exit 1
fi
