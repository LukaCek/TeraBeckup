# Emergency rescue candidate — manual, read-only source

This is an experimental addition to the stacked TrueNAS release candidate.
**Do not install or start the application on a degraded Apps/state pool.**
No NAS rescue, mount, disk repair, import, resilver, scrub, snapshot creation
or source write has been performed by development/tests. A failing pool can
become unavailable during any read. If instability worsens, stop and consult
a qualified storage recovery specialist; this feature is not disk repair.

## What it does

- A separately opted-in emergency-only mode leaves ordinary queued backups
  and schedules paused. No new ordinary backup/prune or enabling schedules.
- Choose approved datasets in priority order (small essential files first).
  A single destination repository per batch and only one worker. Source
  metadata is inspected without walking trees. The ZFS used estimate includes
  non-file overhead and can differ from upload size.
- Allows already mounted, readable ONLINE or DEGRADED pools with matching
  configured pool GUID and complete status; refuses unknown/unavailable,
  active scan/expansion, locked dataset, wrong mount identity or nested mounts.
  Each selected dataset must be bound individually read-only and have no nested
  mounts. The engine checks again before the read and periodically during it.
  Changed health state or storage alerts stop execution.
- Copies the live filesystem through Restic with a one-file read concurrency,
  no initial recursive size scan, one filesystem only, and exclusion of .zfs.
  No consistency snapshot is made: stop external writers before treating a
  result as coherent. Restic deduplicates and encrypts into the selected
  existing repository. The account/password/remote location do not change.
- Records an ordinary success **only for a clean emergency operation with a
  matching snapshot ID and job identity listed in the destination catalog**.
  This distinct live-copy result never upgrades normal dataset coverage.
  A partial snapshot on Restic exit 3 is recorded as **failed** with a separate
  recoverable snapshot ID and reported error count, not a complete backup.
  The error count is bounded and not a comprehensive missing-file inventory;
  up to 50 bounded relative source-path examples are retained for the authenticated operator; absolute paths and raw backend error logs are not retained.
- A failed/uncertain result after starting a repository operation blocks that repository and pauses remaining jobs
  targeting it. A source-only preflight refusal records the failure without blocking a destination that was never accessed. No blind retries. Use existing exclusive-access recovery check
  before continuing the confirmed queue. Cancel pending jobs manually if they
  should no longer run. A hard interruption requires existing offline recovery.
- Catalog presence is not byte verification. Perform an explicit restore
  with verification onto separate healthy storage. A partial snapshot can
  be restored/verified but may omit original files. Keep another copy.

## Configuration (operator procedure, not automatic)

The existing TrueNAS settings, normal dataset binding and repository
credentials stay unchanged. On the *healthy, independent* private app-state
storage, back up configuration and stopped SQLite state first. Opt in in the
private engine.json by adding the following fields to its existing truenas
section; do not copy this example as the whole config or change its normal
repository selection or password:

```json
"emergency_mode": true,
"emergency_selections": {
  "backup": [
    {"dataset":"tank/documents","source":"/mnt/tank/documents","pool_guid":"123"},
    {"dataset":"tank/photos","source":"/mnt/tank/photos","pool_guid":"123"}
  ]
}
```

Replace the example IDs with exact metadata from the TrueNAS dashboard.
If emergency_selections is omitted, only the existing normal selected
dataset is authorized. The additional list may contain up to 32 exact
datasets per configured repository. This is a deliberate admin allowlist,
not authorization for arbitrary paths or pool roots. It does not rebind the
normal recorded repository identity. Every source must avoid overlap with
credentials, restore roots, configuration and app state.

For each additional source add a separate **read-only exact dataset bind**
to the existing hardened Compose template, with create_host_path:false and
one-way propagation. Never bind a whole pool or the host filesystem. 
If a parent dataset contains other mounted children, select separate leaf
datasets; the emergency runner refuses nested mounts. Do not mount an
unavailable pool or change storage permissions to make a source pass.
This candidate does not auto-create or mount datasets or change the NAS.
A destination repository must already be initialized; use the existing
manual initialization workflow if needed, not a new account. No change
to the configured TeraBox account or repository password.

After the operator restarts the isolated application, open **Emergency**,
inspect approved datasets, choose the correct existing destination, and
tick the datasets in the desired order. Confirm the warning and the exact
ordered batch. Observe Jobs and recovery blocks. Disable emergency mode
(and remove the optional selections field) only after all rescue jobs are
terminal, verification is complete, and normal storage health is restored.

## API (same authenticated private API)

- GET /v1/truenas/emergency — approved candidates, metadata size estimates,
  current status and readiness. Disabled unless opted in.
- POST /v1/truenas/emergency — one confirmed priority-ordered batch, e.g.
  `{"repository":"backup","datasets":["tank/documents","tank/photos"],"confirmed":true}`.
  An active job, queued rescue batch, blocked destination, invalid/missing or
  duplicate dataset rejects the whole batch. Ordinary job submission cannot
  set the emergency marker.
- GET /v1/jobs — emergency_pool_guid, snapshot_id (clean listed result),
  partial_snapshot_id (incomplete listed result), read_errors and state.
  All existing endpoints retain ordinary semantics. No automatic repair.
