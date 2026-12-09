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

## Step 4.7 — isolated first-run setup

The installer supplies a private, versioned [plan](../examples/setup-plan.truenas.json), the API token, and the narrowly scoped TrueNAS service credentials/CA. The plan approves one exact mounted dataset and a separate existing restore directory; the browser cannot add mounts, change paths, select another pool, or override TrueNAS health gates. Keep source mounts read-only. Do not mount the production pool, or place app state, secrets or restore output there.

On an isolated development host, with an existing private state directory and approved test mounts, run `terabeckup -state-dir /work/state -setup-plan /work/setup-plan.json setup`. Use the default loopback listener or private HTTPS. Unlock, verify the TeraBox account by QR, review the approved paths, then save a unique Restic recovery password in a password manager outside the NAS. The wizard stages a private credential, creates a random cloud repository path and publishes a new private configuration. It never writes to the source, initializes a cloud repo, starts a worker or schedules anything. It cannot adopt or modify existing repos and is not an account refresh flow.

Stop setup and launch the normal engine with `terabeckup -state-dir /work/state -config /work/state/engine.json serve`. Initialize the new repository explicitly with the authenticated `POST /v1/jobs` API (kind `init`, repository `backup`) before any backup. Once initialization passes, run a small synthetic backup, restore it into a fresh isolated directory, and compare the files. If setup is interrupted and leaves only a password file, stop both processes and inspect private state; never delete an existing engine config or Restic password as part of a retry. The generated plan example is not an installable TrueNAS application. Live QR and physical NAS verification remain release gates.

The Go API tests use fake credentials. The separate Chromium smoke test drives the actual setup process against a synthetic staged enrollment. Neither touches TeraBox or TrueNAS.

## Dataset coverage

Storage → Inspect TrueNAS compares discovered filesystem datasets and volumes with exact configured sources. An included parent does not implicitly include any child. Configured but missing, changed, or blocked sources remain visible. For a matching source, the last backup attempt and the last recorded successful backup with a full Restic snapshot ID are separate, including when a later attempt fails. The view does not mark a known prior success as failing, or claim that a recorded snapshot is still present or has been restored. Inspection is authenticated and read-only; it does not start a backup, schedule work, or bypass health gates.

## Local account and first-run handoff

Fresh appliance installs create one administrator account in the browser,
then continue to TeraBox setup in the same session. Saving settings starts the
engine automatically; the browser opens the dashboard with no token entry or
manual restart. Existing installations with a generated config but no local
account file retain their existing bearer-token login. The CLI remains usable
in its original mode for developer deployments.

There is no host allowlist or pre-shared password for first setup. The owner
must restrict who can reach the app until the first administrator exists, e.g.
via a private bind address, a VPN, or an authenticated reverse proxy. The
Compose template defaults to loopback; set `TB_BIND_ADDRESS` if desired.
For access across untrusted networks use HTTPS; a TLS-terminating reverse proxy
must preserve the browser's Host header. Passwords are salted and hashed,
sessions use HttpOnly/SameSite cookies, and changing requests require a
same-host Origin. Keep the private state directory and recovery password safe.

### One password and independent recovery

Fresh appliance installs no longer ask for a second password or a recovery
file. Use a unique strong password for the local administrator and save it in
a password manager. The program stores a salted verifier for sign-in and a
separate per-repository key derived from the original password, never the
original plaintext password in its configuration. Account-bound folders
use the distinguishable prefix `TeraBeckup/account-v1-`. Existing folders
and manual setups keep their existing passwords.

On a different Linux computer or appliance, authorize the *same* cloud
account using the adapter to create a fresh, private rclone configuration
with the `terabox` remote. Find the exact account-v1 folder in TeraBox.
No backup database or exported key file from the original appliance is
required. From Bash, with that configuration and an existing restore root:

```bash
read -r -s -p 'Original TeraBeckup account password: ' ORIGINAL; printf '\n'
printf '%s\n' "$ORIGINAL" | terabeckup \
  -account-repo 'rclone:terabox:TeraBeckup/account-v1-REPLACE_WITH_EXACT_FOLDER_SUFFIX' \
  -rclone-config /absolute/private/rclone.conf \
  -restore-root /absolute/existing/restore account-restore
unset ORIGINAL
```

This lists snapshots. To restore, run the same command with `-snapshot FULL_ID`
and `-restore-folder NEW_FOLDER` before `account-restore`. The output folder
must not already exist. The password enters through stdin, not an argument.
A different local username or a new machine's login can be chosen independently.
Signing in with a different password does not rotate existing backup encryption:
retain the **original** password in Bitwarden history until a future explicit
backup-key rotation has been performed and recovery verified. Recovery through
the web dashboard is not implemented by this CLI workflow.

### Restore an existing backup in the browser

On a fresh appliance, create the local administrator with matching password
entries and save that original password in a password manager. Select
**Restore an existing backup**, scan the QR with the same TeraBox account,
and select the existing `account-v1-…` folder. If listing fails, the exact
folder name can be entered manually. Enter the original TeraBeckup password
for that folder, which can differ from the new local administrator password.

Setup validates access with Restic before saving anything and opens the
dashboard directly on **Restore**. Select a snapshot and a new destination
folder, then explicitly queue the restore. An imported repository only
supports inventory, checking and restore; it cannot be initialized,
backed up to, scheduled or pruned by this configuration. No old application
files, old local account, or recovery file are needed. Repositories from the
older manual-recovery flow continue to use their existing recovery procedure.

For **Set up a new backup**, verified QR login automatically completes setup
and opens the dashboard, but does not initialize or start a backup.
