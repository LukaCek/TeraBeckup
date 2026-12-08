# Phase 3 — TrueNAS SCALE integration (experimental)

Initial contract: TrueNAS 25.10.x JSON-RPC 2.0 over WebSocket at /api/current. Other versions are not authorized for snapshot mutations. An operator confirmed TrueNAS 25.10.6 via local read-only midclt; external TLS/auth/RBAC compatibility is still unverified. No legacy REST or insecure TLS fallback. Only read-only metadata and health diagnostics have been performed; no application mutations.

## Implemented

- Typed TLS client: private API-key file, optional private CA trust, auth.login_ex API_KEY_PLAIN, bounded I/O, no automatic mutation retries, redacted errors.
- Read-only inventory: system.version, pool.dataset.query, pool.query and alert.list. Only explicit conventional filesystem datasets under /mnt are eligible; system datasets, root pools, locked datasets and ZVOLs are excluded. Child datasets must be selected independently. No application-consistent database quiescing.
- Pool health gate: ONLINE, healthy, no warnings, no active/unknown scrub/resilver/expansion, known capacity, at least 10% and 1 GiB free. Storage alerts with warning or higher (including dismissed alerts) block all configured pools conservatively. Alert class/source matching is a heuristic, not independent SMART monitoring. If health cannot be obtained, block. Check before creation and backup, poll every 15 seconds during backup (RPC latency adds to detection time), recheck before cleanup.
- One selected dataset per repository, with expected pool GUID and exact source mount. The binding is stored in SQLite so an existing ID cannot silently switch destination/configuration/dataset. A pool GUID and local mount name are useful checks but not cryptographic proof that a remote API host is the same physical machine; configure the local NAS endpoint only.
- Create a uniquely named non-recursive ZFS snapshot, write and fsync a durable intent before mutation, verify the returned ID. Verify exact ZFS mount identity and read-only flags from Linux mountinfo for the live bind and snapshot. Back up relative tree from snapshot, stable dataset-specific Restic host identity, no crossing filesystem boundaries. No fallback to live data.
- Cleanup only after confirmed Restic summary with full snapshot ID, successful process exit, safe pool state and verified exact created snapshot ID and TXG. Non-recursive and non-deferred delete, verify absence before clearing intent. A failed/canceled/uncertain run keeps intent and snapshot if present; never automatically force-unlock or sweep orphan snapshots.
- Authenticated API GET /v1/truenas and GET /v1/truenas/pending. The original job and scheduling API submits selected dataset paths; execution routes through the snapshot-only runner.
- Experimental Compose template, sample configuration, mock TLS and fault injection tests, simulated mountinfo and local Restic round trips. These tests are not real ZFS or real TrueNAS tests.

## First real-host step: read-only discovery, no snapshots

Use a healthy development environment. The NAS owner creates a dedicated service account and a minimal role set, then generates a user-linked API key. For discovery use read-only roles documented for system.version, DATASET_READ, POOL_READ and ALERT_LIST_READ (verify exact role permissions against installed version; no snapshot writes yet). Keep the key and private JSON config out of Git and logs; file mode 0600. Trust the correct NAS TLS certificate/CA; do not disable verification.

Copy examples/truenas.connection.example.json outside the repository, replace the endpoint/user/paths and use chmod 600 on the private JSON and key file. The CA file should be independently obtained from the trusted NAS administrator. Build and run the binary on a machine that can reach the NAS over its private network:

    go build -o /tmp/terabeckup ./cmd/terabeckup
    /tmp/terabeckup -nas-config /absolute/private/truenas-connection.json truenas-discover

This only queries API metadata. Do not share the API key, rclone configuration, repository password or private config. The report lists dataset candidates, pool GUID and health, and sanitized storage alert class/severity.

## Experimental installation template (do not deploy until the failed disk is replaced and pool is healthy)

Use a fresh disposable filesystem dataset and separate private app state directory on healthy storage. No production paths, no pool root mounts, no Docker socket, no /dev/zfs, no privileged mode or CAP_SYS_ADMIN. Do not install extra packages on the TrueNAS host. Build an image on a development host and arrange trusted image delivery using the supported TrueNAS Custom App workflow. The template uses a local image tag terabeckup:phase3-dev with pull_policy: never; a release image has not been published.

    docker build -t terabeckup:phase3-dev .
    NAS_STATE_DIR=/mnt/healthy-test/state NAS_DATASET_DIR=/mnt/testpool/terabeckup-test docker compose -f compose.truenas.yaml config

The second command only renders YAML, not deployment. Review it carefully. The example config contains deliberate placeholders and enable_snapshots=false. Snapshot mode requires explicit opt-in and a real discovered pool GUID. No auto-start instructions until an operator approves a healthy test host. The state directory and secret files must be owned/readable by UID/GID 10001, with restrictive permissions (state 0700, secrets 0600), and restore root created separately within the app data. Source dataset must have ACL permissions for the service UID without broad recursive permission changes. Keep an independent recovery copy of the Restic password. The API binds loopback on the host; do not expose port 8080 publicly.

The source is bound read-only at the same host and container path with rslave propagation. Real OpenZFS automount behavior, host mount propagation, exact mountinfo source and root, non-root ACLs, snapshot visibility and TrueNAS Custom App import have NOT yet been verified. If visibility is not correct, the runner refuses the backup. Do not fix it by granting privileged access. A different mount transport may be needed after live testing.

## Offline recovery

Stop the service. Inspect the persisted job history and pending snapshot journal:

    terabeckup -state-dir /work/state -config /work/engine.json truenas-pending

If a job is still recorded running, independently verify all earlier/external processes are stopped and use the existing recover-offline command with the exact job ID. Inspect the exact dataset@name in TrueNAS; do not remove an unrelated snapshot or one with holds/clones. The app does not automatically delete uncertain snapshots. After an operator resolves the exact snapshot and confirms it is absent on the correct healthy pool:

    terabeckup -state-dir /work/state -config /work/engine.json -repository sample -confirm-exclusive truenas-reconcile

This command requires the local owner lock, no running job, correct configuration binding, matching pool GUID and verified remote absence. It cannot delete anything on the NAS. Restart and queue a full repository recovery check through the existing API. Only a successful check clears the SQLite repository block. Preserve corrupted journals for manual investigation instead of bypassing safety checks.

## Live validation gates before merge/production

1. Read-only discovery against installed TrueNAS version and role set; review health.
2. On healthy disposable pool/dataset, validate read-only bind and actual .zfs/snapshot mount visibility with non-root service.
3. Create synthetic files, create owned non-recursive snapshot, change live files, back up snapshot and prove restore contains old bytes; repeat for v2. Test nested datasets are excluded and can be selected separately.
4. Verify exact cleanup, cancellation, API loss, orphan journal reconciliation and no mutation with degraded/unknown/busy/low-space state. Do not intentionally degrade a production pool.
5. Verify ACL handling (including unreadable files), storage alert coverage, disk health/SMART reporting and same-host identity, realistic data volumes, interrupted operations and independent recovery on a fresh machine.
6. Confirm native TrueNAS application install/upgrade and image delivery. No production datasets before all earlier Phase 1/2 gates are resolved (unofficial TeraBox adapter, auth expiry, HTTP notices, real retention, security review).

API reference: https://api.truenas.com/v25.10/ and https://www.truenas.com/docs/scale/25.10/api/ .

The GitHub-hosted simulator test also exercises the real engine, SQLite, TLS mock API, Restic, two backups and restores, plus cleanup: the mock changes live files immediately after creating each synthetic snapshot directory. The test must restore the pre-change bytes. It runs only with TRUENAS_SIM_ROOT=/mnt/terabeckup-ci on a dedicated ephemeral CI runner. Its mount verification is intentionally simulated; it does not establish real ZFS mount behavior. Pending intent inventory includes records for repositories removed from current configuration.

Regression coverage for observed 25.10.6 response shapes: ONLINE plus healthy=false and a finished scrub with errors must block; DEGRADED must block even if the previous scrub was clean. Explicitly classify VolumeStatus as storage-related. A finished scan with missing/nonzero error count blocks even when healthy=true. No actual user pool names, addresses, identifiers or credentials are required by the implementation. Do not disable health gates for emergency salvage: use a separately controlled read-only copy of prioritized data on a trusted host.

## Real ZFS CI follow-up

The first hosted OpenZFS test (run 48056034670) built the actual image and validated the read-only dataset mount, but failed snapshot mount verification. The exact mountinfo difference was not captured. The next test records host and container mountinfo before/after access, and if dynamic propagation fails, starts a new container after the host snapshot is already mounted as an independent control. Static success cannot pass the dynamic gate. No production verifier is relaxed, no privileged application container is introduced, and no user NAS disks are involved.

Run 48057707409 proved dynamic propagation works on the hosted runner: the exact snapshot appeared as per-mount rw but superblock ro, while the static control was ro/ro and completed backup/restore. Linux distinguishes mount and superblock flags. The verifier now requires an explicit per-mount ro live bind and an exact owned snapshot (path, full ZFS source, root and unique mount entry) with superblock ro. A writable snapshot superblock is always rejected even if the mount is ro. The real disposable test attempts creation within a world-writable synthetic snapshot directory and requires EROFS. No writes to actual NAS data. Final verification pending; host propagation and TrueNAS RPC compatibility still require actual-host tests.
