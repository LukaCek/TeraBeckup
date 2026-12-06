# Local development API v1

The service requires a private JSON config (0600), a private token file containing a random 32–128-character URL-safe token, and a private persistent state directory. Default HTTP listen is 127.0.0.1:8080. Every API endpoint requires Authorization: Bearer TOKEN. No CORS, cookies, public exposure or TLS in this development version. Use the private Docker demo or local host.

| Method | Path | Purpose |
| --- | --- | --- |
| GET | /v1/health | Service readiness |
| GET | /v1/repositories | Configured IDs, backend and allowed roots |
| GET | /v1/jobs?limit=100 | Recent job history |
| POST | /v1/jobs | Submit typed job |
| GET | /v1/jobs/{id} | Status, progress and successful backup snapshot ID |
| POST | /v1/jobs/{id}/cancel | Cancel queued/running job |
| GET | /v1/schedules | List durable schedules |
| PUT | /v1/schedules/{id} | Create or replace explicit schedule |
| GET | /v1/blocks | Repositories requiring recovery |
| POST | /v1/repositories/{id}/recovery-check | Queue full check after verified exclusive access |

Job example: {"repository":"demo","kind":"backup","source":"/work/demo-source"}.

Allowed kinds: init, backup, restore (full 64-character snapshot ID and new target directory), check (full read-data), prune (dry-run only). No arbitrary arguments, overwrite, forget or destructive prune. Source/target are absolute approved paths; use only administrator-controlled isolated mounts.

Schedule: repository, source, interval_ms (60000–31536000000), next_due_ms (UTC Unix milliseconds), enabled. ID is taken from path. No cron/DST rules yet. Disabling does not cancel already queued jobs.

A blocked repository only runs an explicitly authorized recovery check. Before sending {"confirmed":true} to recovery-check, stop/verify any foreign Restic/rclone processes and resolve stale locks safely using a separately trusted administrative process. Never force-remove locks with unknown ownership. If service startup detects a leftover running job, stop the service, verify no prior/external process remains, then run:

    terabeckup -state-dir /path/to/state -job-id 123 -confirm-exclusive recover-offline

Restart and request a full recovery check. A failed check keeps the repo blocked. No automatic force unlock or automatic destructive retention.

The configured location and credential-file paths are bound to an immutable logical repository ID in SQLite. This does not verify the remote account identity. Never point an existing rclone config at another account without an explicit migration. Full remote snapshot discovery and disaster recovery without SQLite are still pending. The API can restore known full snapshot IDs, including those retained in successful job history.
