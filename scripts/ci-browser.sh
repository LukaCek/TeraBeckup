#!/usr/bin/env bash
# Uses synthetic data and a new local repository only.
set -euo pipefail
[[ "${GITHUB_ACTIONS:-}" == true && "${RUNNER_ENVIRONMENT:-}" == github-hosted ]] || {
  echo "This fixture requires a disposable GitHub-hosted runner." >&2; exit 1;
}
: "${RUNNER_TEMP:?}"
umask 077
root=$(mktemp -d "$RUNNER_TEMP/tb-browser.XXXXXXXX")
pid=""
cleanup(){
 rc=$?
 trap - EXIT
 if [[ -n "$pid" ]]; then kill -TERM "$pid" 2>/dev/null || true; wait "$pid" || true; fi
 if [[ "$rc" != 0 ]]; then echo "Browser integration failed. Synthetic engine status:"; tail -n 15 "$root/engine.log" 2>/dev/null || true; fi
 rm -rf -- "$root"
 exit "$rc"
}
trap cleanup EXIT
export TB_BROWSER_ROOT="$root"
export TB_BROWSER_URL="http://127.0.0.1:18080"
python3 - <<'PY'
import os, json, secrets
from pathlib import Path
root = Path(os.environ["TB_BROWSER_ROOT"])
for name in ("source", "restore"):
    (root/name).mkdir(mode=0o700)
(root/"source/note.txt").write_bytes(b"TeraBeckup browser fixture\n")
(root/"password").write_text(secrets.token_urlsafe(32)+"\n")
(root/"token").write_text(secrets.token_urlsafe(32)+"\n")
(root/"engine.json").write_text(json.dumps({
 "version":1,"api_token_file":str(root/"token"),"repositories":[{
 "id":"demo","location":str(root/"repo"),"password_file":str(root/"password"),
 "source_roots":[str(root/"source")],"restore_root":str(root/"restore")
 }]}))
PY
restic --repo "$root/repo" --password-file "$root/password" init >/dev/null
CGO_ENABLED=1 go build -o "$root/terabeckup" ./cmd/terabeckup
"$root/terabeckup" -state-dir "$root/state" -config "$root/engine.json" -listen 127.0.0.1:18080 serve >"$root/engine.log" 2>&1 &
pid=$!
ready=0
for i in $(seq 1 40); do
  if curl --silent --max-time 2 --fail "$TB_BROWSER_URL/" >/dev/null; then ready=1; break; fi
  kill -0 "$pid" || exit 1
  sleep 1
done
[[ "$ready" == 1 ]]
node internal/api/webtests/browser.cjs

# Verify the separate first-run wizard without a live cloud or NAS.
bash scripts/ci-setup.sh
bash scripts/ci-web-recovery.sh
