# ADR-0014: Verified recovery snapshots and browser mutation boundaries

Accepted for v1.7.0. Extends ADR-0007 and ADR-0013; preserves their authorization,
secret-file, single-writer and transactional activation contracts.

## Decision

All browser mutations, including legacy setup/settings/route-policy APIs,
require `X-Pelican-MC-Router-CSRF: 1` when Origin or Fetch Metadata is present.
Cross-origin and sibling-origin browser mutations are refused. Reverse proxies
must preserve the public Host and browser security metadata. New APIs retain
their unconditional CSRF requirement; non-browser legacy bearer callers remain
compatible. Bootstrap responses are never cached.

All Pelican clients refuse redirects and accept only canonical HTTP(S)
endpoints without embedded credentials, queries or fragments. Responses are
bounded per request. Deployment destination policies remain the authority for
operator-configurable endpoints; legacy trusted deployment endpoints remain
supported.

Offline backup/restore uses SQLite snapshots, never raw main-file copies.
Committed WAL frames must be included. Sources must exist and pass integrity
verification; new targets are exclusive, private, verified and synchronized.
Service downtime is still required to keep the database, secrets and routing
state operationally consistent. Migration rollback restores the old database
and old image together; it never reverses SQL migrations.

Infrared ownership preflight follows the tested engine's recursive loader and
both wildcard operators. Foreign files remain untouched. Unknown or ambiguous
ownership fails before changes. The managed root filename prefix remains
reserved for one writer. Engine reload supervision remains deployment-managed.

## Consequences and evidence

Stricter endpoint validation can expose previously accepted noncanonical URLs;
operators must use the final canonical panel API URL. A non-YAML file in an
Infrared proxy tree is also loaded by Infrared and can now fail preflight;
move notes/backups outside that directory. Existing invalid readmes in tests
were changed to valid YAML comments, preserving their retention assertions.
No schema migration, frontend runtime or production service dependency is added.

See [hardening evidence](../HARDENING.md) for security tests, real-engine
compensation, actual v1.1.0 upgrade/rollback and deployment/resource results.
