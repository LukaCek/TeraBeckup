#!/usr/bin/env bash
# Exercises the packaged command with synthetic account state and no NAS.
set -euo pipefail
image=${1:?candidate image tag required}
root=$(mktemp -d)
container=""
cleanup(){
 if [[ -n "$container" ]]; then docker rm -f "$container" >/dev/null 2>&1 || true;fi
 sudo rm -rf -- "$root"
}
trap cleanup EXIT
umask 077
mkdir -p "$root/state/enrollment" "$root/source" "$root/restore"
printf '[terabox]\n# CI synthetic enrollment only\n' >"$root/state/enrollment/terabox-enrolled.conf"
printf '{"version":1,"source":"/work/source","restore_root":"/work/restore"}\n' >"$root/setup-plan.json"
# The fixture has no NAS or live cloud connections. Source and restore must
# be outside private engine state, but may be in the same disposable volume.
sudo chown -R 10001:10001 "$root"
container=$(docker run -d --read-only --cap-drop ALL --security-opt no-new-privileges \
  --tmpfs /tmp:rw,nosuid,nodev,size=128m \
  -p 127.0.0.1::8080 -v "$root:/work" \
  -v "$root/setup-plan.json:/run/terabeckup/setup-plan.json:ro" "$image" terabeckup-appliance)
url=http://$(docker port "$container" 8080/tcp)
cookies=$(mktemp)
# The secure test harness keeps cookies out of stdout and disposes them.
trap 'rm -f -- "$cookies"; cleanup' EXIT
wait_endpoint(){
 local endpoint=$1
 for _ in {1..30}; do
  if curl --silent --fail --max-time 2 -b "$cookies" "$url/$endpoint"; then return 0;fi
  sleep 1
 done
 docker logs "$container" >&2
 return 1
}
wait_endpoint v1/session | grep -q '"configured":false'
curl --silent --fail --max-time 5 -c "$cookies" -H "Origin: $url" \
  -H 'Content-Type: application/json' --data '{"username":"owner","password":"CI-only-synthetic-admin-password"}' "$url/v1/session/bootstrap" |
  grep -q '"authenticated":true'
wait_endpoint v1/setup | grep -q '"configured":false'
curl --silent --fail --max-time 5 -b "$cookies" -H "Origin: $url" \
  -H 'Content-Type: application/json' --data '{}' "$url/v1/setup/recovery-kit" |
  python3 -c 'import json,sys; k=json.load(sys.stdin); assert k["format"]=="terabeckup-recovery-v1" and len(k["restic_password"])==43'
curl --silent --fail --max-time 5 -b "$cookies" -H "Origin: $url" \
  -H 'Content-Type: application/json' --data '{"confirm_recovery_saved":true}' "$url/v1/setup" |
  grep -q '"configured":true'
# No docker restart: the same session and container must reach the engine.
wait_endpoint v1/health | grep -q '"status":"ok"'
wait_endpoint v1/jobs | grep -Fxq '[]'
