# Configuration reference

The authoritative deployment example is [`.env.example`](../.env.example), the
source-build YAML example is [`backend/configs/config.yaml`](../backend/configs/config.yaml),
and the API schema is [OpenAPI](api/openapi.yaml). This guide explains precedence
and operational effects; use those files for exact names and defaults.

## Precedence

Startup defaults are overridden by `config.yaml` in `./configs` or the working
directory, then environment variables with prefix `PELICAN_MC_ROUTER_` (dots in
YAML keys become underscores). Docker Compose passes only the variables listed
in its model; adding an arbitrary variable to `.env` alone does not inject it
into a container. Review `docker compose config` locally without sharing its
private topology.

After setup, SQLite is authoritative for the active panel endpoint/credential
reference, base domain, discovery rules and server policies. Saved operational
discovery/monitoring options override deployment defaults. Changing an environment
default does not silently replace a saved value. Settings shows current values
and deployment authority. Imported configuration cannot expand network access.

## Deployment-managed controls

| Group | Configuration | Effect |
| --- | --- | --- |
| Image | `PELICAN_MC_ROUTER_IMAGE` | Pin `ghcr.io/zurco34/pelican-mc-router:2.1.0` or its release digest. |
| Bind | `PELICAN_MC_ROUTER_BIND_ADDRESS`, `PELICAN_MC_ROUTER_HTTP_PORT` | Host management listener; localhost default. |
| OIDC | `PELICAN_MC_ROUTER_DASHBOARD_AUTH_*` | Verified issuer, audience, exact viewer/operator roles and discovery timeout. Disabled means fail closed. |
| Secrets | `PELICAN_MC_ROUTER_SECRETS_HOST_DIR`, `...SECRETS_BOOTSTRAP_TOKEN_NAME` | Host directory mounted read-only; owner-only files, names without paths. |
| Panel authority | `PELICAN_MC_ROUTER_MANAGEMENT_PANEL_CIDRS`, `...PANEL_DNS_SUFFIXES` | Browser panel changes/tests and policy-managed discovery; DNS needs both an allowed suffix and all permitted answers. |
| Manual destinations | `PELICAN_MC_ROUTER_ROUTER_MANUAL_CIDRS`, `...MANUAL_DNS_SUFFIXES` | Independent destinations, overrides and node-specific fallbacks. Empty CIDRs deny arbitrary destinations. |
| DNS provider authority | `PELICAN_MC_ROUTER_DNS_AUTOMATION_CIDRS`, `...DNS_SUFFIXES` | Fixed DNS provider and OAuth endpoints. Empty CIDRs deny provider traffic. |
| Dynamic public ingress | `PELICAN_MC_ROUTER_DNS_AUTOMATION_PUBLIC_IP_FILE` | Optional absolute path to a read-only file containing one public IPv4 address, one public IPv6 address or both. A zone must individually opt in to dynamic ingress. |
| Probe authority | `PELICAN_MC_ROUTER_MONITORING_CIDRS`, `...MONITORING_DNS_SUFFIXES` | Separate TCP/Java monitoring permission, including automatic servers. |
| Wildcard default | `PELICAN_MC_ROUTER_DISCOVERY_WILDCARD_BACKEND_HOST` | Routable fallback for Pelican `0.0.0.0` / `::` allocations. |
| Backend | YAML `router.backend`, `mcrouter.api_url`, `infrared.*` | One active backend; Compose selects mc-router. Backend switching remains deployment-managed. |
| Storage | YAML `database.path` / `...DATABASE_PATH` | Private persistent local SQLite path; literal filename, not SQLite URI. Preserve the volume. |
| HTTP/retries | `...SERVER_*_TIMEOUT`, `...RETRY_*` | Positive bounded timeouts and read retry defaults. Mutations are not blindly retried. |

Restart after changing deployment authority, OIDC, mounted-secret configuration,
backend or bind settings. Restart does not delete persisted manual settings.
Secret contents remain deployment-mounted and never appear in the browser.
Do not put API keys in `.env` or URL queries. Use canonical HTTPS panel API URLs.

## Browser-managed controls

Settings manages the panel endpoint, mounted credential rotation, base domain,
discovery interval and monitoring intervals/timeout/concurrency/public port/
expected proxy IPs. Discovery manages egg IDs and per-node fallbacks. Server
editors manage destinations, allocations, primary domains, aliases, links,
exclusion, disabling and reset to automatic. Preview and confirm changes as an
operator. Concurrent forms require reload after revision conflicts.

Live operational options apply without restart. Route settings apply through
serialized, validated reconciliation; failed changes keep prior durable state
and attempt route restoration. A saved/applied settings transaction is distinct
from later route/monitoring observations. See [administration](MANAGEMENT.md).

## Network and naming rules

CIDRs are comma-separated and intentionally narrow. A hostname requires an
explicit DNS suffix and every answer within permitted CIDRs. Loopback, link-local,
multicast and known metadata destinations are denied for configurable outbound
connections. DNS is validated and a literal pinned; panel TLS retains the original
hostname. Automatic discovery trusts existing Pelican allocations; configurable
manual destinations and monitoring remain separately authorized.

A domain must be a valid DNS hostname, unique across the complete route plan and
free of foreign proxy ownership conflicts. Infrared `*` and `?` wildcards and
recursive foreign files also participate. Offline Minecraft servers retain routes.
