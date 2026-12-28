# TeraBeckup — Phase 1

Experimental TrueNAS SCALE cloud backup project; not production-ready.

## Build and test

On a healthy Linux Docker host (or WSL2/Docker Desktop), clone this repository. Do not mount any real datasets. Use a separate TeraBox test account: the unofficial adapter receives your account session.

    docker compose build
    docker compose run --rm poc terabackup-local-test
    docker compose run --rm poc terabox-login
    docker compose run --rm poc terabackup-test

Scan the login QR with the official mobile app. Never share credentials, QR codes, rclone.conf, or test repository passwords. The named Docker volume retains credentials and test artifacts. Do not delete it if you want to restore the test data.

The local smoke test exercises the same backup and restore logic using rclone's local backend, not TeraBox. The real test uses a unique cloud directory under TeraBackup-POC. It checks raw upload/download, deletion of its own probe, two backup versions, byte-identical restored trees, and full repository integrity without local cache. Dedupe statistics are reported. The real-cloud interruption and retention tests were performed manually; see the results below.

The unofficial adapter is pinned to the tested upstream commit 38482fe6bdabae350c627a43d3a4f57691bfb725. The build prints the actual revision. This pin is not a security audit. Other build inputs are not fully pinned.

Upstream: https://github.com/mill-master/rclone-terabox


## Phase 1 manual real-cloud validation — 2026-12-06

Environment: GitHub Codespaces, Linux amd64, restic 0.18.0, rclone v1.75.0-DEV, upstream commit as pinned above. Synthetic data only. Results reported from the operator's terminal:

- QR login succeeded after two expired QR sessions; 1 TiB quota reported.
- 16 MiB upload/download SHA-256 matched; test object deletion succeeded.
- Version 1 stored 16.003 MiB; version 2 stored 1.002 MiB additional data for a 33 MiB source. Both restored byte-identically; full data check passed.
- A timeout/INT interrupted a backup. No incomplete snapshot was published; a lock remained because the rclone stdio connection closed before cleanup. After operator confirmed exclusive access and manually removed the lock in the disposable repository, full data check, 64 MiB retry, restore and byte comparison passed. This does not establish automatic stale-lock recovery or hard power-loss safety.
- Forget removed v1; prune requires at least two backend connections. Dry run and actual prune succeeded at two connections. Remaining v2 and 64 MiB snapshot restored byte-identically; full read-data check passed (9 packs). Objects fell from 18 to 14; live repository size fell from 84,955,368 to 84,952,231 bytes. Cloud trash/quota reclamation was not measured.
- Repeated Go HTTP idle-channel notices during restore did not prevent successful restoration. Root cause remains unresolved.

## Phase 2 requirements / production blockers

Serialize repository operations; use a stable backup identity, explicit state and durable job history; distinguish canceled/failed/successful operations; use at least two connections for prune; do not automatically force-remove locks. Require explicit verification of exclusive ownership before any forced unlock. Retention and deletion must be opt-in and scoped. Protect credentials and recovery password independently of the NAS. Add fresh-environment recovery, hard interruption and interrupted prune tests, large/many-file benchmarks, authentication expiry/reconnect tests, HTTP issue investigation, dependency/license/security review, and TrueNAS integration tests before real data. The adapter is unofficial; provider availability and terms are external dependencies. A TeraBox repository must not be the only copy of important data.

## Backup Engine development

See [Phase 2 design and progress](docs/phase-2.md). The authenticated Go service supports queued Restic operations, schedules, cancellation, progress and conservative recovery gates. It is still experimental. See the isolated local demo below.


### Run the Phase 2 Docker demo

Use a healthy development host or Codespaces. The demo has its own persistent volume and local synthetic data; it does not reuse the TeraBox PoC volume.

    docker compose -f compose.engine.yaml build
    docker compose -f compose.engine.yaml run --rm engine engine-demo-init
    docker compose -f compose.engine.yaml up -d --no-build
    docker compose -f compose.engine.yaml run --rm engine engine-demo-test

The last command initializes a local encrypted repository if needed, backs up synthetic data through the HTTP API, restores it, compares bytes and checks the repository. Prune is preview-only. To stop the service without deleting its state:

    docker compose -f compose.engine.yaml stop engine

Do not publish port 8080. Keep Codespaces port visibility private. The service uses HTTP with a bearer token on loopback or the isolated demo Docker network only. Do not mount real datasets or use production TeraBox credentials.


## TrueNAS integration (Phase 3 development)

See [Phase 3 architecture and validation plan](docs/phase-3.md). The optional TrueNAS mode targets 25.10.x and remains disabled unless explicitly enabled. The existing local demo still works without any NAS. For read-only discovery, use the `truenas-discover` command with a separate private connection config. See the experimental Compose template and examples; do not deploy them to a degraded or production pool. Real ZFS mount visibility, permissions, service-account roles and physical NAS tests remain open.

## Web UI development

The Go service embeds its own browser UI at `/`. Use the isolated local demo and open http://127.0.0.1:8080 (private Codespaces forwarding only). Enter the private demo API token locally; the browser keeps it in memory only. See [Phase 4](docs/phase-4.md). No public deployment or real data yet.

## Emergency rescue (experimental candidate)

See [Emergency rescue](docs/emergency-rescue.md). Only manually confirmed, separately approved read-only datasets on a readable pool; no automatic retries, changes to source, or production certification.
