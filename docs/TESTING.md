# Validation

Use disposable state, synthetic data and loopback ports. Keep credentials,
real topology and raw errors out of test output and screenshots.

## Go

From the repository root, format changed Go files with gofmt, then run the
following in one shell. The module retains its Go 1.26.5 language minimum
and specifies Go 1.26.12 for patched builds.

```bash
cd backend
export GOTOOLCHAIN=go1.26.12
go version
test -z "$(gofmt -l .)"
go mod verify
go test ./...
go test -race -count=1 ./...
go vet ./...
go build -trimpath -o /tmp/pelican-mc-router ./cmd/server
go install golang.org/x/vuln/cmd/govulncheck@v1.1.4
"$(go env GOPATH)/bin/govulncheck" ./...
```

To check source compatibility, rerun the Go tests with
`GOTOOLCHAIN=go1.26.5`. Use the patched toolchain for deployable artifacts.
OpenAPI tests load the repository spec and compare Chi methods, paths,
authorization classes and actual inventory responses.

## Browser

Use `DASHBOARD_FIREFOX=1` with Playwright Firefox installed to add the Gecko
theme, mobile overflow, filtering and keyboard navigation smoke test. CI runs
these checks alongside the Chromium workflows. Set `DASHBOARD_AXE` to an
installed axe-core script for WCAG checks during the Chromium workflows.

From the repository root, use an isolated test environment. Python and
Playwright are development tools only. The test build tag starts ephemeral
loopback Go servers with synthetic discovery, real planning, test authorizers
and the production HTTP router.

```bash
python3 -m venv /tmp/pmr-browser
source /tmp/pmr-browser/bin/activate
python -m pip install playwright==1.56.0
python -m playwright install --only-shell chromium
cd backend
GOTOOLCHAIN=go1.26.12 go test -tags=browser -count=1 -run '^Test(Dashboard|ManagedServers|Diagnostics|Management)Browser$' ./internal/http
```

Set `DASHBOARD_SCREENSHOTS` to an absolute output directory before the test
to save the seven previews. For an optional accessibility pass, set
`DASHBOARD_AXE` to a trusted local axe-core 4.11.1 distribution's
`axe.min.js`. The test checks WCAG A/AA rules in the captured states.
Neither variable adds assets to the application.

Check first-frame color scheme, blocked site data, OS changes, tab updates,
reopened profiles, keyboard behavior, viewer controls, operator CSRF, copying,
numeric sorting, aliases, filtering, narrow layouts, missing servers and
unavailable inventory. Automated checks supplement manual keyboard and
screen-reader review.

## Deployment

Run from the repository root with a disposable container engine and free
test ports. The scripts create and remove their own test stacks. The
lifecycle script uses a fake panel and a real mc-router. Docker may require
sudo for temporary secret ownership. With rootless Podman select
`podman-compose` on a PATH without the Docker CLI and use
`BUILDAH_FORMAT=docker` to retain the Dockerfile health check.

```bash
docker compose --file docker-compose.yml config >/dev/null
./scripts/compose-smoke-test.sh
MINECRAFT_BIND_ADDRESS=127.0.0.1 MINECRAFT_PORT=32566 ./scripts/compose-lifecycle-test.sh
```

For an authenticated restart check, use a disposable deployment with a test
OIDC issuer, mounted secrets and a fake panel. Check denied requests without
a token and with an unrelated role. Verify a viewer sees the cached server
and cannot reconcile. Set Dark with a light OS preference, restart the
container at the same origin, wait for readiness and reload. Verify Dark,
the recovered inventory and a successful operator reconciliation.
See [deployment](DEPLOYMENT.md) and the [release matrix](RELEASE-LIFECYCLE.md).

For an upgrade test, start with a separate v1.1.0 instance and choose an
explicit theme opposite the operating system preference. Close the browser.
Stop the old writer, retain a backup and replace it with the candidate using
the same test data and mounted secret references. Reopen the browser profile
on the same origin. Confirm the theme before the first paint, the presence
of inventory after readiness and the absence of bootstrap access. Repeat
on the candidate with System selected and change the OS color preference.

To verify a failed refresh, capture the authorized inventory response in
memory, then have the test panel return 503. Request reconciliation as an
operator and check that liveness stays 200 while readiness becomes 503.
Compare the cached response including its timestamp. Load all four views
and confirm that no requests reach the panel and the stale-data warning
appears. Restore the test panel and reconcile again. Expect readiness 200
and the warning to clear after reloading.


The managed-server browser test uses SQLite, discovery and the Infrared adapter
to register, override, preview, disable, delete and reset servers through the
production HTTP handlers. Set `MANAGED_SERVER_SCREENSHOTS` to a local absolute
directory to capture the editor. The runtime tests exercise both backend
adapters across database reopening, alternative allocation checks, concurrent
refresh and revision conflicts. Ownership tests cover foreign mappings,
uncertain writes and file wildcard collisions.


The discovery browser workflow runs from the managed-server fixture. It saves
custom egg IDs and node fallbacks, validates duplicate destinations, links
manual registrations and checks viewer access, mobile layout and accessibility.
Set `DISCOVERY_SCREENSHOTS` to an absolute local directory to capture the page.

Resilience tests inject node failures, egg outages, incomplete pagination and
confirmed deletion/suspension. Runtime tests reopen SQLite and restore lost
backend routes during a panel outage. The application lifecycle test starts
the real service with a saved inventory and an unavailable panel, verifies
liveness and degraded readiness, then verifies recovery after connectivity
returns. Snapshot tests reject other deployments and configuration revisions.

## v1.5.0 diagnostics

The Diagnostics browser workflow connects the real probe engine to disposable
loopback Java, invalid-status and closed-port fixtures and the Infrared adapter.
It verifies three states, search/filter, operator CSRF and cooldown, viewer
restrictions, aggregate export, 320/390px layouts and optional axe checks. It
asserts that offline routes remain unchanged. `DIAGNOSTICS_SCREENSHOTS` captures
light/dark pages. The loopback policy exists only in the browser test fixture;
production uses the restricted destination policy.

Unit tests cover frame/VarInt bounds, malformed status, authorization pinning,
manual hostname rechecks, unsafe addresses, cancellation, worker limits, stale
result invalidation, concurrent reads, extra owned routes, DNS/SRV comparison,
backend read failures, busy locks, file symlinks, export sanitization and
low-cardinality labels. HTTP tests validate actual responses against OpenAPI.
App tests prove monitoring reads cached discovery and leaves desired routes intact.

## v1.6.0 administration

The Management browser workflow uses real SQLite, the runtime coordinator, a loopback fake panel and Infrared files. It completes mounted-token setup, locks bootstrap access, tests connections, changes operational settings, registers a server and aliases, rejects a stale settings form, exports/imports a complete document and reopens durable state. It checks viewer restrictions, unknown credential fields, denied endpoints, keyboard navigation, mobile widths 320/390 and axe accessibility. `MANAGEMENT_SCREENSHOTS` captures the actual pages. Loopback authority exists only in the isolated fixture.

Runtime tests cover both adapters, dry-run isolation, stale tokens/revisions, complete discovery requirements, denied destinations, concurrent settings changes, pending setup promotion and transaction failure compensation. Store tests reopen pending state and verify interrupted recovery; scheduler and monitoring tests cover live options. HTTP tests validate schemas and the strictly limited public setup exception.

## v1.7.0 production hardening

See [HARDENING](HARDENING.md) for the evidence matrix, exact versions, resource
measurements and reproduction commands. The `integration` build tag adds
`TestRealBackendHardening`: set `PMR_TEST_ENGINE=docker` or `podman`; missing
engines fail rather than skip. The tests start only disposable, hardened
containers using pinned image digests and loopback test services. They perform
actual Java status forwarding, partial-write/commit compensation, concurrent
writes, outages, incomplete discovery, restarts and foreign ownership checks.

`PMR_TEST_ENGINE=podman ./scripts/upgrade-recovery-test.sh` runs the actual
v1.1.0 and candidate binaries against synthetic state. It needs tag history
(`git fetch --tags` for a shallow checkout), Python 3 and image/module network
access. It verifies migrations, readiness, bootstrap lockout, retained settings
and aliases, future-schema refusal and an offline snapshot/restore rollback.
Container CI executes both suites with Docker. Production Compose smoke and
lifecycle remain separate gates. Do not point any fixture at production state.

`BenchmarkInventorySnapshot` measures parallel cached reads and
`BenchmarkPlanInventory` measures primary-plus-alias planning at 100, 1000 and
10000 servers. Measurements describe the local host only. The concurrent status
mutation regression and real OIDC/JWKS signature/claim matrix run in ordinary
`go test -race ./...` without external identity providers.

## v2.0.0 release acceptance

`python3 -m unittest discover -s scripts/testing -p 'test_*.py' -v` checks source
binding, wrong branches/revisions/events, pending/failed/cancelled/latest retry
results, API outages, immutable tags and image version reuse. Publication stops
before tag/release creation when platform/runtime or digest validation fails.
Actionlint validates workflow syntax, permissions and reusable publication.

Release Container boots each actual production platform after its multiarch
build. `scripts/image-smoke-test.py` verifies OCI version/revision/architecture,
UID 10001, read-only root, actual zero effective/permitted/bounding capabilities,
no-new-privileges, liveness, unconfigured readiness, setup CSP/no-store and
fail-closed management. Its writable tmpfs is disposable test state, not the
production persistent volume. Promotion runs these checks again before pushing
and against the registry digest afterward. Local native smoke uses rootless
Podman; Docker/QEMU executes both architectures in CI.

The current screenshot set under `docs/screenshots/v2.0.0` is produced by all
four browser workflows and their existing screenshot environment variables.

## Next-generation acceptance

Rehearse the real old/candidate/old binaries with both supported upgrade sources.
The v2.0.0 fixture checks that existing manual destinations, policy revisions and
aliases survive the round trip. Both fixtures exercise restart, SQLite integrity,
backup and restore, and future-schema refusal.

```bash
PMR_TEST_ENGINE=podman ./scripts/upgrade-recovery-test.sh v1.1.0
PMR_TEST_ENGINE=podman ./scripts/upgrade-recovery-test.sh v2.0.0
```

The candidate passed all Go gates, OpenAPI contract checks, 13 release-control
tests and actionlint, and a Go vulnerability scan with no findings. Local tests
also passed Chromium with axe, Firefox smoke, both Compose model checks,
Podman Compose smoke and a fresh application-driven setup and reconciliation,
the real mc-router and Infrared integration tests, and both actual-version
upgrade and recovery rehearsals. Panel isolation, credential rotation,
transactional failure and fake Cloudflare/webhook provider paths are covered by
the Go and browser suites. The draft CI jobs validate Docker and the amd64 and
arm64 production images. [Candidate checks](https://github.com/zurco34/pelican-mc-router/pull/132/checks)

### Candidate performance

Local measurements used Go 1.26.12 on Linux amd64 with a Ryzen 5 3600X and four
Go worker threads. Benchmark numbers are the median of three synthetic runs.
They exclude upstream HTTP latency and proxy traffic.

| Operation | Time | Resource use |
| --- | ---: | ---: |
| Plan 10,000 servers with one alias each | 8.83 ms | 7.65 MB allocated |
| Snapshot 10,000 cached servers with parallel readers | 0.43 ms | 2.16 MB allocated |
| Load one server's 30-day graph from 250,000 stored buckets | 11.42 ms | 35 KB allocated, SQLite page footprint 21.45 MB |
| Fresh, unconfigured amd64 production container | — | 35.61 MB local image, 21.9 MiB application RSS |

Reproduce the Go measurements from `backend`:

```bash
GOMAXPROCS=4 GOTOOLCHAIN=go1.26.12 go test -p=1 -run='^$' \
  -bench='Benchmark(PlanInventory|InventorySnapshot|HistoryThirtyDays)$' \
  -benchmem -benchtime=400ms -count=3 ./internal/router ./internal/runtime ./internal/monitoring
```

For a container measurement, run `scripts/image-smoke-test.py --measure` with
the local image, its source revision and platform. The process RSS sample is
taken after startup in an empty, disposable deployment.

### Pre-release quality pass

The runtime tests simulate primary DNS and mounted-credential failures and
cover compatible snapshots, destination authorization and hostname ownership.
Monitoring tests cover canceled scans, temporary inventory read failures,
expiration, changed targets and the cache limit. The management browser suite
checks blocked fields at an ordinary HTTP hostname, local loopback, and an
HTTPS endpoint that forwards requests to the application without TLS.

`python3 -m unittest discover -s scripts/testing -p 'test_*.py'` includes the
installer tests. They verify private permissions, separate generated
credentials, non-secret Compose settings, unsafe input rejection and no
overwrite. Validate a generated stack with
`docker compose -f docker-compose.yml -f docker-compose.credentials.yml config --quiet`.
Go/browser tests still use synthetic credentials and separate private loopback
fixtures; no production deployment or live panel credentials are required.
See [release procedure](RELEASING.md) and [v2 checklist](milestones/v2.0.0-release.md).


## Multi-provider DNS

The DNS package exercises fixed API endpoints and record translation with
mocked HTTP. It tests migration of v2.1.0 Cloudflare ciphertext and ownership,
Domeneshop response loss and credential rotation, foreign-record protection,
enterprise request preconditions, and discovery and DDNS behavior. Review
regressions exercise per-record restart recovery, changing desired records
while readback is pending, missing keyrings, recovery of unchanged owned
records, per-account isolation, provider TTLs and resolver checks. Use the
management browser test for the multi-account dashboard. Set
`MANAGEMENT_BROWSER=firefox` to run the same flow in Firefox and
`MANAGEMENT_SCREENSHOTS` to capture the application from synthetic fixtures.

Run `PMR_TEST_ENGINE=podman ./scripts/upgrade-recovery-test.sh v2.1.0` or
use Docker to exercise the actual v2.1.0 binary, migration, candidate
restart, version refusal, offline backup and restored rollback. The
provider adapters are fixture-tested. Credentials and writes to real DNS
accounts are outside this validation.
