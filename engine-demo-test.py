#!/usr/bin/env python3
"""Exercise the API through the actual isolated Docker service."""
import json
import secrets
import time
import urllib.error
import urllib.request
from pathlib import Path

root = Path("/work")
config = json.loads((root / "engine.json").read_text())
repos = config.get("repositories", [])
if (len(repos) != 1 or repos[0].get("id") != "demo"
        or repos[0].get("location") != "/work/demo-repo"
        or repos[0].get("source_roots") != ["/work/demo-source"]
        or repos[0].get("restore_root") != "/work/demo-restore"
        or config.get("api_token_file") != "/work/demo-secrets/api.token"):
    raise SystemExit("Not the local demo configuration. Refusing to run.")
token = (root / "demo-secrets" / "api.token").read_text().strip()
base = "http://engine:8080"

def request(method, path, body=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(base + path, data=data, method=method, headers={
        "Authorization": "Bearer " + token,
        "Content-Type": "application/json",
    })
    with urllib.request.urlopen(req, timeout=10) as response:
        return json.load(response)

def job(kind, **fields):
    j = request("POST", "/v1/jobs", {"repository": "demo", "kind": kind, **fields})
    deadline = time.monotonic() + 90
    while time.monotonic() < deadline:
        j = request("GET", "/v1/jobs/" + str(j["id"]))
        if j["state"] == "succeeded":
            print(f"PASS: {kind} job {j['id']}", flush=True)
            return j
        if j["state"] not in ("queued", "running"):
            raise SystemExit(f"FAIL: {kind} job {j['id']}: {j['state']} ({j.get('result_code', '')})")
        time.sleep(0.5)
    raise SystemExit(f"Timed out: {kind} job {j['id']}")

deadline = time.monotonic() + 30
while True:
    try:
        request("GET", "/v1/health")
        break
    except (urllib.error.URLError, OSError):
        if time.monotonic() >= deadline:
            raise SystemExit("Engine API not ready. Check service logs.")
        time.sleep(1)

if not (root / "demo-repo" / "config").exists():
    job("init")
backup = job("backup", source="/work/demo-source")
snapshot = backup.get("snapshot_id", "")
if len(snapshot) != 64:
    raise SystemExit("Missing full snapshot ID")
target = "/work/demo-restore/" + secrets.token_hex(8)
job("restore", snapshot=snapshot, target=target)
restored = Path(target) / "work/demo-source/example.txt"
if restored.read_bytes() != (root / "demo-source/example.txt").read_bytes():
    raise SystemExit("Restored file mismatch")
job("check")
job("prune")
print("PASS: DOCKER API BACKUP AND RESTORE (local repository, prune preview only)")
