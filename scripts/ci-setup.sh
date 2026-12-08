#!/usr/bin/env bash
# Synthetic enrollment only: does not contact TeraBox or access a NAS.
set -euo pipefail
umask 077
root=$(mktemp -d "${RUNNER_TEMP:-/tmp}/tb-setup.XXXXXXXX")
pid=""
cleanup(){
 if [[ -n "$pid" ]]; then kill -TERM "$pid" 2>/dev/null || true; wait "$pid" || true; fi
 rm -rf -- "$root"
}
trap cleanup EXIT
export TB_SETUP_ROOT="$root"
mkdir -p "$root/state/enrollment" "$root/source" "$root/restore"
printf '[terabox]\n# synthetic test fixture\n' >"$root/state/enrollment/terabox-enrolled.conf"
python3 - <<'PY'
import os,json,secrets
from pathlib import Path
root=Path(os.environ["TB_SETUP_ROOT"])
(root/"token").write_text(secrets.token_urlsafe(32)+"\n")
(root/"plan.json").write_text(json.dumps({"version":1,"api_token_file":str(root/"token"),"source":str(root/"source"),"restore_root":str(root/"restore")}))
PY
go build -o "$root/terabeckup" ./cmd/terabeckup
"$root/terabeckup" -state-dir "$root/state" -setup-plan "$root/plan.json" -listen 127.0.0.1:18081 setup >"$root/setup.log" 2>&1 &
pid=$!
ready=0
for i in $(seq 1 30); do
 if curl --silent --max-time 2 --fail "http://127.0.0.1:18081/" >/dev/null; then ready=1;break;fi
 kill -0 "$pid" || { cat "$root/setup.log";exit 1; }
 sleep 1
done
[[ "$ready" == 1 ]]
node internal/api/webtests/setup.test.cjs

# Start a second fresh synthetic instance and exercise the real handoff.
kill -TERM "$pid"
wait "$pid"
pid=""
mkdir -p "$root/account-state/enrollment"
printf '[terabox]\n# synthetic test fixture\n' >"$root/account-state/enrollment/terabox-enrolled.conf"
(
  child=""
  trap 'if [[ -n "$child" ]]; then kill -TERM "$child" 2>/dev/null || true; wait "$child" || true; fi; exit 0' TERM INT
  "$root/terabeckup" -state-dir "$root/account-state" -setup-plan "$root/plan.json" -listen 127.0.0.1:18082 -local-account setup &
  child=$!
  wait "$child"
  "$root/terabeckup" -state-dir "$root/account-state" -config "$root/account-state/engine.json" -listen 127.0.0.1:18082 -local-account serve &
  child=$!
  wait "$child"
) >"$root/account.log" 2>&1 &
pid=$!
ready=0
for i in $(seq 1 30); do
 if curl --silent --max-time 2 --fail "http://127.0.0.1:18082/" >/dev/null; then ready=1;break;fi
 kill -0 "$pid" || { cat "$root/account.log";exit 1; }
 sleep 1
done
[[ "$ready" == 1 ]]
node internal/api/webtests/onboarding.test.cjs
