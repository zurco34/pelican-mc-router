# Manual server management

Open Minecraft Servers and choose **Manage servers** as an operator. Select
a saved configuration to edit an existing manual server or an override for a
Pelican server. Server details also provide **Edit server**.

## Register a server

Choose Manual server, leave UUID blank and enter a name, destination host,
port and primary public domain. Add aliases on separate lines.
Preview routes, inspect the complete desired plan and choose Apply changes.
The service generates a stable identity and stores the configuration in SQLite.
A manual server can be disabled and later enabled, or deleted with confirmation.

An independent registration needs no matching Pelican server. Setup must be
complete. An independent registration or edit can use a compatible saved
inventory with a prior complete scan when Pelican is unreachable or its
connection cannot initialize, including DNS or mounted-key failures. The plan
preserves every unrelated route. Operators still need explicit destination
authorization and a backend ownership check. Linking, Pelican overrides and
other discovery-dependent changes require usable current discovery. A degraded
preview and apply explicitly identify use of cached data.


## Correct discovery

Choose Pelican server with overrides and enter the immutable Pelican UUID.
You can start with a server's details page. Blank destination fields inherit
Pelican values. Supply an alternative allocation ID only when it is assigned
to that server in Pelican. The panel token needs permission to read allocations
and server allocation relationships. Unsupported or absent relationship data
causes a safe validation failure.

Use Force Minecraft classification to include that UUID when its egg is not
tagged Minecraft. A suspended Pelican server retains its suspension and cannot
route through this override. For a server with an unresolved primary allocation,
explicitly supply both destination fields.

Primary domains and aliases use the existing route policy. Override fields
survive refresh and restart. Choose Reset Pelican server to automatic to clear
the destination, classification, exclusion and hostname policy. A saved
configuration can be selected even if it is currently absent from inventory.

Concurrent changes use the saved revision. Reload after a revision conflict.
Preview uses a fresh discovery snapshot, checks destination policies and
ownership, and performs no backend mutation. Apply repeats validation under the
reconciliation lock. The preview does not reserve names.

## Link an existing manual server

Enter a Pelican UUID in the optional Linked Pelican UUID field, then preview
and apply. The manual identity and explicit fields are retained. The link
suppresses duplicate automatic routing and honors Pelican suspension.
A confirmed absent linked server loses routing until reviewed or unlinked.
See [discovery](DISCOVERY.md) for incomplete listings and duplicate handling.

## Authorize destinations

Set deployment configuration to the networks serving Minecraft allocations.

```dotenv
PELICAN_MC_ROUTER_ROUTER_MANUAL_CIDRS=192.168.20.0/24,10.42.0.0/16
PELICAN_MC_ROUTER_ROUTER_MANUAL_DNS_SUFFIXES=games.internal.example
```

The values are comma-separated. Manual hostnames also require an authorized
suffix. Every DNS answer must be within the allowed CIDRs. Loopback, link-local,
multicast and metadata destinations are denied. The selected answer is pinned
as an IP literal in the proxy configuration. DNS is checked again during
subsequent discovery. Network policies therefore need to describe addresses
reachable from the proxy. Use narrow CIDRs and apply outbound firewall rules
to the proxy network as appropriate.

An empty CIDR list disables new arbitrary destinations. Existing automatic
discovery continues to use Pelican allocations. Changing these deployment
settings requires restarting the application. A denied change exposes a
generic validation message and leaves the durable configuration intact.

## Backend ownership and upgrades

Use one controller writer per database and backend. Retain the SQLite volume.
mc-router records write intent and previously observed destinations in a
persistent journal scoped by a hash of the backend endpoint. An unchanged
legacy mapping may continue serving after upgrade, but its existence alone
does not establish ownership. A manual change that would modify or remove
such a mapping returns a conflict.

For legacy adoption, first back up the database and save the backend route
configuration privately. Identify the exact routes created by the prior
controller using the saved desired plan. Remove only those confirmed entries
through the private backend administration interface, then run reconciliation.
Newly recreated entries receive ownership records. Preserve all other routes.
Review the plan before enabling manual changes. Changing the backend endpoint
or losing the database requires the same ownership review.

Infrared reserves filenames beginning with `pelican-mc-router-` and ending in
`.yml`. Keep other producers outside that prefix. Aliases for one server share
one file. A desired hostname that overlaps a foreign file's domain or wildcard
causes a conflict before managed files are written. Invalid or unreadable foreign
proxy configuration also blocks changes until repaired. Symbolic links cannot
be used as managed output files.

## Failure, backup and rollback

Apply validates the candidate, records a pending route operation, synchronizes
the proxy, then commits the SQLite policy and recovery snapshot together before
publishing the inventory. A failed transaction retains the previous policy
and attempts to restore its routes. A failed compensation or process
interruption leaves a persistent recovery warning. The dashboard's existing
operator reconciliation action retries from durable configuration and keeps
backend ownership checks in force. New writes wait for recovery.
An applied result carrying `applied_with_recovery_warning` is already saved.
Open the saved record before attempting another change. Clients can supply a
UUID in the optional `Idempotency-Key` header for registration. Reusing that key
after a committed registration conflicts with its existing identity.
 A failed write attempts bounded restoration
of the last published routes. A failure can require operator repair if the
proxy remains unavailable. The durable configuration remains the startup
reconciliation source. Generic outcomes appear in the existing action and
operational history APIs.

Take an offline backup before upgrading. Migrations 0008 and 0009 extend route
policies and introduce revision tombstones and mc-router ownership records.
Older binaries do not understand manual destination semantics. Roll back using
the pre-upgrade database and previous image while stopped. Restore the associated
proxy configuration and reconcile after reviewing the previous desired plan.
Retain the candidate backup if manual records must be recovered later.

## API

Authorized viewers can read `GET /api/v1/server-configurations`.
Operators can preview or apply through the same-origin endpoints below with
`X-Pelican-MC-Router-CSRF: 1`.

| Operation | Endpoint |
| --- | --- |
| Register | POST /api/v1/server-configurations |
| Preview registration | POST /api/v1/server-configurations/preview |
| Edit, disable, reset or delete | PUT /api/v1/server-configurations/{serverUUID} |
| Preview existing change | POST /api/v1/server-configurations/{serverUUID}/preview |

Use revision zero for a new record. Send the current revision for edits.
Modes are `manual`, `override`, `automatic` and `delete`. Reset and deletion
accept mode and revision only. Legacy route-policy writes return a revision
conflict for records with server overrides, protecting those fields.
See [OpenAPI](api/openapi.yaml) for the request and response schemas.

## Monitoring manual destinations

Manual routing authorization and monitoring authorization are separate.
Configure the monitoring CIDRs as well as the existing manual destination
policy to enable Java/TCP checks. Probes revalidate original hostnames and
pinned addresses against current manual policy. Offline and unknown findings
never delete manual configuration or its routes. See [Diagnostics](DIAGNOSTICS.md).

Configuration export/import includes stable registrations, overrides and aliases. Full-document application advances policy revisions, so old server editor forms must reload. Network authorization is retained by the deployment. See [web administration](MANAGEMENT.md).
