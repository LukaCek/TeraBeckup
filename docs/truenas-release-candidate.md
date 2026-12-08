# TrueNAS SCALE 25.10.x release candidate

This is a candidate for an isolated operator acceptance test, not a proven
production backup. It uses the unofficial TeraBox adapter. Do not mount or
write to `tank` for this test. Never disable a pool health check to get the
backup to run.

## Before installation

1. Confirm that the TrueNAS Apps storage pool and every writable path are
   healthy and separate from any production/degraded pool. It is not enough
   that the source is on another pool: TrueNAS can write to its selected Apps
   pool while installing. If Apps is on `tank`, do not install or migrate it as
   part of this test. Use an isolated TrueNAS test instance instead.
2. Select one healthy, disposable child filesystem dataset, for example
   `alex/terabeckup-test`. Require the actual ZFS pool and TrueNAS storage
   alerts to be clean. An ONLINE pool with integrity errors does not qualify.
   Put only synthetic files in that dataset. Never mount the pool root.
3. Create a separate private writable state directory on healthy storage.
   Within it, create `state`, `secrets` and `restore`. Use owner UID/GID
   10001:10001 and access limited to that service user; use mode 0600 for
   secret files. Keep the approved dataset independently read-only to the
   container. Confirm service-account permissions are minimal and do not
   bypass TLS certificate verification.
4. Save the private setup plan from the included example, filling in the
   exact dataset/mountpoint and current pool GUID. The app generates its
   own private API token. TrueNAS credentials must use the corresponding
   in-container paths. Do not expose the API token,
   TrueNAS key, TeraBox session, or Restic recovery password in chat, logs,
   command arguments or shared screenshots.

## Use the same binary for setup and backup

- Check `sha256sum -c SHA256SUMS` before loading the image, then load it with
  `docker load -i terabeckup-image.tar.gz` on the isolated, approved host.
  Use the exact value in `IMAGE_TAG` and compare
  `docker image inspect --format '{{.Id}}' <image>` with `IMAGE_ID`.
  This archive targets Linux amd64. Use the same image ID later, never a
  floating tag or fresh build for the test-to-release transition.
- Render and review the Compose file with exact values for
  `TERABECKUP_IMAGE`, `TB_STATE_DIR`, `TB_PLAN_FILE` and `TB_SOURCE_DIR`.
  No path may overlap a production pool or the restore/source paths. The
  selected dataset mount must show read-only with one-way propagation.
  Port 18080 binds to loopback by default. You can set `TB_BIND_ADDRESS`
  for another interface. Use private HTTPS or a protected tunnel across
  networks you do not trust; restrict access before the first account is
  created, because the first visitor can claim a fresh app.
- Open the private setup page and create the administrator account. Scan a
  real QR for a dedicated test account and save the original TeraBeckup
  account password in a password manager outside the NAS. This unlocks
  account-v1 repositories when recovering on a different computer. Saving settings starts the engine and opens the dashboard with
  the same login. It does not create a repository or start a backup. Do not
  enable schedules yet.
- Explicitly initialize the new repository via browser-authenticated API
  `POST /v1/jobs` with `{"repository":"backup","kind":"init"}`.
  Then run one manual backup of the approved test dataset, list its snapshot,
  restore into a fresh isolated directory, and compare file hashes. Verify
  recovery from another environment with the repository and password,
  and test a stopped transfer and expired QR or login before real use.

Promotion remains manual. Passing this sequence on healthy test storage
does not make the degraded pool safe. Resolve the production pool fault,
verify storage health and available capacity, and retain an independent
recovery route before enabling a production schedule.
