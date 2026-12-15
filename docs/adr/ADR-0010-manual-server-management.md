# ADR-0010 — Manual server management

Accepted for v1.3.0. Supersedes the destination restriction in ADR-0008
and extends its policy identity to generated IDs for independent servers.

- One route policy per identity owns primary domain, aliases and exclusion.
  Pelican overrides use the immutable Pelican UUID. Independent servers use
  a generated ID. Disabled servers remain in inventory. Pelican suspension
  always prevents routing.
- Per-field overrides take precedence over acknowledged Pelican allocation
  assignments. Force Minecraft applies only to the selected UUID. Reset
  removes all override fields and restores discovery and generated naming.
- A deployment-supplied CIDR list grants destination networks. Hostnames
  additionally require an explicit DNS suffix allowlist. Resolve absolute
  names, check every answer and send a validated IP literal to the proxy.
  Deny special-use local and multicast destinations. An empty CIDR list
  disables arbitrary destinations. Proxy network ACLs remain advisable.
- Candidate preview and application use the existing planner. Serialize
  operator changes with settings changes and periodic refreshes. Confirm
  revision and validate the full plan before backend mutation. Apply the
  candidate before committing policy and attempt bounded compensation on
  partial failure. A restart reconciles from durable settings.
- mc-router uses a durable ownership ledger under the existing one-writer
  contract. A foreign hostname with a different destination blocks the plan.
  A matching legacy route stays in use but does not transfer ownership.
  Operators can recreate only the prior controller's routes on a private
  backend to establish ownership. Infrared reserves its existing managed file
  prefix, rejects foreign hostname collisions and groups aliases per server.
- Keep OIDC, CSRF and generic bounded audit events. Never expose credentials
  or raw resolver and adapter errors through the new API.
