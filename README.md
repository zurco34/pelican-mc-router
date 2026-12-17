# Pelican MC Router

**Automatic by default. Manual when necessary. Full visibility at all times.**

A lightweight, self-hosted Minecraft Java routing management platform. One Go
service discovers Pelican servers, stores configuration in SQLite and reconciles
routes into **mc-router** or **Infrared**. Minecraft traffic passes through the
selected proxy; this application manages its configuration.

## v2.0.0

- Automatic discovery with transparent classification, custom eggs, node
  fallbacks and persistent last-known-good inventory during upstream failures.
- Minecraft Servers inventory with names, destinations, domains, aliases,
  suspension/exclusion and discovery freshness; searchable, sortable and usable on mobile.
- Manual registration, destination/allocation overrides, explicit linking,
  domain/alias management and reset to automatic, with validated previews.
- Scheduled TCP/Java status monitoring, player counts, version and latency;
  independent DNS/SRV and routing-configuration diagnostics. Offline servers retain routes.
- Overview, Servers, Details, Routes, Discovery, Diagnostics, Activity, Settings
  and About; persistent Light, Dark and System appearance.
- Secure mounted-token browser setup, OIDC viewer/operator roles, CSRF,
  revision conflict protection, bounded history and secret-free configuration export/import.
- Embedded templates, CSS and JavaScript. No frontend container, runtime Node.js,
  CDN, Redis, PostgreSQL or Docker socket dependency.
- Stable `/api/v1`, Prometheus metrics and hardened Docker/Podman execution.

![Actual v2 interface, dark mode with synthetic inventory](docs/screenshots/v2.0.0/overview-dark.png)

[Light mode](docs/screenshots/v2.0.0/overview-light.png) ·
[Server inventory](docs/screenshots/v2.0.0/servers-light.png) ·
[Server editor](docs/screenshots/v2.0.0/server-editor-dark.png) ·
[Diagnostics](docs/screenshots/v2.0.0/diagnostics-dark.png) ·
[Settings](docs/screenshots/v2.0.0/settings-light.png) ·
[Mobile](docs/screenshots/v2.0.0/servers-mobile.png)

Screenshots come from real Chromium sessions against production handlers and
synthetic fixtures, identified as `2.0.0-fixture`; they contain no production data.

## Install

See the [installation guide](docs/DEPLOYMENT.md) before starting. It covers
OIDC, mounted secrets, UID ownership, network policies and browser activation.
The exact image is `ghcr.io/zurco34/pelican-mc-router:2.0.0`; availability and its
verified content digest are recorded in the [GitHub release](https://github.com/zurco34/pelican-mc-router/releases/tag/v2.0.0).

```bash
git clone --branch v2.0.0 https://github.com/zurco34/pelican-mc-router.git
cd pelican-mc-router
cp .env.example .env
# Configure OIDC, mounted secrets and the narrow network policies in the guide.
docker compose pull
docker compose up -d --no-build
```

Podman users can use `podman-compose` with the same files. Management binds to
localhost by default and fails closed until OIDC is configured; disabling OIDC
does not make management public. Visit `/setup` through the private management
origin while uninitialized, then `/dashboard` through the configured SSO proxy.

Wildcard DNS should point player domains to the proxy. Correct wildcard Pelican
allocations through deployment or node-specific fallbacks. Manual destinations
and monitoring need their own explicit CIDR/DNS policies. Generated routes are
**desired configuration**; reachability and backend evidence remain separately labeled.

## Administration and operations

| Task | Guide |
| --- | --- |
| Installation, secrets, upgrade, verified backup/restore | [Deployment](docs/DEPLOYMENT.md) |
| Deployment settings and live runtime options | [Configuration](docs/CONFIGURATION.md) |
| Browser setup, Settings, import/export, activity | [Administration](docs/MANAGEMENT.md) |
| Additional Pelican connections, panel inventory and outage isolation | [Multiple panels](docs/MULTIPLE-PANELS.md) |
| Manual servers, overrides, aliases, linking, ownership | [Server management](docs/MANUAL-SERVERS.md) |
| Custom eggs, ignored servers, fallbacks and stale inventory | [Discovery](docs/DISCOVERY.md) |
| Availability, DNS/SRV, connectivity and routing evidence | [Diagnostics](docs/DIAGNOSTICS.md) |
| Optional public Minecraft status and publication controls | [Public status](docs/PUBLIC-STATUS.md) |
| Symptoms and recovery actions | [Troubleshooting](docs/TROUBLESHOOTING.md) |
| API contract and compatibility | [OpenAPI](docs/api/openapi.yaml), [API policy](docs/API-COMPATIBILITY.md) |
| Supported platforms, versions and limitations | [Support policy](docs/DEPLOYMENT-SUPPORT-POLICY.md) |
| Release changes and migration notes | [Release notes](docs/releases/v2.0.0.md), [changelog](CHANGELOG.md) |
| Next-generation candidate evaluation, upgrades and rollback | [Candidate guide](docs/releases/next-generation-candidate.md) |
| Prepare a fresh installation interactively | [Installation helper](docs/DEPLOYMENT.md#prepare-a-fresh-installation-interactively) |
| Vulnerability disclosure and deployment boundaries | [Security policy](SECURITY.md), [threat model](docs/THREAT-MODEL.md) |

`/health` is liveness, `/ready` is readiness, and `/metrics` exposes bounded
Prometheus labels. Keep these operational endpoints private at the deployment
network boundary. Management pages/APIs require verified roles; operators
perform mutations with CSRF protection. The browser stores only appearance
under the existing `pelican-mc-router-theme` key.

Use one active writer and retain its SQLite volume. Back up offline with the
current `sqlite-recovery` tool; configuration export does not replace a database
or mounted-secret backup. Rollback pairs the old database with its old image.
Infrared uses the tested v2 alpha YAML schema and requires deployment-managed
reload supervision; readable files alone do not prove loaded proxy state.

## Development and release verification

Use the toolchain declared in [backend/go.mod](backend/go.mod). Source builds:

```bash
PELICAN_MC_ROUTER_IMAGE=pelican-mc-router:local docker compose up -d --build
```

[Architecture](docs/ARCHITECTURE.md), [testing](docs/TESTING.md),
[hardening evidence](docs/HARDENING.md), [release procedure](docs/RELEASING.md)
and the [master roadmap](docs/ROADMAP.md) document implementation and delivery.

## Next-generation candidate

The draft candidate adds durable route recovery and permits safe independent
manual edits during panel outages. It also adds guided setup and optional
browser-provisioned encrypted Pelican credentials. See the [development checklist](docs/NEXT-GENERATION.md)
and [credential guide](docs/MANAGEMENT.md#guided-setup-and-pelican-connection).
