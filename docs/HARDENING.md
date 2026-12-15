# v1.7.0 hardening evidence

Candidate review for [PR #129](https://github.com/zurco34/pelican-mc-router/pull/129), on Linux amd64, Arch/Omarchy, Go **1.26.12** (the module's
patched toolchain; language minimum 1.26.5). This milestone does not publish a
release or authorize v2.0.0. The supported topology remains one active control
plane writer, SQLite and a private backend control plane.

## Security review and remediation

| Boundary | Finding / disposition | Automated evidence |
| --- | --- | --- |
| OIDC | Continue real issuer, audience, signature, expiry, nonempty subject and exact viewer/operator role verification. | `TestOIDCVerificationBoundary` uses an ephemeral RSA issuer/JWKS; rejects wrong audience/issuer, expiry, signature tampering, `none`, missing subject and invalid roles. Existing authorizer tests cover unavailable verification and role inheritance. |
| Browser mutations | Close the legacy endpoint CSRF gap behind cookie-based SSO. Require the custom header whenever browser metadata is present; reject sibling/cross-origin requests, including those carrying the header. Preserve non-browser bearer compatibility. | `TestBrowserMutationBoundary`, all actual management mutation registrations and all bootstrap mutation registrations; OpenAPI contract checks; browser workflows. |
| Private responses | Every bootstrap response now carries no-store, including denial and activation lockout. Existing management no-store, escaping, CSP and viewer/operator checks remain. | HTTP authorization/schema tests, Chromium and axe. |
| Panel credentials | Refuse redirects even for legacy clients. Reject userinfo, query, fragment, invalid ports and unsafe URLs without echoing input. Bound each decoded panel response to 8 MiB. | Pelican redirect, endpoint, size and existing pinned-transport tests. |
| Destination authority | Keep explicit CIDR/DNS authority, all-answer validation, literal pinning, metadata/loopback denial and proxy bypass for policy-managed panel calls. No network-policy expansion from browser imports. | Destination, endpoint, monitoring, configuration and browser tests. Legacy deployments without panel policies retain their deployment-trusted endpoint boundary. |
| Infrared ownership | Match `*` and `?` across DNS labels; inspect nested and extensionless foreign files, matching the actual engine loader. Reject collisions before any write. Reject symlinks/special files and inspect at most 4096 directory entries. | Foreign wildcard/nested tests plus forwarding of a nested extensionless unrelated route through real Infrared. |
| SQLite recovery | Replace raw copies (which omitted WAL frames) with SQLite `VACUUM INTO` snapshots, integrity verification and data/directory sync. Read sources without creating them. Refuse corrupt/empty/symlink sources and existing targets. Outputs remain owner-only. | Real SQLite WAL regression, missing/corrupt/existing-path tests; actual binary upgrade/rollback matrix. |
| Concurrent cached reads | Detach the pointer-valued server status on publication and reads. Treat database paths as literal filenames, including `?` and `#`. | Concurrent snapshot mutation test under race detection; literal path reopen test. |
| Sensitive output / metrics | Reviewed startup, adapter errors, runtime/action history, diagnostics export, secret references and metrics. Preserve generic external failures and bounded labels. No credentials added to fixtures or documentation. | Existing sanitized-output and metric-cardinality tests; `govulncheck ./...` reports no vulnerabilities. |

No unresolved critical defect was identified in the reviewed scope. That is a
review result, not a guarantee against undiscovered vulnerabilities. The review
retains the existing assumptions: trusted local filesystem and mounted-secret
administration, one writer in each managed namespace, private management and
backend networks, and an authenticated reverse proxy that preserves browser
Origin/Fetch Metadata and does not add permissive CORS. Host/volume compromise
is outside the application authorization boundary.

## Real engine and failure matrix

`TestRealBackendHardening` starts pinned **mc-router 1.44.0** and
**Infrared 2.0.0-alpha.r2**, using the production adapters and runtime
configuration coordinator. Both image references include content digests in
the test. Host networking and disposable loopback services are used only by the
test; this does not change production Compose networking or destination rules.

Both engines pass:

- Real discovery reconciliation and preservation through panel outages and
  listings without authoritative pagination.
- A real engine write followed by a lost acknowledgement, with compensation
  to the published route plan.
- Failed SQLite commit after backend changes, with compensation and no
  publication of the candidate configuration.
- Concurrent refresh and two settings writes: exactly one save and one
  revision conflict.
- Java status request forwarding for a managed domain, alias and unrelated
  route; restart/reconciliation and managed-route removal preserve the
  unrelated route. Foreign destination changes are rejected.

The Infrared test reloader restarts the disposable engine to consume files.
Production still emits the existing marker for an operator-provided reload
supervisor. File observation does **not** prove production reload or forwarding.
The upstream version tested is an alpha release; compatibility applies to its
YAML schema, not to the incompatible Infrared v1 format. See upstream
[configuration](https://github.com/haveachin/infrared/blob/v2.0.0-alpha.r2/pkg/infrared/config/file.go)
and [wildcard example](https://github.com/haveachin/infrared/blob/v2.0.0-alpha.r2/configs/proxy.yml).

Existing unit/application tests additionally cover confirmed deletion and
suspension, node-specific partial discovery, saved inventory during startup
outage, recovery scope mismatches, ownership across database reopening, failed
reload retry and cancellation. This complements the real engine matrix.

## Upgrade, recovery and deployment matrix

`scripts/upgrade-recovery-test.sh` builds the actual **v1.1.0 tag** and candidate
with the patched Go toolchain and runs the static binaries in disposable,
non-root, read-only Alpine containers with dropped capabilities and
no-new-privileges. It verifies:

1. v1.1.0 initializes schema 0001–0007 and starts with mounted secret references.
2. Settings, alias and revision survive verified offline backup, candidate
   startup/migrations 0008–0011 and another candidate restart. Both binaries
   reach readiness and completed setup stays locked.
3. Migration checksums and SQLite/foreign-key integrity hold; the old binary
   refuses the future schema without modifying the main database.
4. Restore to a new file, integrity verification, compaction and rollback to
   the actual v1.1.0 binary succeed using the pre-upgrade snapshot.

Local rootless Podman passed real-engine and upgrade tests, production Compose
smoke (including UID 10001, filesystem/capability hardening and liveness), and
application-driven Compose lifecycle. Docker socket access is unavailable on
the local machine. [Docker Container CI](https://github.com/zurco34/pelican-mc-router/actions/runs/49674778866)
passed the same engine and upgrade tests, production image, Compose smoke and
lifecycle jobs on implementation commit `c1db964`. The PR's final workflow
links also record verification after documentation updates. No production deployment is touched. No backup implies a supported
in-place schema downgrade; rollback always pairs the old image with its old
verified database.

[Backend CI](https://github.com/zurco34/pelican-mc-router/actions/runs/49674778877)
and [amd64/arm64 image validation](https://github.com/zurco34/pelican-mc-router/actions/runs/49674779640)
also passed on implementation commit `c1db964`. Release publication was skipped.
Documentation-only evidence updates do not alter the validated image source.

## Resource observations

`go test -run '^$' -bench '^BenchmarkInventorySnapshot$' -benchmem
-benchtime=500ms -count=1 ./internal/runtime` on a Ryzen 5 3600X (12 logical
CPUs) measured parallel cached reads:

| Servers | Time per snapshot | Allocated per snapshot |
| --- | ---: | ---: |
| 100 | 2.35 µs | 18,432 B |
| 1,000 | 37.3 µs | 172,033 B |
| 10,000 | 301 µs | 1,687,555 B |

`BenchmarkPlanInventory` plans one primary and one alias per server:

| Servers | Time per plan | Allocated per plan |
| --- | ---: | ---: |
| 100 | 70.3 µs | 57,130 B |
| 1,000 | 835 µs | 727,776 B |
| 10,000 | 8.92 ms | 7,649,346 B |

These are synthetic local measurements, not proxy throughput or a capacity
promise. Monitoring independently caps target count, workers, packet sizes,
timeouts and cooldown; existing budget/cancellation tests verify those limits.
Large inventories still require deployment-specific measurement. Filesystem
latency and external backend availability cannot be bounded by Go contexts
alone. No architectural replacement or dependency addition was needed.

## Reproduce

```bash
export GOTOOLCHAIN=go1.26.12
cd backend
go mod verify
go test ./...
go test -race -count=1 ./...
go vet ./...
go build -trimpath -o /tmp/pelican-mc-router ./cmd/server
go build -trimpath -o /tmp/sqlite-recovery ./cmd/sqlite-recovery
govulncheck ./...
PMR_TEST_ENGINE=podman go test -race -tags=integration -count=1 -run '^TestRealBackendHardening$' -v ./internal/runtime
cd ..
PMR_TEST_ENGINE=podman ./scripts/upgrade-recovery-test.sh
docker compose --file docker-compose.yml config
```

Use `PMR_TEST_ENGINE=docker` for the Docker matrix. Integration checks fail
without an explicitly selected engine; they do not silently skip. The upgrade
script needs local v1.1.0 tag history, Python 3, Go, a container engine and
network access for image/module downloads. Run browser and Compose checks as
described in [TESTING](TESTING.md) and the [release lifecycle](RELEASE-LIFECYCLE.md).
