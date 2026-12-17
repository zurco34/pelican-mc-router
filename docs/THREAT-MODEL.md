# Threat model review

## Assets and boundaries

Pelican API credentials, bootstrap tokens, routing topology, and management
authority are sensitive. The service trusts only mounted secret files, verified
OIDC tokens for management access, the local SQLite volume, the Pelican API, and a
private routing-backend control plane.

## Controls

- Bootstrap setup is limited to an uninitialized database and mounted bearer
  token; subsequent management access requires configured authorization.
- Pelican credentials use mounted files or encrypted browser provisioning with a
  separate keyring.
- Operational endpoints are unauthenticated by design and must be protected by
  deployment network boundaries.
- Public operational responses, logs, metrics, history, fixtures, and alerts
  exclude token values, secret names, raw errors, URLs, hostnames, and server
  identifiers. Authenticated viewer/operator topology responses may contain
  server and route data; they never contain credentials or raw diagnostics.
- One active writer per managed route boundary is supported; active-active
  control planes are not.
- Containers run non-root with a read-only filesystem, dropped capabilities,
  and `no-new-privileges`.

## Private inventory views

[ADR-0009](adr/ADR-0009-private-inventory-dashboard.md) extends authenticated
topology reads to the browser. Require the viewer role for every page and the
inventory API. The operator inherits viewer access. Independently check operator
authorization and the custom CSRF header on reconciliation. A hidden button
is only a presentation choice.

Treat server names, hostnames and identifiers as untrusted values. Use Go
contextual escaping, embedded static assets with CSP hashes, frame denial,
no-referrer and no-store. The browser stores only the appearance preference.
Search operates on the rendered rows without putting terms in the URL.
Clipboard writes require a deliberate user action. Use only synthetic
addresses and identifiers for browser tests and documentation images.

## Residual risks

The operator remains responsible for reverse-proxy exposure, OIDC issuer and
role configuration, secret-file permissions, backup encryption/storage, and
keeping the management network private. Validate every upgrade with the
disposable lifecycle matrix before production use.

A viewer can copy or capture displayed private topology. Browser history,
clipboard synchronization and proxy access logs can retain identifiers even
with no-store. Restrict access on shared devices and redact detail paths in
proxy and tracing systems. A desired route can differ from a running proxy
after a policy change or failed refresh. Desired-route views do not prove reachability. Diagnostics separately labels
control-plane reachability evidence and its limitations.


## Manual destinations and route ownership

Manual configuration requires operator authorization, same-origin CSRF
headers, action-class rate limits and revision checks. The refresh lock
serializes policy and settings changes. Candidate discovery and planning
precede proxy writes. Failed activation attempts bounded compensation and
keeps durable policy as the source of truth.

Deployment CIDRs authorize arbitrary destinations. DNS names also require
explicit suffixes, all answers must pass the network policy and the chosen
literal reaches the adapter. Rebinding therefore cannot substitute a new
address between validation and proxy connection. Automatic discovery keeps
its trusted Pelican allocation boundary. Review broad allowlists carefully.

mc-router ownership intent is written before the private API mutation and
survives uncertain replies. Foreign entries cannot be deleted or overwritten.
The one-writer contract covers the journal and control API. Infrared reserves
the managed prefix and checks foreign domains and wildcards before writes.
External writers inside the same managed boundary are unsupported.

An unavailable proxy may prevent compensation. Preserve database backups,
inspect private backend state and retry reconciliation after restoring
connectivity. Migrations and legacy route adoption are described in
[manual management](MANUAL-SERVERS.md).


## Discovery reports and persisted recovery

The discovery report contains private server names, identifiers and node
topology. Viewer authorization and no-store protect its HTML and JSON views.
Only allowlisted reason codes enter diagnostics. Saved topology lives in the
existing SQLite volume. Protect backups as management-plane data.

Per-node fallbacks require the destination CIDR/DNS policy and use IP pinning.
Classification suggestions do not authorize destinations or enable routing.
Explicit links are validated under the existing refresh lock and preserve
manual identity. Linked suspension cannot be bypassed by destination errors.

The recovery snapshot is bound to deployment, panel/domain scope, policy
revisions and discovery rules. A mismatch prevents reapplication. Incomplete
pagination never authorizes deletion. Readiness remains degraded while cached
facts serve during an outage. The one-writer ownership boundary remains required.

## Active monitoring

Monitoring introduces outbound TCP/Java probes and DNS queries. Deployment
CIDRs and suffixes authorize probes; validation pins literal addresses. Manual
original names and pinned IPs must also satisfy current manual policy. Loopback,
metadata and unsafe special networks remain denied. The browser cannot submit
a target host or port. SRV targets are never dialed.

Operator/CSRF checks, the shared scan gate, fixed budgets, bounded workers and
cooldown protect active tests. Viewer reads do not probe. Packet parsing and
file observations are bounded; managed symlinks and ambiguous files are rejected.
Infrared uses a rooted file handle. Raw errors and player identities are omitted.
Metrics contain bounded labels; sanitized export excludes all topology and
server-supplied text. Local filesystem responsiveness and one active writer
remain deployment assumptions. See [monitoring operations](DIAGNOSTICS.md).

## Browser configuration and bootstrap

The public setup HTML is an empty, uninitialized-only form with no topology or authority. Mounted-token authorization and CSRF protect bootstrap operations; every bootstrap path locks on activation. Normal reads require viewer access and mutations require operator plus CSRF. Export excludes both credential values and mounted-secret names. Imported fields cannot expand deployment network authority.

New browser panel operations require pinned CIDR/DNS authorization and refuse redirects and environment proxies. Preview hashes bind the full configuration and fresh route plan. Apply serializes with existing mutations and commits configuration atomically after backend success, with bounded compensation. History stores bounded states/revisions only. See [ADR-0013](adr/ADR-0013-transactional-web-management.md).

## v1.7.0 review

The full review and remediation matrix is maintained in [HARDENING](HARDENING.md).
Shared browser CSRF guards cover legacy mutators and bootstrap as well as new
APIs. Reverse proxies must preserve browser Origin/Fetch Metadata and public
Host. All Pelican clients refuse credential redirects, even without a configured
panel destination policy. Per-page response limits bound upstream memory.
Recursive Infrared ownership checks include both wildcard operators and every
foreign file the tested engine loads. Offline snapshots include committed WAL
frames and reject absent/corrupt sources; backups remain private management
state. Cached status pointers are detached across readers. The real OIDC
issuer/JWKS and both real routing engines are exercised in automated tests.
Trusted local filesystem administration and the one-writer boundary remain
explicit assumptions, including responsiveness of mounted filesystems.

## Browser-provisioned Pelican credentials

Browser writes use the existing operator or mounted bootstrap authorization,
CSRF and action limits. Explicit panel CIDR/DNS policy pins outbound connections
and the client refuses redirects. AES-256-GCM with random nonces protects
credentials in snapshots of SQLite, including pending setup. Associated data
binds ciphertext to the exact panel URL. The independently mounted owner-only
keyring must stay outside the database and API secret directory. Credential
material is limited to the write request, internal client and protected
ciphertext. Export, history, logs, metrics and dashboards omit it. A failed
replacement leaves the working connection unchanged. The host and trusted
authentication proxy remain responsible for protecting request bodies.

## Notifications, DNS and public status

Operators configure ordinary HTTPS or Discord webhooks under the deployment
notification policy. Every DNS answer must be authorized and the connection
uses a pinned literal. Credentials remain within encrypted storage and the
outbound request. Discord messages suppress mentions, payloads contain only
event types and bounded counts, and a durable queue applies grouping and
cooldowns. Retries after an ambiguous remote response can still duplicate a
notification. Webhook history stores sanitized outcomes.

DNS automation starts disabled and connects only to each adapter's fixed
provider and identity endpoints. The network policy pins approved addresses
and enforces TLS without redirects or environment proxies. The vault binds
credentials to their provider and account. The migrated default Cloudflare
ciphertext keeps its existing vault scope. DNS mutations require operator
authorization, browser CSRF and secure credential entry. Provider results
contain credential-free operational states. The DNS worker validates record
ownership and never uses bulk zone replacement. The record read model
omits external infrastructure values. Some providers lack conditional
record mutation, so run one writer per owned record. [DNS security boundaries](DNS-MANAGEMENT.md#ownership-drift-and-interrupted-operations)

Public status is disabled by default. The data path reads a separate cached
projection of explicitly selected route hostnames and operator-provided display
labels. Optional player counts are aggregate only. The page extracts version
tokens from Minecraft responses and omits server-supplied banners. Deployment
ingress controls whether the public and management paths share an origin.

## Multi-panel boundary

Additional panel endpoints use deployment-authorized transport, credential
encryption bound to connection ID and URL, and masked API responses. Secondary
allocations pass the destination policy before use. This applies even when the
allocation comes directly from Pelican. Panel scopes isolate inventories and
override identities. Hostname collision and backend ownership checks remain
global. A persisted SQLite marker records interrupted route writes and makes
recovery visible before an operator can issue another change.

## Dependency and build controls

Workflow actions pin verified upstream commit IDs. The Dockerfile pins the
multi-architecture manifests for both base images and the BuildKit frontend.
Dependency updates propose reviewable changes. The regular CI and scheduled
scan use the Go vulnerability database. Registry, runner and APK dependencies
can still change across builds. Production publication retains source-bound
owner approval and validates the approved commit.

[GitHub Actions secure use](https://docs.github.com/en/actions/reference/security/secure-use) · [Go vulnerability database](https://go.dev/doc/security/vuln/database)
