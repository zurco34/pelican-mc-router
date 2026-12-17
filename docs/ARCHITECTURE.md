# Architecture

Pelican MC Router is a control-plane service for automatically maintaining
Minecraft hostname routes for servers managed by Pelican.

It does not proxy Minecraft traffic itself. Instead, it discovers servers,
generates the desired route state, and synchronizes that state with one
selected routing backend.

## System context

```text
Minecraft client
       |
       | Minecraft hostname
       v
Selected routing backend
  |-- mc-router
  `-- Infrared
       |
       | Pelican allocation IP and port
       v
Minecraft server managed by Pelican
```

The routing control plane is separate from Minecraft traffic:

```text
Pelican API
     |
     | Server and allocation discovery
     v
Pelican MC Router
     |
     | Desired route synchronization
     v
Selected routing backend
  |-- mc-router HTTP API
  `-- Infrared configuration files
```

Only one routing backend is active for a deployment.

## Responsibilities

Pelican MC Router is responsible for:

- connecting to the Pelican application API;
- discovering Pelican-managed Minecraft servers;
- reading each server's primary allocation;
- generating deterministic Minecraft hostnames;
- maintaining the desired route set;
- reconciling routes with the selected backend;
- exposing setup, server, route, and health HTTP endpoints;
- persisting application settings in SQLite;
- periodically refreshing discovered servers and routes.

Pelican MC Router is not responsible for:

- proxying Minecraft connections directly;
- starting or stopping Minecraft servers;
- managing Pelican Wings;
- modifying DNS records;
- dynamically creating Docker containers;
- accessing the Docker socket;
- requiring Traefik or another HTTP reverse proxy.

## Data plane

The data plane handles Minecraft client traffic.

```text
Minecraft client
       |
       | TCP 25565
       v
Routing backend
       |
       | Destination selected from requested hostname
       v
Pelican server allocation
```

The routing backend reads the hostname requested by the Minecraft client and
forwards the connection to the configured backend address.

For example:

```text
techopolis.mc.example.com -> 192.168.1.50:25566
```

The destination is derived from the server's primary Pelican allocation.

## Control plane

The control plane discovers and maintains routes.

```text
Pelican API
     |
     v
Pelican client
     |
     v
Server discovery
     |
     v
Route generation
     |
     v
Generic route synchronizer
     |
     v
Selected backend adapter
```

Route discovery and synchronization are independent of any specific routing
backend.

This separation allows additional backends to be implemented without
changing Pelican discovery or hostname generation.

## Route discovery

The discovery process:

1. Fetches servers from the Pelican application API.
2. Filters for supported Minecraft servers.
3. Reads each server's primary allocation.
4. Normalizes the server name into a hostname-safe label.
5. Appends the configured base routing domain.
6. Produces the desired hostname-to-backend mapping.

For example:

```text
Pelican server name: Techopolis
Routing domain:      mc.example.com
Generated hostname:  techopolis.mc.example.com
Backend allocation:  192.168.1.50:25566
```

The generated route set is deterministic. Identical Pelican state and
configuration produce identical routes.

## Route reconciliation

The synchronizer treats the discovered route set as the desired state.

```text
Desired routes
      |
      v
Generic synchronizer
      |
      | Create, update, or remove managed routes
      v
Backend adapter
```

Repeated synchronization converges toward the same result and must not create
duplicate or progressively changing route state.

The selected backend adapter translates generic route operations into the
backend-specific mechanism.

## Routing backends

### mc-router

`mc-router` is the default and recommended backend.

```text
Pelican MC Router
       |
       | Private HTTP API
       v
mc-router
```

Routes are managed through the mc-router HTTP API.

The API should remain private to the deployment network. Minecraft clients
only need access to the public Minecraft listener.

The production Compose deployment stores mc-router's temporary route file on
tmpfs. Pelican MC Router remains the authoritative source of desired route
state.

### Infrared

Infrared is supported as an optional backend.

```text
Pelican MC Router
       |
       | Managed proxy configuration files
       v
Infrared
```

The Infrared adapter:

- writes managed proxy configuration files;
- removes obsolete managed files;
- updates a reload marker after configuration changes.

Infrared file generation is isolated behind the same backend interface used
by mc-router.

## Application components

The Go backend is organized around explicit responsibilities:

```text
backend/
|-- cmd/server
|   `-- application entry point
|-- internal/app
|   `-- application construction and lifecycle
|-- internal/discovery
|   `-- Pelican server discovery and route generation
|-- internal/http
|   `-- HTTP handlers and API routing
|-- internal/pelican
|   `-- Pelican API client
|-- internal/router
|   |-- generic route synchronization
|   |-- mcrouter
|   |   `-- mc-router backend adapter
|   `-- infrared
|       `-- Infrared backend adapter
|-- internal/runtime
|   `-- runtime configuration and refresh behavior
|-- internal/scheduler
|   `-- periodic reconciliation
|-- internal/settings
|   `-- persisted application settings
|-- internal/storage
|   `-- SQLite storage and migrations
|-- pkg/config
|   `-- configuration loading and defaults
`-- pkg/models
    `-- shared domain models
```

Backend-specific details remain inside their adapters. Discovery and route
models do not depend on mc-router or Infrared implementations.

## Configuration and persistence

Configuration comes from:

- static configuration files;
- environment variables;
- runtime settings stored in SQLite.

Runtime settings include:

- the Pelican panel URL;
- the Pelican application API key;
- the base Minecraft routing domain.

The SQLite database contains persistent application state and should be
stored on durable storage.

Backend-generated temporary or derived files are not the authoritative
application state.

## Deployment boundaries

The production Compose deployment separates public and private interfaces:

```text
Host network
|-- TCP 25565
|   `-- public Minecraft listener
`-- TCP 127.0.0.1:8080
    `-- local Pelican MC Router management API

Private Compose network
|-- Pelican MC Router
`-- mc-router management API
```

Security properties of the default deployment include:

- no Docker socket mount;
- unprivileged container users;
- read-only root filesystems;
- dropped Linux capabilities;
- `no-new-privileges`;
- a private backend management API;
- a localhost-only application API by default.

Remote access to the application API should be placed behind an authenticated
reverse proxy or another trusted access-control layer.

## Extensibility

A new routing backend should implement the generic backend contract rather
than adding backend-specific behavior to discovery or scheduling.

A backend implementation should be responsible only for:

- translating generic routes into its native representation;
- reading or tracking managed route state when required;
- applying route additions, updates, and removals;
- reporting actionable synchronization errors.

This keeps the architecture open to additional routing engines while
preserving one shared discovery and reconciliation pipeline.

## Authenticated inventory and dashboard

The service keeps embedded templates, CSS and JavaScript under
`internal/http`. The shared layout uses `html/template` and a content security
policy derived from compile-time assets. No asset server or browser API
request is needed to populate a page.

1. The refresh task populates an unpublished inventory and reconciles
   before swapping the runtime pair. Failed refreshes leave the published
   generation intact.
2. A viewer request takes both services from one generation and copies the
   inventory rows and their UTC timestamp atomically. A cache miss never
   falls back to the upstream Pelican API.
3. `router.Service.PlanFor` uses the same policy source and pure planner as
   reconciliation. It returns the exclusions and desired routes for exactly
   those rows. Planning can read current SQLite policies without contacting
   either proxy.
4. `internal/dashboard` joins by immutable UUID, retains primary/alias order
   and sorts the displayed lists independently. HTML and `GET /api/v1/inventory`
   share this projection. `plan_available=false` exposes no partial routes.
   The API returns 503 for a missing inventory and 200 for a valid empty one.
5. The overview also shows the last reconciliation result and up to ten
   operational events. Readiness and historical changes refer to the tracker,
   while desired routes refer to the current plan. These can differ.

See [ADR-0009](adr/ADR-0009-private-inventory-dashboard.md) for data exposure
and [the design system](DESIGN-SYSTEM.md) for appearance and interaction.

## Manual configuration

Server configuration extends the UUID-keyed route policy with optional fields.
Independent registrations use generated IDs. Discovery applies the explicit
fields and assignment checks, then the existing planner validates primary
domains and aliases. The runtime manager previews and applies candidates under
the same lock as periodic refresh and settings activation. It publishes only
after proxy synchronization and durable policy commit. The last published
route set provides compensation during partial failures.

[ADR-0010](adr/ADR-0010-manual-server-management.md) defines precedence,
destination policy and backend ownership. [Manual management](MANUAL-SERVERS.md)
covers the operational consequences and migrations.


## Resilient discovery

Discovery exposes a bounded report alongside effective server facts. A verified
server listing authorizes absence, while each detected server resolves its
allocation independently. Prior facts fill unresolved entries and retain their
observation timestamps. Explicit suspension is authoritative independently of
allocation resolution. Suggestions remain advisory.

SQLite stores discovery rules and the last published inventory/route plan.
Snapshots include a configuration fingerprint and a deployment scope hash.
Startup can restore compatible state after an upstream failure and reapply the
saved desired routes while readiness remains degraded. Report reads are copied
under a separate read lock and never call the panel.

See [ADR-0011](adr/ADR-0011-resilient-discovery.md) and
[discovery operations](DISCOVERY.md) for completeness, linking and recovery.

## Monitoring

The multi-panel discovery coordinator assembles one inventory from bounded scans
of the enabled Pelican connections. Discovery applies overrides to scoped
identities before a single global routing plan is validated. The primary identity
namespace is unchanged. A failed panel contributes compatible stale facts and
an explicit discovery result. Panel settings, the SQLite inventory snapshot
and recovery marker commit together after the serialized backend write.

`internal/monitoring` owns bounded protocol probes and in-memory observations.
The app supplies a cached runtime projection under the existing mutation lock,
separate destination policy and backend read interfaces. Reconciliation and
monitoring run as independent lifecycle workers and stop together. Probe results
never become inputs to routing or readiness. See [ADR-0012](adr/ADR-0012-control-plane-monitoring.md)
and [diagnostics operations](DIAGNOSTICS.md) for evidence and resource boundaries.

## Transactional web management

The management document and option store live in `internal/management`; runtime coordinates a full candidate under the existing refresh lock. Package-owned transaction helpers commit settings, policies, discovery and operational options together. Live timers consume persisted options. [ADR-0013](adr/ADR-0013-transactional-web-management.md) defines preview, bootstrap, endpoint policy and recovery semantics.

## Production hardening boundaries (v1.7.0)

Shared HTTP authorization now also enforces browser mutation metadata and CSRF
for legacy routes; individual new mutation handlers retain their stricter
header checks. Pelican clients refuse redirects globally and bound response
memory. Infrared preflight mirrors recursive upstream configuration loading.
SQLite paths are URI-escaped literal files, and cached inventory detaches its
pointer-valued status field. Offline recovery uses SQLite snapshot semantics
with verification and sync rather than copying a main file without its WAL.
See [ADR-0014](adr/ADR-0014-production-hardening.md) and
[verification evidence](HARDENING.md). No package boundary or schema changes.

## v2.0.0 release contract

The runtime architecture and package boundaries remain unchanged. Product
version 2.0.0 retains `/api/v1` and export schema 1, with SQLite migrations through
0011. Release delivery is source-bound and gated by main CI, actual image boots
on both supported architectures, registry digest/metadata verification and
immutable annotated tags. [ADR-0015](adr/ADR-0015-source-bound-release-promotion.md)
defines the approval boundary; [RELEASING](RELEASING.md) defines operations.


## DNS provider accounts and ownership

The DNS service consumes provider adapters with zone discovery, listing and
individual record operations. Accounts own encrypted credentials and rate
limits. SQLite scopes authorize specific zones and persist the desired
document and record ownership separately. Migration 0019 creates the
default scope from the v2.1.0 singleton without calling the provider.
Migration 0020 persists DNS submissions before contacting providers and adds
record-level audit fields. The worker verifies each operation independently.
A per-account lock protects network operations and revisions. Cross-zone
authorization and capacity checks run under a short settings lock. Up to four
accounts can reconcile concurrently.

The routing service exposes cached public route names to the DNS worker.
DNS automation requires an authoritative snapshot and uses independently
configured public ingress. Routes stay under the existing runtime and
backend adapters. DNS synchronization has its own schedule, deadline and
audit history. See [DNS provider capabilities and limitations](DNS-MANAGEMENT.md).
