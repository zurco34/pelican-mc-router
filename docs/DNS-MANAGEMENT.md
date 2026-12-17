# DNS management

DNS automation starts disabled. To enable it, deploy the separate [credential
keyring](MANAGEMENT.md#keyring-provisioning-and-rotation) and authorize Cloudflare
API destinations through `PELICAN_MC_ROUTER_DNS_AUTOMATION_CIDRS` and
`PELICAN_MC_ROUTER_DNS_AUTOMATION_DNS_SUFFIXES`. The provider endpoint is fixed
to `https://api.cloudflare.com/client/v4`. Authorize the exact hostname and
appropriate network ranges. All addresses are verified before pinning, and the
client retains TLS verification and refuses redirects.

Issue a Cloudflare API token scoped to one zone with **Zone Read** and
**DNS Edit**. The connection test can establish listing and read access.
Actual write permission is established by a successful reconciliation. See
[Cloudflare DNS APIs](https://developers.cloudflare.com/api/dns/records/).

Open **DNS management** as an operator. Enter the token in the password field,
test the connection, and select the zone. Add explicit desired A, AAAA, CNAME
or Minecraft SRV records. A, AAAA and CNAME use DNS-only mode. The content
points at the **public Minecraft proxy address or name**. SRV records use
`_minecraft._tcp.<player-hostname>` and the proxy's public port. Keep manual
DNS or wildcard records outside the managed set if preferred.

Preview lists the changes without writing to the provider. Enabling and saving
a confirmed preview schedules periodic reconciliation. **Synchronize saved
records** can run it sooner. The controller checks the live zone again before
writing, rejects conflicts and can repair drift on its own records. It preserves
foreign records, even when they have the same value. A missing or altered
ownership marker requires operator review. There is no automatic adoption.
Remove a desired record while synchronization is enabled to delete its owned
provider record. Disabling preserves existing DNS and stops future writes.

The controller stages ownership before creation and verifies its installation
marker and the provider ID before updating or deleting. An uncertain create is
resolved through a new read. Repeated writes are planned against current
provider state. Zone switching requires that any prior owned records have been
removed first. Use one writer for these records. Cloudflare does not provide an
atomic condition combining a record read with a subsequent mutation, so avoid
concurrent external writes to this application's owned records.

The Cloudflare token is encrypted in SQLite and omitted from responses, previews,
logs and exports. Each zone inspection is bounded to 1,000 records and each
desired set to 64. Provider errors and rate limits are surfaced as synchronization
status. A failed sync never removes Minecraft routes. Keep the SQLite backup
and matching protected keyring to preserve ownership and credential continuity.
