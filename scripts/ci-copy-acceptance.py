#!/usr/bin/env python3
"""Exercise the API on a disposable local repository and synthetic files only."""

import contextlib
import json
import os
from pathlib import Path
import random
import secrets
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request


@contextlib.contextmanager
def engine(binary, restic, root, repository_config):
    token = secrets.token_urlsafe(32)
    token_file = root / "token"
    token_file.write_text(token + "\n")
    token_file.chmod(0o600)
    config = root / "engine.json"
    config.write_text(json.dumps({
        "version": 1,
        "api_token_file": str(token_file),
        "repositories": [repository_config],
    }))
    config.chmod(0o600)
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

    def api(path, payload=None):
        data = None if payload is None else json.dumps(payload).encode()
        req = urllib.request.Request(
            f"http://127.0.0.1:{port}/v1{path}", data=data,
            headers={"Authorization": "Bearer " + token, "Content-Type": "application/json"},
        )
        with opener.open(req, timeout=5) as response:
            return json.load(response)

    with (root / "log").open("w+") as log:
        proc = subprocess.Popen([
            binary, "-restic", str(restic), "-listen", f"127.0.0.1:{port}",
            "-state-dir", str(root / "state"), "-config", str(config), "serve",
        ], stdout=log, stderr=log)
        try:
            def ready():
                try:
                    return api("/health").get("status") == "ok"
                except (OSError, urllib.error.URLError):
                    if proc.poll() is not None:
                        raise RuntimeError("engine exited at startup")
                    return False
            until(ready, "engine readiness")
            yield api
        except BaseException:
            log.seek(0)
            print(log.read()[-3000:], file=sys.stderr)
            raise
        finally:
            proc.terminate()
            try:
                proc.wait(timeout=25)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()


def until(predicate, what):
    end = time.monotonic() + 90
    while time.monotonic() < end:
        result = predicate()
        if result:
            return result
        time.sleep(0.1)
    raise RuntimeError(f"timeout waiting for {what}")


def wait_job(api, job, expected, code=None):
    def terminal():
        current = api(f"/jobs/{job['id']}")
        return current if current["state"] not in ("queued", "running") else None
    outcome = until(terminal, f"job {job['id']}")
    if outcome["state"] != expected or code and outcome.get("result_code") != code:
        raise RuntimeError(f"unexpected job state: {outcome['state']}, {outcome.get('result_code')}")
    return outcome


def private_token(path):
    path.write_text(secrets.token_urlsafe(32) + "\n")
    path.chmod(0o600)


def acceptance(binary, restic):
    with tempfile.TemporaryDirectory(prefix="terabeckup-copy-acceptance-") as work:
        root = Path(work).resolve()
        source, restored, fresh, origin = (root / n for n in ("source", "restored", "fresh", "origin"))
        for path in (source, restored, fresh, origin):
            path.mkdir(mode=0o700)
        photos = source / "fixture"
        photos.mkdir()
        for i in range(1024):
            (photos / f"{i:04d}").write_bytes(f"synthetic file {i}\n".encode())
        rng = random.Random(919)
        with (source / "large.bin").open("wb") as file:
            for _ in range(32):
                file.write(rng.randbytes(1024 * 1024))
        password = origin / "password"
        private_token(password)
        location = root / "repository"
        wrapper, gate, marker = (origin / n for n in ("restic-wrapper", "pause", "started"))
        wrapper.write_text(
            "#!" + sys.executable + "\nimport os, signal, sys\nfrom pathlib import Path\n"
            f"if 'backup' in sys.argv[1:] and Path({str(gate)!r}).exists():\n"
            f" Path({str(marker)!r}).touch()\n signal.pause()\n"
            f"os.execv({restic!r}, [{restic!r}, *sys.argv[1:]])\n"
        )
        wrapper.chmod(0o700)
        config = {
            "id": "test", "location": str(location), "password_file": str(password),
            "source_roots": [str(source)], "restore_root": str(restored),
        }
        with engine(binary, wrapper, origin, config) as api:
            wait_job(api, api("/jobs", {"kind": "init", "repository": "test"}), "succeeded")
            spec = {"kind": "backup", "repository": "test", "source": str(source)}
            gate.touch()
            pending = api("/jobs", spec)
            until(marker.exists, "controlled pause of backup job")
            api(f"/jobs/{pending['id']}/cancel", {})
            wait_job(api, pending, "canceled", "cancel_requested")
            if not api("/blocks"):
                raise RuntimeError("canceled backup did not place a recovery block")
            gate.unlink()
            check = api("/repositories/test/recovery-check", {"confirmed": True})
            wait_job(api, check, "succeeded")
            if api("/blocks"):
                raise RuntimeError("successful explicit check did not clear the block")
            completed = wait_job(api, api("/jobs", spec), "succeeded")
            snapshot = completed["snapshot_id"]

        # Start with no original application state and no configured source.
        recovery_password = fresh / "password"
        recovery_password.write_bytes(password.read_bytes())
        recovery_password.chmod(0o600)
        target = restored / "clean"
        config = {
            "id": "test", "location": str(location), "password_file": str(recovery_password),
            "restore_only": True, "source_roots": [], "restore_root": str(restored),
        }
        with engine(binary, restic, fresh, config) as api:
            wait_job(api, api("/jobs", {"kind": "catalog", "repository": "test"}), "succeeded")
            entries = api("/repositories/test/snapshots")["entries"]
            if [entry["id"] for entry in entries] != [snapshot]:
                raise RuntimeError("fresh instance did not see exactly the completed snapshot")
            wait_job(api, api("/jobs", {
                "kind": "restore", "repository": "test", "snapshot": snapshot, "target": str(target),
            }), "succeeded", "restore_verified")

        report = json.loads(subprocess.check_output([
            binary, "-compare-source", str(source), "-compare-restored",
            str(target / str(source).lstrip("/")), "compare-restored-copy",
        ], text=True, timeout=90))
        if not report["match"] or report["source_entries"] != 1026 or report["differences"]:
            raise RuntimeError("synthetic staged source and clean restore do not match")
        print("PASS canceled job, explicit recovery check, clean restore and exact file comparison")


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit("usage: ci-copy-acceptance.py /path/to/terabeckup /path/to/restic")
    acceptance(*(str(Path(path).resolve(strict=True)) for path in sys.argv[1:]))
