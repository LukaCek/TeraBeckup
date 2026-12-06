# Backup Engine v1

The Phase 1 PoC stays intact. The new Go engine is not yet a backup service. Step 2.1 CI passed. Step 2.2 CI passed, including a real Restic local repository round trip. Step 2.3 CI passed. Step 2.4 adds persisted cancellation and repository recovery gates; the service is not exposed via CLI or API yet.

1. Durable state: SQLite schema version 1, validated job specs, FIFO claim, a database-enforced single active job, explicit terminal states, persisted history, local CLI inspection. No credentials in SQLite.
2. Repository and provider configuration: stable IDs, restricted source and restore roots, private password files, explicit Restic arguments, version-pinned adapter, local integration tests.
3. Runner and scheduler: one service process with a local OS lock, one operation at a time, persisted scheduling and progress; no automatic deletion.
4. Recovery: process-group cancellation, wait for children before recording completion, distinguish interrupted jobs, safe stale-lock handling (no automatic force unlock), require a check after uncertain operations.
5. API: authenticated local API, validated commands, status/history, integration tests and Docker packaging.

Production gates remain: large datasets, auth expiry, fresh-environment restore, hard interruption and interrupted prune, HTTP notice investigation, provider terms and security review, TrueNAS mount/snapshot validation.

The SQLite dependency uses CGO; Linux builds require a C compiler. State must live on a private local persistent volume. Do not copy a live SQLite database without its WAL or use it on a network filesystem. The CLI currently initializes or lists local state only; it cannot start a real backup. The single active row is not a process lock; the future runner must obtain an exclusive OS lock before taking ownership or recovering a running job.

Repository manager constraints: the config is trusted local admin input; paths are canonical and restricted to approved roots, with separate restore destinations and private password/config files. Remote paths are limited to named TeraBox folders. No shell, arbitrary arguments, forced unlock, forget, or destructive prune. Prune jobs only preview changes. Cancellation currently kills the process group and needs further recovery work. Path checks are not a substitute for isolated mounts; source content must be read-only in production.

Step 2.3: schema v2 migrates existing v1 state, persists fixed UTC intervals, advances due times and enqueues atomically, coalesces missed runs and prevents multiple outstanding jobs per schedule. No DST-aware cron yet. An OS advisory lock prevents two service instances sharing the same local state directory. A leftover running job blocks service startup. Progress messages are parsed with bounded memory; raw Restic logs are not persisted. Graceful cancellation, uncertain outcomes and explicit recovery remain step 2.4.

Step 2.4: schema v3 persists cancellation intent and repository blocks. Running cancellation sends SIGINT to Restic first, then escalates to process-group SIGKILL after 10 seconds. Failed, canceled or interrupted execution conservatively blocks that repository (unknown repository is an exception before execution). Other repos may proceed. Abandoned running jobs require offline operator verification of exclusive ownership; after safe external stale-lock handling, explicitly queue a full recovery check. Only a successful recovery check clears the block. The application never force-unlocks and cannot establish external process ownership. Hard process loss and interrupted prune still require real-cloud tests.
