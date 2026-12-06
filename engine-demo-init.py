#!/usr/bin/env python3
"""Create private local-only demo data. Never modifies an existing config."""
import json
import os
import secrets
from pathlib import Path

os.umask(0o077)
root = Path("/work")
config = root / "engine.json"
if config.exists() or config.is_symlink():
    raise SystemExit("Demo config already exists. Refusing to overwrite it.")
source = root / "demo-source"
restore = root / "demo-restore"
secret_dir = root / "demo-secrets"
repo = root / "demo-repo"
state = root / "demo-state"
for p in (source, restore, secret_dir, repo, state):
    if p.exists() or p.is_symlink():
        raise SystemExit("Demo paths already exist; refusing to reuse partial state.")
for p in (source, restore, secret_dir):
    p.mkdir(mode=0o700)
password = secret_dir / "restic.password"
token = secret_dir / "api.token"
password.write_text(secrets.token_urlsafe(32) + "\n")
token.write_text(secrets.token_urlsafe(32) + "\n")
(source / "example.txt").write_text("TeraBeckup synthetic demo data\n")
with config.open("x") as f:
    json.dump({
        "version": 1,
        "api_token_file": str(token),
        "repositories": [{
            "id": "demo",
            "location": str(repo),
            "password_file": str(password),
            "source_roots": [str(source)],
            "restore_root": str(restore)
        }]
    }, f, indent=2)
print("Local demo initialized. No cloud account or real datasets used.")
