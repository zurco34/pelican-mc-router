# Intelligent discovery

Open **Discovery** at `/dashboard/discovery`. Viewers can inspect the last
attempt, the last complete scan, all reported servers and egg classification.
Operators can save rules, run discovery and configure or adopt individual
servers. Reads use cached results and never call Pelican.

## Classification and adoption

A Minecraft egg tag remains the automatic rule. Add explicit Minecraft egg IDs
for custom eggs and save the rules, then run discovery to apply them.
Suggestions recognize specific Minecraft Java server types such as Paper,
Fabric, Forge and Vanilla Minecraft. A suggestion alone never enables routing.
A vague game or server name never classifies a server.

Choose **Configure / adopt** on an ignored row to open its server editor with
the Pelican UUID and a proposed Minecraft override. Preview and apply to
confirm it. Explicit per-server overrides take precedence and retain the
destination authorization introduced in v1.3.0.

A previously routed server whose classification changes retains its old facts
and routes with a stale warning. Resolve its egg metadata, add an explicit rule,
or disable or exclude it through its policy. Changing metadata alone does not
silently retire a working server.

## Wildcard allocations

The Discovery rules form accepts one `node ID = host` per line. A node rule
applies only to an unspecified allocation such as `0.0.0.0` or `::`.
It takes precedence over the deployment-wide wildcard fallback.

Per-node destinations must pass the deployment CIDR and DNS suffix allowlists.
All DNS answers must be permitted and the selected IP is pinned for the proxy.
Configure the v1.3.0 destination allowlists before using these rules.
A failed lookup or denied destination leaves the prior server route stale and
visible. Directly routable Pelican allocations keep their automatic behavior.

## Complete, partial and failed scans

| State | Meaning |
| --- | --- |
| Complete | The server listing established completeness and every detected server was resolved or explicitly suspended |
| Partial | Healthy servers updated while individual facts or list completeness remain unresolved |
| Failed | A usable server listing or stored policy could not be obtained |

Each row shows its classification or failure reason, node, egg, UUID, last
observation and stale flag. Raw upstream errors are excluded. A failed node
allocation lookup affects that node's detected servers. Allocations for ignored
games are not fetched.

Missing, invalid or changing pagination metadata cannot confirm absence. A
partial scan retains prior destinations for unresolved UUIDs. A complete,
consistent server listing can confirm deletion even when a separate egg or
allocation endpoint is unavailable. Explicit suspension removes routing
independently of destination lookup.

Renames and allocation changes apply only when their new facts resolve safely
and the complete desired route plan passes collision and ownership checks.
A plan or backend failure preserves the published runtime and attempts the
existing bounded route compensation.

## Link manual and Pelican records

The server editor's Manual mode accepts an optional **Linked Pelican UUID**.
The manual identity and its explicit destination, domains and aliases stay
attached to the existing registration. A successfully validated link suppresses
the duplicate automatic route identity.

A duplicate destination is reported when an independent manual record uses
the same resolved host and port as another detected registration. Link the
manual record to the corresponding Pelican UUID, or disable the duplicate.
Two manual registrations cannot link to the same Pelican UUID.

A linked Pelican suspension disables routing for that manual record. Confirmed
deletion also suspends its routing while retaining the registration for review.
An unconfirmed absence preserves its prior routes. Clear the link explicitly
to restore independent operation.

## Persistence and outages

Migration `0010_discovery.sql` adds revisioned discovery rules and the
last successfully published inventory and route plan. The SQLite volume now
contains cached private topology in addition to existing policy and settings.
Apply the same backup and access protections.

After a startup discovery failure, the application can restore the persisted
snapshot and recreate its routes. The management interface remains available,
liveness stays separate and readiness remains degraded until discovery and
reconciliation recover. Without a compatible snapshot it starts with an empty
management view and leaves backend routes untouched.

Restoration requires a matching panel/domain scope, backend deployment,
destination network policy and saved policy/rule fingerprint. A deliberate
configuration change can invalidate the prior snapshot. Review configuration
and restore Pelican connectivity rather than applying a snapshot from another
deployment. Complete scans retain their actual observation timestamps.
Restoration never refreshes the server's last-observed time.
The first scan also seeds compatible saved facts before reconciliation, so
a partial node failure during startup retains that node's prior destinations
while fresh evidence can still confirm suspension or deletion.

The backend still must be reachable to recreate lost proxy configuration.
Connectivity observations are available in [Diagnostics](DIAGNOSTICS.md). Discovery reports describe
control-plane observations and desired routing.

## API and concurrency

`GET /api/v1/discovery` returns cached report and current settings to viewers.
`PUT /api/v1/discovery/settings` requires operator access, the CSRF header
and the current revision. It accepts `egg_ids` and `node_fallbacks`.
Saving does not perform upstream requests or proxy writes. The next scheduled
or explicit reconciliation uses the saved rules.

Changes serialize with manual server changes and settings activation. Stale
revisions fail with HTTP 409. Settings writes record generic bounded audit
outcomes. The existing server configuration API accepts `linked_uuid` in
Manual mode. See [OpenAPI](api/openapi.yaml).

## Upgrade and rollback

Stop the service and take an offline database backup before upgrading. Retain
the SQLite volume and keep one active writer. No new environment variable is
required, but per-node fallbacks need the existing destination allowlists.

For rollback, stop the candidate and restore the pre-upgrade database and
previous image together. Review the backend's retained route configuration
and reconcile from the restored settings. Older versions lack discovery rules,
manual links and persisted outage recovery, so a candidate database must not
be opened with an older binary. Retain a separate candidate backup for recovery.

## Screenshots

The browser tests captured the implemented page with synthetic topology.

[Light](screenshots/v1.4.0/discovery-light.png) ·
[Dark](screenshots/v1.4.0/discovery-dark.png)
