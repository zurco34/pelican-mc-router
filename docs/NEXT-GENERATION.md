# v2.1.0 development and release checklist

Development starts from v2.0.0 and its documentation closeout (`79e647e`). Work
proceeds sequentially on `candidate/next-generation`. The project owner has
approved the final quality pass and explicitly authorized v2.1.0 publication.
The approved implementation merged through [PR #132](https://github.com/zurco34/pelican-mc-router/pull/132).

## Baseline

- [x] Read AGENTS.md and inspect the clean working tree and existing architecture.
- [x] Fetch GitHub main and verify the local baseline matches it.
- [x] Pass `go mod verify`, `go test ./...`, `go test -race -count=1 ./...`,
  `go vet ./...` and `go build -trimpath` with Go 1.26.12.

## Milestones

### 1. Reliability

- [x] Commit manual policies and recovery snapshot together wherever the SQLite
  store supports it. Return an explicit warning for degraded applied outcomes.
- [x] Persist interrupted backend operations, surface unsuccessful compensation,
  and repair from durable desired state through authorized reconciliation.
- [x] Allow independent manual writes from a compatible last-known-good snapshot
  during panel outages, preserving every unrelated route and existing security policy.
- [x] Rotate monitoring from the last attempted server. Exercise timeouts,
  cancellation and inventories above the per-scan limit.
- [x] Review obsolete files and development commands. Document tests and limitations.

### 2. Browser configuration

- [x] Operator connection test/save/rotation with actionable permission results.
- [x] Encrypted credentials with a separate mounted key, mounted-secret fallback,
  protected mutations, redaction, and backup/rotation documentation.
- [x] Guided setup and preview with deployment boundaries explained. Fresh/upgrade
  examples, validation and minimal/advanced Compose documentation.

### 3. Historical monitoring

- [x] Freshness, successful/failed checks, uptime and bounded observations.
- [x] Time ranges and responsive player, availability, latency, outage, route and discovery graphs.
- [x] Retention, cleanup, resource measurements and no player identity collection.

Verified with Go unit/race/vet/build, both Compose models, Chromium graphs and
mobile layouts, and the v1.1.0 upgrade/restore rehearsal. The monitoring graph
documents sample availability and gaps separately from proxy reachability.

### 4. Notifications

- [x] Discord and HTTP delivery, secured credentials, allowlisted connections,
  event preferences, test action, deduplication, delay/cooldown, retries and history.
- [x] Assess optional email and exercise outage fan-out and failure handling.

Verified grouped delivery, encrypted storage, redirect rejection, bounded
retry/cooldown and viewer/CSRF boundaries through an isolated browser webhook
test. Email is optional and deferred.

### 5. DNS automation

- [x] Disabled-by-default Cloudflare provider, test, zone selection and preview.
- [x] Scoped credentials, record ownership, safe cleanup, drift and fixture integration.

Verified with a mocked Cloudflare HTTP API and browser fixture, including
foreign collision, read-only preview, lost reply recovery, owned drift repair,
cleanup and viewer/CSRF rejection. Provider writes were synthetic only. See
[DNS management](DNS-MANAGEMENT.md) for zone bounds and concurrency assumptions.

### 6. Public status

- [x] Disabled-by-default public page with explicit publication and per-field controls.
- [x] Test allowlisted public data, private-boundary separation and responsive themes.

The public page publishes only selected addresses and branding. Chromium tests
exercise publication, unpublication and theme persistence at desktop and mobile widths.

### 7. Multiple panels

- [x] Migrate the primary panel without changing existing identities or ownership.
- [x] Add independent credentials, per-panel rules/status, isolation and global collision checks.
- [x] Combined inventory with filters and stable scoped identity. Verify API compatibility.

The primary panel stays on its existing configuration and identity. Both routing
adapter tests exercised outage isolation, restart, per-panel destination policy,
encrypted key replacement, global collisions and linked registration. The Chromium
management fixture exercises connection testing and the add, filter, disable and
remove workflow. See [multiple panels](MULTIPLE-PANELS.md) for limits and recovery.

### 8. Interface refinement

- [x] Consistent navigation, mobile layouts, accessible workflows and accurate status.
- [x] Browser validation and desktop/mobile screenshots of the complete candidate.

The Chromium fixtures cover every dashboard area and use axe for automated
WCAG checks. See [candidate screenshots](DESIGN-SYSTEM.md#next-generation-candidate-screenshots).

### 9. Production hardening

- [x] Review trust boundaries, persistence, resources, provider integrations and containers.
- [x] Security/contribution policies, dependency automation, pinned Actions, reproducible candidate checks.

The candidate restricts public version tokens, checks authorization on all
added management surfaces, excludes deployment secrets from build contexts and
pins upstream action commits and container manifests. Firefox and Chromium
passed alongside the native Podman production image smoke test. The Go
vulnerability scan reported no findings. See [the threat model](THREAT-MODEL.md)
for remaining assumptions and the [security policy](../SECURITY.md) for reporting.

### 10. Release candidate

- [x] Complete the local Go, Chromium/Firefox, Compose, real-backend, fresh setup,
  two-version upgrade, backup/rollback and performance checks.
- [x] Provide candidate notes, screenshots, upgrade guidance, measured results
  and a version recommendation.
- [x] Review the final [pull request checks](https://github.com/zurco34/pelican-mc-router/pull/132/checks),
  including Docker and amd64/arm64 production images.
- [x] Obtain explicit owner approval before merge and publication.

See the [v2.1.0 release notes](releases/v2.1.0.md)
and the [testing and performance record](TESTING.md#next-generation-acceptance).

### Final pre-release quality pass

- [x] Cover primary panel connection initialization failures with compatible
  cached recovery for independent manual routes.
- [x] Enforce secure browser credential entry and test HTTPS proxy, loopback
  and ordinary HTTP origins.
- [x] Preserve fresh monitoring samples across partial scans and inventory
  read failures, with freshness, target identity and cache limits intact.
- [x] Add an optional fresh-install helper and document the external OIDC steps.
- [x] Verify the reviewed head `a60eed7bc5541ff5cd245b9962d353d12787869e` in
  [PR #132](https://github.com/zurco34/pelican-mc-router/pull/132/checks).
- [x] Merge the approved head and confirm the merged implementation tree matches it.

The release workflow verifies the source fingerprint and exact-main checks,
then verifies both published image platforms before creating the GitHub release.
The [release manifest](https://github.com/zurco34/pelican-mc-router/releases/download/v2.1.0/release-manifest.json)
records the exact released revision, digest, platforms and aliases.
