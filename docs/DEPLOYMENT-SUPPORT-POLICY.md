# Deployment support policy

## Supported topology

Run one active Pelican MC Router writer for each managed routing boundary. The
service is a control plane and does not proxy Minecraft traffic. Deploy it with
a private management bind or authenticated reverse proxy; direct public
management API and dashboard exposure are unsupported. Keep routing-backend
control APIs private.

Containers must retain non-root execution, read-only filesystems, dropped
capabilities, and `no-new-privileges`. Production examples use pinned release
images, never `latest`.

## Database guarantees

SQLite is a single-node local state store. Migrations are forward-only and
checksum-verified. Take an offline backup before an upgrade, restore only to a
new offline target, and use the release lifecycle matrix for verification.
Operational, action and configuration history are persisted in SQLite with
bounded retention. Prometheus process metrics and monitoring observations are
process-local and reset on restart; they are not durable historical telemetry.

## Security and support boundary

Use mounted file-backed secrets and OIDC management authorization after
bootstrap. Do not place tokens, secret names, URLs, hostnames, server IDs, or
raw errors in automation output, metrics labels, fixtures, or alert labels.
Supported issue reports include the release tag, sanitized configuration shape,
and non-sensitive health/readiness/status outcomes.

## v2.0.0 compatibility matrix

| Component | Supported and verified boundary |
| --- | --- |
| Container OS/CPU | Linux amd64 and arm64 production images; both boot-tested under hardened settings. Other platforms build from source at operator responsibility. |
| Container engines | Docker Engine + Compose plugin in GitHub CI; rootless Podman + podman-compose on Arch/Omarchy locally. Preserve the repository hardening flags on either engine. |
| Routing | mc-router 1.44.0 private HTTP API; optional Infrared 2.0.0-alpha.r2 YAML. Other backend versions require regression validation; Infrared v1 schema is incompatible. |
| Pelican | Application API server/egg/node/allocation contracts, authoritative pagination and required allocation relationship permissions. Automated fixtures cover these shapes; no blanket guarantee for every panel fork/version is made. |
| Minecraft | Java status protocol and hostname routing. Bedrock is outside scope. |
| Identity | OIDC issuer discovery, verified signed ID token with configured audience/issuer and explicit viewer/operator claims. SSO must preserve public Host and browser security metadata. |
| Browser | Current Chromium is automated, including keyboard/mobile/appearance and axe checks. Native standards-based rendering is used; other browsers should be tested in the target deployment. |
| Persistence | Local SQLite, migrations through 0011, one active writer. Network-shared SQLite and active-active control planes are unsupported. |
| Upgrade | Actual v1.1.0 database/credential-reference upgrade, retained alias/revision, restart, verified offline snapshot/restore and paired old-image rollback. |
| Source builds | Module language minimum Go 1.26.5; reproducible release tests use declared patched toolchain Go 1.26.12. No runtime Node.js. |

The maintained product line is v2.x; use the latest tested patch in that line.
v1.1.0 is the tested migration source, not a promise of ongoing parallel security
maintenance. Intermediate v1.2–v1.7 milestones are retained as historical delivery
evidence within v2.0.0. There is no fixed support SLA. Report reproducible issues
against a pinned version/revision and the supported topology. Security fixes
must preserve explicit authorization and integrity boundaries; new network
capabilities require review, not implicit trust from an upgrade.

Published exact version image tags and Git tags are immutable. Use the release
manifest's digest for strongest reproducibility. Promotion creates the GitHub
release only after both published image platforms match the validated revision
and pass runtime checks. A failed release can leave a verified versioned image
without a GitHub release; retry only against the same exact source and digest.
