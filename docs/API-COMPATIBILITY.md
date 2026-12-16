# API compatibility policy

`/api/v1` is the stable public management contract as of v1.0.0. Additive
fields and endpoints may be introduced in v1 without changing existing field
meaning, authorization class, status-code semantics, or security guarantees.

Breaking changes require `/api/v2` and a documented migration path. A v1
deprecation will be documented in the changelog and deployment guide for at
least one minor release before removal. Public operational endpoints
(`/health`, `/ready`, `/metrics`) are outside the versioned API but retain
their documented liveness, readiness, and Prometheus semantics.

The source contract is [`api/openapi.yaml`](api/openapi.yaml). Consumers must
ignore unknown JSON fields and must not depend on response key ordering.

## Product v2.0.0

The product's major version does not rename the stable API: v2.0.0 retains
`/api/v1`, explicit schemas and existing non-browser bearer compatibility.
Additive inventory, manual management, discovery, diagnostics and configuration
resources are documented in the same OpenAPI source. Viewer reads and operator
writes remain distinct. Browser mutation CSRF and endpoint/destination validation
are security boundaries; clients cannot rely on bypassing them. Public health,
readiness and metric semantics remain unchanged.

Configuration export has its own `schema_version: 1`. Unknown fields/versions
are rejected rather than silently applied. SQLite schema versions are separate
forward-only migration filenames. Neither API nor export version authorizes an
in-place database downgrade. See the v1.1.0-to-v2.0.0 migration notes.

## Next-generation candidate

The primary panel continues using existing server IDs and policy revisions.
Additional panels return stable panel-scoped IDs. Inventory and discovery
responses can include panel metadata. Existing viewer and operator authority
classes continue to apply to the management API. The disabled-by-default public
status page lives at `/status` outside the versioned management API.

Settings export keeps schema version 1 and covers the primary configuration
and server policies. Additional panels, publication and encrypted integrations
are recovered from SQLite backups and their separately mounted keyring.
