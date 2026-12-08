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
token=$(python3 -c 'import secrets; print(secrets.token_urlsafe(32))')
printf '%s\n' "$token" >"$root/api.token"
printf '[terabox]\n# CI synthetic enrollment only\n' >"$root/state/enrollment/terabox-enrolled.conf"
printf '{"version":1,"api_token_file":"/work/api.token","source":"/work/source","restore_root":"/work/restore"}\n' >"$root/setup-plan.json"
# The fixture has no NAS or live cloud connections. Source and restore must
# be outside private engine state, but may be in the same disposable volume.
sudo chown -R 10001:10001 "$root"
container=$(docker run -d --read-only --cap-drop ALL --security-opt no-new-privileges \
  --tmpfs /tmp:rw,nosuid,nodev,size=128m \
  -p 127.0.0.1::8080 -v "$root:/work" \
  -v "$root/setup-plan.json:/run/terabeckup/setup-plan.json:ro" "$image" terabeckup-appliance)
url=http://$(docker port "$container" 8080/tcp)
wait_endpoint(){
 local endpoint=$1
 for _ in {1..30}; do
  if curl --silent --fail --max-time 2 -H "Authorization: Bearer $token" "$url/$endpoint"; then return 0;fi
  sleep 1
 done
 docker logs "$container" >&2
 return 1
}
wait_endpoint v1/setup | grep -q '"configured":false'
curl --silent --fail --max-time 5 -X POST -H "Authorization: Bearer $token" \
  -H 'Content-Type: application/json' --data '{"password":"CI-only-synthetic-password"}' "$url/v1/setup" |
  grep -q '"configured":true'
docker restart "$container" >/dev/null
url=http://$(docker port "$container" 8080/tcp)
wait_endpoint v1/health | grep -q '"status":"ok"'
wait_endpoint v1/jobs | grep -Fxq '[]'
