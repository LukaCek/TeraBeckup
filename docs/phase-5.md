# Phase 5 — stability and release readiness

Stacked development branch after Phase 4 browser integration. Not a production release.

## Step 5.1 — interrupted-process recovery and independent restore

Dedicated GitHub-hosted fixture uses an actual encrypted local Restic repository, 300 synthetic files, a relative symlink and a 256 MiB random file. Kills the engine and its identified local backup process group during an acquired repository lock. Checks startup refusal while a running job is recorded, explicit offline recovery, ordinary stale-lock cleanup only after verifying ownership, repository block, queued retry only after full recovery check, and old/new snapshot integrity.

Fresh state and configuration are then created using only a copy of the encrypted repository and its password. Both snapshots must restore exactly, including all small files, symlink and large-file SHA-256. No original SQLite state or original source is required for restoration.

This is a local process-loss test, not a hard NAS power-loss, remote TeraBox interruption or physical TrueNAS test. No production paths, cloud credentials, forced unlock, or destructive prune.

## Remaining release gates

- Actual browser QR scan and authentication expiry/reconnect; staged credentials are not automatically adopted.
- Safe first-run setup and repository initialization; explicit static dataset mounts and isolated restore destinations.
- Repeat real-cloud interruption and independent restore with test account, including provider limits and HTTP notices.
- Physical healthy TrueNAS integration, account roles, TLS, mount propagation and ACLs.
- Capacity limits and actual network throughput; longer realistic load tests, dependency/security review and retention policy.
- GHCR build and versioned Custom App packaging; do not mark as stable or install on degraded storage until release gates pass.
