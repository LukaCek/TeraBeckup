#!/usr/bin/env python3
"""Destructive process interruption only in a disposable local CI fixture."""
import hashlib
import json
import os
from pathlib import Path
import secrets
import shutil
import signal
import subprocess
import tempfile
import time
import urllib.error
import urllib.request

if os.environ.get("GITHUB_ACTIONS") != "true" or os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted":
    raise SystemExit("Requires a disposable GitHub-hosted runner")
os.umask(0o077)
ROOT = Path(tempfile.mkdtemp(prefix="tb-recovery-", dir=os.environ["RUNNER_TEMP"])).resolve()
BIN = os.environ["TB_RECOVERY_BINARY"]
RESTIC = "/usr/bin/restic"
URL = "http://127.0.0.1:18081"
service = None
child = None

def wait_for(predicate, seconds=60):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        value = predicate()
        if value:
            return value
        time.sleep(0.05)
    raise AssertionError("fixture condition timed out")

def config(dir, repo, source, restore, password, name):
    token = secrets.token_urlsafe(32)
    (dir / "token").write_text(token + "\n")
    (dir / "engine.json").write_text(json.dumps({
        "version": 1, "api_token_file": str(dir / "token"),
        "repositories": [{"id": name, "location": str(repo), "password_file": str(password),
                           "source_roots": [str(source)], "restore_root": str(restore)}]
    }))
    return token

def command(dir, restic=RESTIC):
    return [BIN, "-state-dir", str(dir / "state"), "-config", str(dir / "engine.json"),
            "-restic", str(restic), "-listen", "127.0.0.1:18081", "serve"]

def call(token, endpoint, body=None, method=None):
    raw = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(URL + endpoint, data=raw, method=method,
        headers={"Authorization": "Bearer " + token, "Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=5) as response:
        return json.load(response)

def start(dir, token, restic=RESTIC):
    global service
    assert service is None
    service = subprocess.Popen(command(dir, restic), stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    def ready():
        if service.poll() is not None:
            raise AssertionError("service failed to start")
        try:
            return call(token, "/v1/health")["status"] == "ok"
        except (OSError, urllib.error.URLError):
            return False
    wait_for(ready, 20)

def stop(hard=False):
    global service
    if service is None:
        return
    if service.poll() is None:
        service.send_signal(signal.SIGKILL if hard else signal.SIGTERM)
        try:
            service.wait(timeout=30)
        except subprocess.TimeoutExpired:
            service.kill()
            service.wait(timeout=10)
            raise
    service = None

def job(token, name, kind, **kwargs):
    j = call(token, "/v1/jobs", {"repository": name, "kind": kind, **kwargs})
    return j["id"]

def completed(token, id):
    def poll():
        j = call(token, "/v1/jobs/" + str(id))
        if j["state"] in ("failed", "canceled", "interrupted"):
            raise AssertionError("job failed: " + j["result_code"])
        return j if j["state"] == "succeeded" else False
    return wait_for(poll, 120)

def alive(pid):
    try:
        # A zombie has no running code, file descriptors, or repository lock ownership.
        return Path("/proc", str(pid), "stat").read_text().rsplit(")", 1)[1].split()[0] != "Z"
    except FileNotFoundError:
        return False

def own_restic(pid):
    try:
        cmdline = Path("/proc", str(pid), "cmdline").read_bytes()
        return str(ROOT / "repo").encode() in cmdline and b"backup\x00" in cmdline and os.getpgid(pid) == pid
    except (OSError, ProcessLookupError):
        return False

def sha(path):
    with path.open("rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()

def main():
    global child
    source, restore, repo, password = [ROOT / x for x in ("source", "restore", "repo", "password")]
    source.mkdir(); restore.mkdir()
    password.write_text(secrets.token_urlsafe(32) + "\n")
    (source / "note.txt").write_bytes(b"baseline data before interruption\n")
    files = source / "many-files"; files.mkdir()
    for i in range(300):
        (files / f"note {i:03}.txt").write_bytes(f"synthetic file {i}\n".encode())
    (source / "relative-link").symlink_to("note.txt")
    token = config(ROOT, repo, source, restore, password, "demo")
    wrapper = ROOT / "restic-wrapper"
    wrapper.write_text("""#!/bin/sh
set -eu
here=$(dirname "$0")
for arg in "$@"; do
  if [ "$arg" = backup ] && [ -f "$here/interrupt-next" ]; then
    printf '%s\\n' "$$" > "$here/backup.pid"
    break
  fi
done
exec /usr/bin/restic "$@"
""")
    wrapper.chmod(0o700)
    start(ROOT, token, wrapper)
    completed(token, job(token, "demo", "init"))
    old = completed(token, job(token, "demo", "backup", source=str(source)))["snapshot_id"]
    assert len(old) == 64
    assert not list((repo / "locks").iterdir()), "unexpected initial lock"
    with (source / "large.bin").open("wb") as f:
        for _ in range(256):
            f.write(os.urandom(1024 * 1024))
    large_hash = sha(source / "large.bin")
    (ROOT / "interrupt-next").touch()
    interrupted = job(token, "demo", "backup", source=str(source))
    def locked_child():
        if not (ROOT / "backup.pid").exists() or not list((repo / "locks").iterdir()):
            return False
        pid = int((ROOT / "backup.pid").read_text())
        return pid if own_restic(pid) else False
    child = wait_for(locked_child, 30)
    os.killpg(child, signal.SIGSTOP)
    assert call(token, f"/v1/jobs/{interrupted}")["state"] == "running"
    stop(hard=True)
    os.killpg(child, signal.SIGKILL)
    wait_for(lambda: not alive(child), 15)
    child = None
    (ROOT / "interrupt-next").unlink()
    attempt = subprocess.run(command(ROOT, wrapper), capture_output=True, text=True, timeout=15)
    assert attempt.returncode != 0 and "requires operator recovery" in attempt.stderr
    subprocess.run([BIN, "-state-dir", str(ROOT / "state"), "-job-id", str(interrupted),
                    "-confirm-exclusive", "recover-offline"], check=True, stdout=subprocess.DEVNULL)
    # This fixture has verified exclusive process ownership. Ordinary Restic
    # stale unlock only; never --remove-all or any lock bypass.
    subprocess.run([RESTIC, "--repo", str(repo), "--password-file", str(password), "unlock"],
                   check=True, stdout=subprocess.DEVNULL)
    start(ROOT, token, wrapper)
    failed = call(token, f"/v1/jobs/{interrupted}")
    assert failed["state"] == "interrupted"
    assert len(call(token, "/v1/blocks")) == 1
    queued = job(token, "demo", "backup", source=str(source))
    time.sleep(2)
    assert call(token, f"/v1/jobs/{queued}")["state"] == "queued"
    rec = call(token, "/v1/repositories/demo/recovery-check", {"confirmed": True})
    completed(token, rec["id"])
    new = completed(token, queued)["snapshot_id"]
    assert new != old and len(new) == 64
    assert call(token, "/v1/blocks") == []
    completed(token, job(token, "demo", "catalog"))
    entries = call(token, "/v1/repositories/demo/snapshots")["entries"]
    assert {x["id"] for x in entries} >= {old, new}
    print("PASS hard interruption, startup refusal, explicit recovery and queued retry", flush=True)
    stop()

    # Fresh installation: only encrypted repository bytes and its password.
    # No original database, job history, config or source tree is reused.
    fresh = ROOT / "fresh"; fresh.mkdir()
    fresh_repo = fresh / "repo"; shutil.copytree(repo, fresh_repo)
    fresh_pass = fresh / "password"; shutil.copyfile(password, fresh_pass); fresh_pass.chmod(0o600)
    fresh_source = fresh / "empty-source"; fresh_source.mkdir()
    fresh_restore = fresh / "restore"; fresh_restore.mkdir()
    fresh_token = config(fresh, fresh_repo, fresh_source, fresh_restore, fresh_pass, "fresh")
    start(fresh, fresh_token)
    assert call(fresh_token, "/v1/jobs") == []
    completed(fresh_token, job(fresh_token, "fresh", "catalog"))
    assert {x["id"] for x in call(fresh_token, "/v1/repositories/fresh/snapshots")["entries"]} >= {old, new}
    for snap, folder in [(old, "v1"), (new, "v2")]:
        target = fresh_restore / folder
        completed(fresh_token, job(fresh_token, "fresh", "restore", snapshot=snap, target=str(target)))
        restored = target / str(source).lstrip("/")
        assert (restored / "note.txt").read_bytes() == (source / "note.txt").read_bytes()
        for original in files.iterdir():
            assert (restored / "many-files" / original.name).read_bytes() == original.read_bytes()
        assert os.readlink(restored / "relative-link") == "note.txt"
        if snap == old:
            assert not (restored / "large.bin").exists()
        else:
            assert sha(restored / "large.bin") == large_hash
    completed(fresh_token, job(fresh_token, "fresh", "check"))
    print("PASS independent repository restore, 300 files, symlink, 256 MiB SHA-256, full check", flush=True)

try:
    main()
finally:
    try:
        if child is not None and alive(child) and own_restic(child):
            os.killpg(child, signal.SIGKILL)
            wait_for(lambda: not alive(child), 15)
        stop()
    finally:
        shutil.rmtree(ROOT)
