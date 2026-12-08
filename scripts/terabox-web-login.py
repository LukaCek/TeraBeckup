#!/usr/bin/env python3
"""Private staging adapter for the pinned upstream login helper."""
import contextlib
import base64
import json
import os
import runpy
import subprocess
import sys

def emit(state, **fields):
    print(json.dumps({"state": state, **fields}), flush=True)

def main():
    os.umask(0o077)
    candidate = sys.argv[1]
    upstream = runpy.run_path("/usr/local/bin/terabox-login")
    session = upstream["Session"]("en")
    with contextlib.redirect_stdout(sys.stderr):
        origin, page, state, png = upstream["start"](session, upstream["LOGIN_PAGE"])
    if len(png) > 256 * 1024:
        raise ValueError("QR too large")
    emit("scan", qr_png=base64.b64encode(png).decode("ascii"))
    with contextlib.redirect_stdout(sys.stderr):
        cookie, _ = upstream["poll"](session, origin, page, state, 180)
    emit("verifying")
    # Write only a single literal INI value; no secret in command arguments.
    if not isinstance(cookie, str) or not cookie or len(cookie) > 16384 or any(ord(c) < 33 or ord(c) > 126 for c in cookie):
        raise ValueError("invalid session token")
    with open(candidate, "x", encoding="ascii") as f:
        f.write("[terabox]\ntype = terabox\ncookie = " + cookie + "\ndomain = https://www.nephobox.com\n")
        f.flush()
        os.fsync(f.fileno())
    subprocess.run(["/usr/local/bin/rclone", "about", "terabox:", "--json"],
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=40, check=True)
    emit("verified")

if __name__ == "__main__":
    try:
        main()
    except (Exception, SystemExit):
        sys.exit(1)
