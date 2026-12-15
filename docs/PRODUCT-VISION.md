# Pelican MC Router through v2.0.0

**Automatic by default. Manual when necessary. Full visibility at all times.**

A self-hosted operator should be able to discover a Java Minecraft server,
understand its public hostname and private destination, correct exceptions
and diagnose failures without editing SQLite. The controller manages routes.
Minecraft traffic flows through one selected proxy, mc-router or Infrared.

## Product principles

- Start from Pelican facts. Show the source and freshness of information.
  Explicit overrides will win until reset. Temporary failures must never imply deletion.
- Separate discovered facts, policy, desired routes, backend observations
  and Minecraft availability. Each claim needs its own evidence.
- Keep topology private. Verify OIDC roles, protect browser writes against
  CSRF, retain mounted secrets and bootstrap protections and bound audit data.
- Keep one Go service with embedded HTML, CSS and JavaScript, SQLite, a stable
  v1 API, low-cardinality metrics and hardened Docker and Podman deployment.
- Preserve last-known-good operation and unrelated routes. Require validation,
  recovery instructions and a review gate before each release.

The [roadmap](ROADMAP.md) separates delivered behavior from future plans.
Through v2 the scope is a single panel, one active writer and one routing
backend. DNS automation, public status pages, notifications, additional
engines, Bedrock, Kubernetes and historical player statistics are deferred.
