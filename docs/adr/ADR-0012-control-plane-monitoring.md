# ADR-0012 — Control-plane monitoring

Accepted for the v1.5.0 candidate. Extends ADR-0009 through ADR-0011.

`internal/monitoring` consumes cached topology through a narrow source and
reads backend-independent route observations. `internal/app` supplies wiring,
source projection, lifecycle and deployment policy. Monitoring never writes
routes or influences reconciliation readiness. Results remain memory-only.

Java status, TCP reachability, DNS/SRV findings and observed route configuration
are independent evidence. Only a valid Java status response produces online.
The network is labeled control-plane; existing adapters offer no proxy-side
probe executor. Infrared file observations cannot prove loaded runtime state.
No end-to-end or proxy-network verification is inferred.

Outbound probes require separate deployment CIDRs and hostname suffixes and
pin an authorized literal. Manual destination names and pinned addresses are
also checked against their existing policy. The HTTP API accepts existing
server IDs rather than configurable test destinations. Operator authorization,
CSRF, global cooldown and an exclusive bounded pool prevent browser-driven
uncontrolled probing. DNS SRV targets are resolved but never dialed.

Reads invalidate results after cached facts change or expire. Interactive tests
update one row and mark aggregate evidence partial. Offline servers keep routes.
Backend observations use existing ownership boundaries and reject busy locks.
Fixed frame, time, count and filesystem budgets bound diagnostic work.

Private viewer reports contain topology; exports include aggregate allowlisted
findings only. Public metrics have bounded state/outcome labels and a scheduled
scan timestamp. No raw upstream diagnostics or player identities are retained.

Monitoring settings stay deployment-managed because they authorize outbound
network access. A future settings UI must preserve that trust boundary. No
schema migration, Node runtime, separate frontend or additional service is added.
