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
