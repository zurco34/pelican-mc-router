# Pelican MC Router

Automatic Minecraft hostname routing for servers managed by Pelican.

Pelican MC Router discovers Minecraft servers through the Pelican API,
generates hostname routes, and synchronizes them with a selected routing
backend.

## Features

- Automatic discovery of Pelican-managed Minecraft servers
- Hostname generation using a configurable base domain
- Backend-independent route discovery and synchronization
- mc-router integration through its HTTP API
- Optional Infrared configuration generation
- Deterministic and convergent route reconciliation
- Docker-first deployment model
- REST API and a same-origin operations dashboard with persistent Light, Dark and System modes

## Supported routing backends

### mc-router

`mc-router` is the default and recommended routing backend.

Pelican MC Router manages its routes through the private mc-router HTTP API.
The API should only be exposed on a trusted internal Docker network.

```yaml
router:
  backend: "mc-router"
  domain: "mc.example.com"

mcrouter:
  api_url: "http://mc-router:8080"
```

### Infrared

Infrared remains available as an optional backend. Pelican MC Router writes
managed proxy configuration files and updates a reload marker after changes.

```yaml
router:
  backend: "infrared"
  domain: "mc.example.com"

infrared:
  proxies_path: "/etc/infrared/proxies"
  reload_marker_path: "/etc/infrared/control/infrared.reload"
```

## Routing flow

```text
Minecraft client
        |
        v
Selected routing backend
  |-- mc-router
  `-- Infrared
        |
        v
Pelican-managed Minecraft server
```

For example, a Pelican server named `Techopolis` can be exposed as:

```text
techopolis.mc.example.com
```

## Wildcard Pelican allocations

Pelican nodes may publish allocations with `0.0.0.0` or `::`. These values are
listener bind addresses and cannot be used as remote routing destinations.

Configure a reachable fallback destination when a node uses wildcard
allocations:

```dotenv
PELICAN_MC_ROUTER_DISCOVERY_WILDCARD_BACKEND_HOST=192.168.1.10
```

The correct address depends on the deployment network and must be reachable
from the routing backend. Routable allocation IPs returned by Pelican continue
to be used unchanged.

## Architecture

```text
Pelican API
    |
    v
Route discovery
    |
    v
Generic route synchronizer
    |
    v
Selected backend adapter
  |-- mc-router HTTP API
  `-- Infrared configuration files
```

Only one routing backend is active for a deployment.

## Health and status endpoints

- `GET /health` is process liveness and returns plain-text `OK`. Docker
  liveness checks continue to use this endpoint.
- `GET /ready` is readiness and returns JSON. It is ready only after setup and
  the latest completed configured reconciliation has succeeded. A reconciliation
  failure makes it not ready until a later reconciliation succeeds.
- `GET /api/v1/status` returns the setup state, readiness result and reason,
	build version and revision, plus cached reconciliation fields: `in_progress`,
	completed outcome and timestamps, duration, consecutive failures, a
	sanitized error summary, and bounded route diagnostics (`desired`, `created`,
	`updated`, `deleted`, and `changed`).
  It does not trigger discovery or backend work.
- Authorized `GET /` requests return `307 Temporary Redirect` to `/dashboard`
  under the same viewer authorization used by the management dashboard.
- `GET /dashboard` renders cached operational state for browser use. Loading the
  page does not itself trigger reconciliation and it must remain private or
  behind authenticated reverse-proxy access control. The dashboard follows the
  browser or operating-system light/dark preference by default; an explicit
  choice is stored in browser `localStorage` and is not sent to the service.
  Verified OIDC authorization is required for normal management access after
  bootstrap; see [dashboard OIDC authorization](docs/adr/ADR-0006-dashboard-oidc-authorization.md).
- `POST /api/v1/dashboard/reconcile` is available only with enabled dashboard
  OIDC protection, the configured operator role, and the same-origin
  `X-Pelican-MC-Router-CSRF: 1` request header. It runs through the existing
  serialized reconciliation path and returns safe cached reconciliation status.
- `GET /metrics` exposes Prometheus text metrics. It includes standard Go and
  process collectors plus these reconciliation metrics:
  - Counter: `pelican_mc_router_reconciliation_total{result}` with fixed result
    values `not_configured`, `success`, and `failure`.
  - Histogram: `pelican_mc_router_reconciliation_duration_seconds`.
  - Gauges: `pelican_mc_router_reconciliation_last_success_timestamp_seconds`,
    `pelican_mc_router_reconciliation_consecutive_failures`, and
    `pelican_mc_router_reconciliation_in_progress`.

Metrics never use server names, hostnames, URLs, or errors as labels. Metrics
state is process-local and resets when the service restarts. `/health` remains
the Docker liveness endpoint and `/ready` remains the readiness endpoint.

Authenticated viewers can read up to 100 recent, safe events from
`GET /api/v1/operational-history`. Events contain only timestamps, fixed
kind/outcome values, and bounded route-change counts; they never contain errors,
credentials, server identities, hostnames, or URLs. Example alert rules are in
[`docs/prometheus-alerts.yml`](docs/prometheus-alerts.yml); keep labels
low-cardinality and free of topology or error text.

## Management interface

Open `/dashboard` through the authenticated management origin. The overview
shows control-plane readiness, counts, recent activity and the last
reconciliation. Only an operator can use **Reconcile now**.

- [Minecraft Servers](docs/screenshots/servers-light.png) at
  `/dashboard/servers` lists the cached Pelican inventory. Search by name,
  UUID, identifier, host, port or domain, filter by routing state, and sort
  with the column buttons or mobile selector. Copy hosts and domains on
  HTTPS or localhost. Choose a name for `/dashboard/servers/{serverUUID}`.
- [Routes](docs/screenshots/routes-dark.png) at `/dashboard/routes` lists
  desired mappings, including aliases. A planned route does not verify the
  proxy configuration or Minecraft availability.
- [GET /api/v1/inventory](docs/api/openapi.yaml) provides the same viewer
  data. A missing cache returns 503. A failed plan preserves discovered
  facts with `plan_available=false`.
- Choose Light, Dark or System in the header. Site data preserves the
  v1.1.0 preference across navigation and restarts at the same origin.
  With storage blocked the selection lasts for the current page.

[![Overview in dark mode with synthetic data](docs/screenshots/overview-dark.png)](docs/DESIGN-SYSTEM.md)

See the [design and screenshots](docs/DESIGN-SYSTEM.md), [test instructions](docs/TESTING.md)
and [milestone checklist](docs/milestones/v1.2.0-interface-overhaul.md).
Operators can register independent servers, correct Pelican destinations,
manage aliases and reset overrides through the server editor. Preview checks
the whole route plan before application. Configure destination allowlists
before using manual addresses. See [manual management](docs/MANUAL-SERVERS.md).
The [Discovery page](docs/DISCOVERY.md) explains classification, supports custom
egg IDs and node fallbacks, and preserves prior inventory through partial
failures and restarts. Manual records can link explicitly to Pelican servers.
Monitoring remains on the [roadmap](docs/ROADMAP.md).

## Deployment

The production-oriented Docker Compose stack includes Pelican MC Router,
mc-router, private control-plane networking, persistent SQLite storage, and
least-privilege container settings.

Versioned multi-platform container images are published to:

```text
ghcr.io/zurco34/pelican-mc-router
```

For the pinned `v1.1.0` release configuration, create the environment file
and start the pinned production images after the image is published:

```bash
cp .env.example .env

docker compose pull
docker compose up --detach --no-build
```

Podman Compose is also supported:

```bash
cp .env.example .env

podman-compose pull
podman-compose up --detach
```

Building from source remains available for development:

```bash
PELICAN_MC_ROUTER_IMAGE=pelican-mc-router:local \
  docker compose up --detach --build
```

See [Docker Compose deployment](docs/DEPLOYMENT.md) for initial setup,
networking, security, source builds, and upgrade instructions.

## Releases

See the [changelog](CHANGELOG.md) for release contents, known limitations, and
security-related deployment details.

## Project status

Under active development. Configuration formats and deployment behavior may
change under the stable v1 compatibility policy.

The v1.5.0 monitoring candidate adds [Diagnostics](docs/DIAGNOSTICS.md), with
separate Java status, TCP, DNS/SRV and backend configuration evidence.
Explicit deployment allowlists authorize probes. Offline servers retain routes.
See the [milestone checklist](docs/milestones/v1.5.0-diagnostics.md) and [roadmap](docs/ROADMAP.md).

The v1.6.0 candidate completes [web administration](docs/MANAGEMENT.md), including secure browser setup, Settings, Activity, About, transactional previews and secret-free configuration import/export. Review the [checklist](docs/milestones/v1.6.0-management-interface.md) before evaluation.

## v1.7.0 hardening candidate

The production-hardening milestone adds WAL-safe offline recovery, stricter
browser mutation and panel credential boundaries, recursive Infrared ownership
checks and real proxy/upgrade verification. See [review evidence and compatibility
notes](docs/HARDENING.md) before testing this candidate. No v1.7.0 image has been
published by this milestone. Retain a verified offline backup and build the
review branch under its own local tag:

```bash
export PELICAN_MC_ROUTER_IMAGE=pelican-mc-router:v1.7.0-review
export PELICAN_MC_ROUTER_VERSION=1.7.0-review
export PELICAN_MC_ROUTER_REVISION="$(git rev-parse HEAD)"
docker compose build
docker compose up -d --no-build
```

Use the matching old image and pre-upgrade database for rollback. Production
release approval remains separate.
