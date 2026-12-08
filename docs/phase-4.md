# Phase 4 — Web UI

A stacked development branch based on Phase 3 (which still requires physical TrueNAS validation). Step 4.1 implements the read-only dashboard. Same Go service, same origin and one image; no separate server or JavaScript framework for this small initial UI. Static assets embedded in the binary.

- Private token entry; kept in browser memory only, never URL, cookie or localStorage. Lock discards token and displayed data.
- Strict CSP and no third-party scripts. Static assets are public within the local service, but all runtime data remains authenticated.
- Overview, recent job history, progress, repository inventory, recovery blocks, schedules, and on-demand TrueNAS metadata. No mock values. Job counts refer to the latest 100 jobs, not all history.
- Read-only at this step: no UI job creation, setup wizard, QR login, restore submission, schedule editing or destructive retention yet.
- Node syntax check and Go HTTP regression tests. Interactive browser validation is still required.
- Existing development transport remains private HTTP; do not expose publicly. For production remote browser access, require HTTPS and review authentication/authorization. API token file remains an administrator-provisioned secret.
- Next: configuration/login wizard, explicit approved dataset selections and job controls, schedule editing, full snapshot inventory/restore, error handling and browser integration tests. Physical TrueNAS installation remains a separate release gate.
