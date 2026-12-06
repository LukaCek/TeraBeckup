# Phase 3 — TrueNAS integration (experimental)

Target initial API contract: TrueNAS SCALE 25.10.x, JSON-RPC 2.0 over WebSocket at /api/current. The installed NAS version is not yet verified. No legacy REST fallback. Use a dedicated least-privilege service account, a private key file and verified TLS (system trust or explicit CA). Do not use the NAS admin account for testing. auth.login_ex uses API_KEY_PLAIN inside TLS; no plaintext or insecure TLS fallback. No automatic mutation retry.

Steps:
1. Typed client with TLS, authentication, deadlines, redacted errors and mock TLS tests.
2. Dataset inventory and explicit selection, no automatic inclusion of children or volumes.
3. Owned, uniquely named non-recursive ZFS snapshots, durable intent, conservative cleanup.
4. Fail-closed pool health checks, including active scrub/resilver; monitor during backup.
5. Connect snapshot-only runner to existing engine, never silently fall back to live data.
6. Development packaging, mock/CI tests and later real TrueNAS validation.

Reference: https://api.truenas.com/v25.10/ and https://www.truenas.com/docs/scale/25.10/api/ . No production NAS access has occurred.
