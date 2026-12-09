# Install the registry image on TrueNAS

A maintainer pushes a new version tag such as `v1.2.3-rc.1` on a reviewed
commit. The registry workflow builds Linux amd64, smoke-tests that exact
image, publishes it to GitHub Container Registry (GHCR), verifies a pull by
digest and provides a small `truenas-compose-<tag>` artifact. Draft pull
requests do not publish images, and published version tags are not
intentionally overwritten. No production service is updated automatically.

Use the artifact's `compose.truenas.yaml` in TrueNAS **Apps → Discover Apps →
Install via YAML**. Its image is pinned to the tested digest and Docker
pulls it automatically if it is not already present. No image ZIP or
`docker load` is needed. A private GHCR package requires authorized pull
credentials configured for TrueNAS beforehand; do not paste credentials
into the YAML. Package visibility is not changed by the workflow.

Before pasting the YAML, follow [the acceptance checklist](https://github.com/LukaCek/TeraBeckup/blob/main/docs/truenas-release-candidate.md).
In particular, verify healthy Apps storage and the source pool, prepare the
private state directory and setup plan, and supply exact values for
`TB_STATE_DIR`, `TB_PLAN_FILE` and `TB_SOURCE_DIR` (replace the variable
placeholders with the prepared absolute paths if the TrueNAS editor does
not supply them). The source is mounted read-only and the restore location
must not overlap it. Test backup and restore on one disposable dataset
before enabling a production schedule.
