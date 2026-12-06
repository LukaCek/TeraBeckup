# Backup Engine v1

The Phase 1 PoC stays intact. The new Go engine is not yet a backup service.

1. Durable state: SQLite schema version 1, validated job specs, FIFO claim, a database-enforced single active job, explicit terminal states, persisted history, local CLI inspection. No credentials in SQLite.
2. Repository and provider configuration: stable IDs, restricted source and restore roots, private password files, explicit Restic arguments, version-pinned adapter, local integration tests.
3. Runner and scheduler: one service process with a local OS lock, one operation at a time, persisted scheduling and progress; no automatic deletion.
4. Recovery: process-group cancellation, wait for children before recording completion, distinguish interrupted jobs, safe stale-lock handling (no automatic force unlock), require a check after uncertain operations.
5. API: authenticated local API, validated commands, status/history, integration tests and Docker packaging.

Production gates remain: large datasets, auth expiry, fresh-environment restore, hard interruption and interrupted prune, HTTP notice investigation, provider terms and security review, TrueNAS mount/snapshot validation.

The SQLite dependency uses CGO; Linux builds require a C compiler. State must live on a private local persistent volume. Do not copy a live SQLite database without its WAL or use it on a network filesystem. The CLI currently initializes or lists local state only; it cannot start a real backup. The single active row is not a process lock; the future runner must obtain an exclusive OS lock before taking ownership or recovering a running job.
