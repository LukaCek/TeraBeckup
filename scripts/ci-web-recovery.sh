#!/usr/bin/env bash
# Real Restic; fake TeraBox transport and QR enrollment. Never use live credentials.
set -euo pipefail
umask 077
root=$(mktemp -d "${RUNNER_TEMP:-/tmp}/tb-web-recovery.XXXXXXXX")
export TB_WEB_RECOVERY_ROOT="$root"
pid=""
cleanup(){
 rc=$?
 if [[ -n "$pid" ]];then kill -TERM "$pid" 2>/dev/null || true;wait "$pid" || true;fi
 if [[ "$rc" != 0 ]];then tail -30 "$root/app.log" 2>/dev/null || true;fi
 rm -rf -- "$root"
}
trap cleanup EXIT
mkdir -p "$root/state/enrollment" "$root/fixture" "$root/source" "$root/restore"
printf '[terabox]\n# synthetic test fixture\n' >"$root/state/enrollment/terabox-enrolled.conf"
printf 'Web recovery proof\n' >"$root/fixture/proof.txt"
name=account-v1-0123456789abcdef0123456789abcdef
location="rclone:terabox:TeraBeckup/$name"
restic=$(command -v restic)
python3 - "$location" <<'PY'
import os,json,secrets,sys,base64,hashlib
from pathlib import Path
root=Path(os.environ["TB_WEB_RECOVERY_ROOT"])
(root/"token").write_text(secrets.token_urlsafe(32)+"\n")
(root/"plan.json").write_text(json.dumps({"version":1,"api_token_file":str(root/"token"),"source":str(root/"source"),"restore_root":str(root/"restore")}))
key=hashlib.pbkdf2_hmac("sha256",b"Original recovery fixture password",b"TeraBeckup/Restic/account-v1\x00"+sys.argv[1].encode(),600000,32)
(root/"fixture-password").write_bytes(base64.urlsafe_b64encode(key).rstrip(b"=")+b"\n")
PY
"$restic" --no-cache --repo "$root/repo" --password-file "$root/fixture-password" init >/dev/null
"$restic" --no-cache --repo "$root/repo" --password-file "$root/fixture-password" backup "$root/fixture" >/dev/null
rm "$root/fixture-password"
cat >"$root/rclone-test" <<SH
#!/bin/sh
set -eu
test "\$1" = --config
test "\$2" = '$root/state/enrollment/terabox-enrolled.conf'
test "\$3" = lsf
test "\$4" = --dirs-only
test "\$5" = terabox:TeraBeckup
printf '%s/\\n' '$name' 'unrelated-folder'
SH
cat >"$root/restic-test" <<SH
#!/bin/sh
set -eu
test "\$3" = '$location'
test "\$RCLONE_CONFIG" = '$root/state/enrollment/terabox-enrolled.conf'
key=\$5
shift 11
case "\$1" in snapshots|restore) ;; *) exit 99;; esac
exec '$restic' --no-cache --repo '$root/repo' --password-file "\$key" "\$@"
SH
chmod 700 "$root/rclone-test" "$root/restic-test"
go build -o "$root/terabeckup" ./cmd/terabeckup
(
 child=""
 trap 'if [[ -n "$child" ]];then kill -TERM "$child" 2>/dev/null || true;wait "$child" || true;fi;exit 0' TERM INT
 opts=(-state-dir "$root/state" -listen 127.0.0.1:18084 -local-account -restic "$root/restic-test" -rclone "$root/rclone-test")
 "$root/terabeckup" "${opts[@]}" -setup-plan "$root/plan.json" setup &
 child=$!;wait "$child"
 "$root/terabeckup" "${opts[@]}" -config "$root/state/engine.json" serve &
 child=$!;wait "$child"
) >"$root/app.log" 2>&1 &
pid=$!
for _ in $(seq 1 30);do
 if curl --silent --fail http://127.0.0.1:18084/ >/dev/null;then break;fi
 kill -0 "$pid";sleep 1
done
node internal/api/webtests/recovery.test.cjs
