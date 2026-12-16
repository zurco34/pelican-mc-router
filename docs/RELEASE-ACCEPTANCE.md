# v2.0.0 acceptance evidence

v1.7.0 PR #129 was approved, verified and merged as `ba9450b`. The user then
explicitly authorized completion of v2.0.0, including merge, tag and release
after validation. No separate production deployment is performed by this work.

## Product definition of done

| Requirement | Automated rehearsal and operational guide |
| --- | --- |
| Deploy securely / connect to Pelican | Real application bootstrap and Compose lifecycle, production image smoke, OIDC/JWKS adversarial tests, Management browser workflow; [deployment](DEPLOYMENT.md). |
| Discover Minecraft automatically | Discovery/runtime tests, real-backend control-plane reconciliation and incomplete/outage matrix; [discovery](DISCOVERY.md). |
| View every server's destination and domain | Dashboard browser inventory/details/routes search, sort/filter, clipboard and mobile tests; [current screenshots](screenshots/v2.0.0/). |
| Register an undiscovered server | Managed Servers and Management browser workflows with real SQLite; lifecycle/reopen tests on both adapters; [manual guide](MANUAL-SERVERS.md). |
| Override IP/port/allocation | Destination policy and manual/runtime/browser tests with reset, conflict and restart cases; [configuration](CONFIGURATION.md). |
| Manage domains and aliases | Whole-plan preview/conflict tests, both real proxies forwarding a managed hostname and alias while preserving foreign routes. |
| Monitor availability | TCP/Java fixture protocols, bounded worker/timeout/cooldown tests and Diagnostics browser workflow. Offline routes remain. |
| Diagnose connection/routing failures | DNS/SRV and desired/observed comparison tests, malformed Java protocol and sanitized export; [diagnostics](DIAGNOSTICS.md). |
| Administer through the interface | Mounted-token setup, activation lockout, Settings, Activity, About, preview/apply, export/import and revision tests. |
| Persistent appearance | Real Chromium persistent profiles across page/context reopening, inherited v1.1.0 key, system changes, first-paint checks and blocked storage. |
| Restart and upgrade | Actual old/candidate/old rollback binaries in disposable containers; preserved settings/aliases/revisions, forward checksums and future-schema refusal. |
| Back up and recover | WAL snapshot regression, missing/corrupt/existing-target refusal, verified offline backup/restore and paired-image rollback. |

## Local results

On Arch/Omarchy Linux amd64 with Go 1.26.12, all of the following passed:

- `go mod verify`
- `go test ./...`
- `go test -race -count=1 ./...`
- `go vet ./...`
- `go build -trimpath -o /tmp/pelican-mc-router ./cmd/server`
- `go build -trimpath -o /tmp/sqlite-recovery ./cmd/sqlite-recovery`
- `govulncheck ./...`: no vulnerabilities found.
- Four Chromium workflows with race instrumentation and axe; 18 current screenshots.
- `PMR_TEST_ENGINE=podman go test -race -tags=integration -count=1 -run '^TestRealBackendHardening$' -v ./internal/runtime`.
- `PMR_TEST_ENGINE=podman ./scripts/upgrade-recovery-test.sh`.
- Production Podman Compose smoke and application-driven lifecycle.
- `docker compose --file docker-compose.yml config`.
- Native production-image metadata/kernel-hardening/bootstrap smoke.
- 13 release gate/publication safety tests and actionlint 1.7.12.
- Local links in changed documentation resolve; screenshots were visually reviewed.

Rootless Podman is 6.2.1; the local Docker Compose client is 5.8.1. The local
Docker daemon is inaccessible, so real Docker deployment and amd64/arm64 runtime
checks are enforced in Actions. No local arm64 pass is claimed. All final-head PR workflows passed before merge,
including actual amd64/arm64 image boots. Exact-main Backend/Container CI passed,
then promotion repeated both platform/runtime checks before and after registry
publication. Independent public manifest/alias/tag checks and the published
native Podman image smoke also passed. See the [publication receipt](releases/v2.0.0-verification.md).

## Publication evidence and limitations

The final GitHub release at
[the v2.0.0 release URL](https://github.com/zurco34/pelican-mc-router/releases/tag/v2.0.0)
was published on 2026-12-16 with complete notes and `release-manifest.json` with revision, fingerprint,
image index digest, aliases and platforms. Promotion logs record both platform
boots before and after pushing. The tag must peel to that exact tested main
revision; follow-up documentation never moves it. See [RELEASING](RELEASING.md).

No critical release blocker was found in local review. One active writer,
private management, trusted local state/secrets and explicit destination
policies remain requirements. Monitoring observes the control plane; readable
Infrared files are not proof of loaded runtime state. Live production panel
credentials are not used by automated fixtures. Compatibility is explicitly
scoped in the [support policy](DEPLOYMENT-SUPPORT-POLICY.md).
