# Phase 4 — Web UI

A stacked development branch based on Phase 3 (which still requires physical TrueNAS validation). Step 4.1 implements the read-only dashboard. Same Go service, same origin and one image; no separate server or JavaScript framework for this small initial UI. Static assets embedded in the binary.

- Private token entry; kept in browser memory only, never URL, cookie or localStorage. Lock discards token and displayed data.
- Strict CSP and no third-party scripts. Static assets are public within the local service, but all runtime data remains authenticated.
- Overview, recent job history, progress, repository inventory, recovery blocks, schedules, and on-demand TrueNAS metadata. No mock values. Job counts refer to the latest 100 jobs, not all history.
- Read-only at this step: no UI job creation, setup wizard, QR login, restore submission, schedule editing or destructive retention yet.
- Node syntax check and Go HTTP regression tests. Interactive browser validation is still required.
- Existing development transport remains private HTTP; do not expose publicly. For production remote browser access, require HTTPS and review authentication/authorization. API token file remains an administrator-provisioned secret.
- Next: configuration/login wizard, explicit approved dataset selections and job controls, schedule editing, full snapshot inventory/restore, error handling and browser integration tests. Physical TrueNAS installation remains a separate release gate.

## Step 4.2 (initial enrollment)

Opt-in service flag -enable-enrollment stages a new account via the pinned upstream helper. The private QR is delivered only through the authenticated API; the browser clears it when locked or expired. No existing configuration is overwritten. A verified credential is published without overwrite under the private state directory at enrollment/terabox-enrolled.conf. It is not automatically adopted: the administrator must stop the service and configure a fresh repository/account offline. Do not use this as a token renewal or account migration feature. The upstream helper is unofficial. Mock process tests do not establish live web QR compatibility, and the complete first-run configuration wizard is not yet implemented. Use private HTTPS for remote browser access. Never share QR images or secret files.

## Step 4.3 — approved source selection and schedules

Jobs tab queues backups from exact preconfigured source roots, with confirmation, shows returned job ID and supports explicit cancellation. Schedules tab creates and edits interval schedules, disabled by default, using browser local time converted to epoch milliseconds. Editing or disabling never cancels queued jobs. The UI disables submission on stale inventory or known repository recovery blocks; backend validation and runtime TrueNAS gates remain authoritative. No new dataset mount/config mutation, init, restore, deletion or health override. Existing schedule PUT is an administrator upsert; UI checks existing names but concurrent administrators can still race (single-admin development console). Calendar/DST scheduling is not implemented. Browser E2E and physical NAS validation pending.

## Step 4.4 — live progress

Browser samples durable Restic source bytes processed every 5 seconds and computes an approximate processing rate and ETA across valid recent samples. Never labels this as network upload throughput. First observation, counter regression, unknown total, long polling gap, stall or terminal state suppresses the ETA as applicable. No database migration or raw logs. Last refresh and stale state are explicit. Tests exercise unknown totals, stall, reset, terminal and polling-gap handling. Actual cloud throughput remains uninstrumented.

## Step 4.5 — snapshot inventory and whole-snapshot restoration

New typed `catalog` job runs `restic snapshots --json` under the same exclusive worker, with bounded output and strict validation. Only ID and timestamp are retained; successful catalog and terminal job status are committed together. Failed/canceled catalogs never replace last success. SQLite v5 migration preserves jobs, schedules, repository blocks and bindings. Snapshot catalog API is authenticated and reads cached metadata only. Restore UI selects a full snapshot ID from the selected repository and a new folder under its configured restore root; the existing manager rechecks target absence and isolation at execution. No deletion, selective file restore or overwrite. Inventory may become stale, so Restic remains authoritative. Local API integration test inventories a real encrypted repository and restores byte-identical data; physical NAS and real TeraBox validation remain pending.

## Step 4.6 — real browser integration test

Dedicated GitHub-hosted CI installs a pinned test-only Playwright version and Chromium, starts the actual Go binary with a disposable local encrypted Restic repository, and exercises wrong/correct token, backup submission, disabled schedule creation/edit, real snapshot catalog, restore to a fresh folder and exact byte comparison. Also checks no overwrite, stale connection disabling, responsive mobile layout, disabled enrollment mode and locking. No live cloud session or NAS. The test only runs on an ephemeral GitHub-hosted runner; no production paths or secrets. QR success still needs a real operator scan. Final CI results pending.
