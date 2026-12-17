# Pelican MC Router

**Automatic by default. Manual when necessary. Full visibility at all times.**

A lightweight, self-hosted Minecraft Java routing management platform. One Go
service discovers Pelican servers, stores configuration in SQLite and reconciles
routes into **mc-router** or **Infrared**. Minecraft traffic passes through the
selected proxy; this application manages its configuration.

## v2.2.0 candidate

The development branch adds multi-provider DNS management and opt-in Minecraft
DNS automation. See the [provider capability matrix, configuration and screenshots](docs/DNS-MANAGEMENT.md).
The production installation instructions below continue to target v2.1.0.

## v2.1.0

- Connect up to five Pelican panels and filter the combined server inventory.
- Review historical availability, player counts, latency and outages.
- Optionally configure Discord or HTTPS notifications, Cloudflare DNS
  automation and a public status page.
- Use guided setup with mounted secrets or encrypted browser credentials.
  The optional installation helper prepares a fresh Compose deployment.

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

![Pelican MC Router overview in dark mode](docs/screenshots/next-generation/overview-dark.webp)

[Light mode](docs/screenshots/next-generation/overview-light.webp) ·
[Server inventory](docs/screenshots/next-generation/servers-dark.webp) ·
[Monitoring history](docs/screenshots/next-generation/monitoring-history.webp) ·
[Mobile](docs/screenshots/next-generation/servers-mobile.webp)

Screenshots come from real Chromium sessions against the application with
synthetic fixtures.

## Install

See the [installation guide](docs/DEPLOYMENT.md) before starting. It covers
OIDC, mounted secrets, UID ownership, network policies and browser activation.
The exact image is `ghcr.io/zurco34/pelican-mc-router:2.1.0`. The GitHub release
includes its verified content digest. [GitHub release](https://github.com/zurco34/pelican-mc-router/releases/tag/v2.1.0)

```bash
git clone --branch v2.1.0 https://github.com/zurco34/pelican-mc-router.git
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
| Release changes, upgrades and rollback | [Release notes](docs/releases/v2.1.0.md), [changelog](CHANGELOG.md) |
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
