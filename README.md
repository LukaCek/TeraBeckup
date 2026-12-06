# TeraBeckup — Phase 1

Experimental TrueNAS SCALE cloud backup project; not production-ready.

## Build and test

On a healthy Linux Docker host (or WSL2/Docker Desktop), clone this repository. Do not mount any real datasets. Use a separate TeraBox test account: the unofficial adapter receives your account session.

    docker compose build
    docker compose run --rm poc terabackup-local-test
    docker compose run --rm poc terabox-login
    docker compose run --rm poc terabackup-test

Scan the login QR with the official mobile app. Never share credentials, QR codes, rclone.conf, or test repository passwords. The named Docker volume retains credentials and test artifacts. Do not delete it if you want to restore the test data.

The local smoke test exercises the same backup and restore logic using rclone's local backend, not TeraBox. The real test uses a unique cloud directory under TeraBackup-POC. It checks raw upload/download, deletion of its own probe, two backup versions, byte-identical restored trees, and full repository integrity without local cache. Dedupe statistics are reported; interruption, retention/prune, token expiry and long-term reliability remain untested.

The unofficial adapter is built from its main branch; the build prints the actual upstream revision. Review and pin it before production use.

Upstream: https://github.com/mill-master/rclone-terabox
