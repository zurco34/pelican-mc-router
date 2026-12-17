# DNS management

DNS synchronization starts disabled. Pelican MC Router can inspect DNS zones
without changing them. Enabled synchronization manages only reviewed A, AAAA,
CNAME and Minecraft SRV records. DNS status describes the provider
configuration. The Diagnostics page checks actual DNS resolution and Minecraft
reachability separately.

![DNS management in dark mode](screenshots/v2.2.0/dns-dark.webp)

[Light mode](screenshots/v2.2.0/dns-light.webp) · [Mobile layout](screenshots/v2.2.0/dns-mobile.webp)

## Deployment and first use

1. Set up the separate [credential keyring](MANAGEMENT.md#keyring-provisioning-and-rotation).
   Keep the keyring outside SQLite and store both backups separately.
2. Permit the exact provider hostnames from the matrix below in
   `PELICAN_MC_ROUTER_DNS_AUTOMATION_DNS_SUFFIXES`. Authorize all of their
   resolved addresses via `PELICAN_MC_ROUTER_DNS_AUTOMATION_CIDRS`. The dashboard lists the exact provider and OAuth hostnames under **DNS provider network requirements**. Changes to
   this network policy require a restart. Retain normal TLS certificate
   verification. Avoid broad ranges where individual provider egress can
   be authorized safely.
3. Open **DNS management** as an operator over HTTPS. Local loopback is
   supported during development. Add a named provider account, enter the
   provider credentials, and use **Test connection** before saving.
4. Select **Authorize a domain**, choose a saved account, test it, and select
   a zone from the returned list. Account credentials do not authorize DNS
   writes by themselves. A zone must also be explicitly configured.
5. Enter the desired records or configure public Minecraft ingress. Use
   **Preview records** to inspect the changes. Saving a disabled zone keeps
   it read-only. When ready, enable synchronization and save a new preview.
   **Synchronize saved records** runs the same reconciler as the worker.
6. Select **Read records from provider** to compare observed, desired and
   managed records. Search and filter by record type or status. Activity
   shows the hostname, record type, provider, previous and requested values,
   and whether the provider accepted or verified each operation. Use
   **Check DNS resolution** to compare saved desired records with answers
   returned by the controller's resolver. DNS caches and CNAME chains can
   differ from the provider API. A resolver result cannot alter ownership or
   schedule a write.

Accounts and zones can run simultaneously. A zone may be assigned to one
account. Overlapping parent and child zones are rejected to keep authorization
unambiguous. Select one default domain for the DNS page. Rotate credentials
by editing the saved account and supplying a complete replacement set. The
service tests the candidate credentials against every attached zone before
saving them. A rejected rotation keeps the previous credential. Blank
fields retain the saved credential. Disable an account to pause its zones
while keeping existing DNS. An account can be removed after all its zones
are removed. For the migrated default scope, clear the zone after safe
cleanup to retain the legacy API entry point.

## Provider capabilities

All provider adapters were tested with synthetic credentials against HTTP
fixtures. A successful connection test establishes readability. Write
permissions are verified only through an authorized synchronization.

| Provider | Egress hostname | Credential and minimum access | Supported operations and limits |
| --- | --- | --- | --- |
| Cloudflare | `api.cloudflare.com` | Create an API token with Zone Read and DNS Edit for the selected zone. | A, AAAA, CNAME and SRV. Address and CNAME records use DNS-only mode. Supports auto TTL. Ownership uses the installation marker and record ID. [DNS API](https://developers.cloudflare.com/api/dns/records/) |
| Domeneshop | `api.domeneshop.no` | Create an API token and secret and enter both. The domain must have DNS enabled. | A, AAAA, CNAME and SRV. TTL uses 60-second increments from 60 to 604800. Durable numeric IDs and exact fingerprints protect existing records. [API v0](https://api.domeneshop.no/docs/) |
| Porkbun | `api.porkbun.com` | Create an API key and secret, allow DNS management for the selected domains and opt in each domain for API access. | A, AAAA, CNAME and SRV. A 600-second TTL works for new configurations. Individual record IDs are used for edits and cleanup. [API and key setup](https://kb.porkbun.com/article/307-getting-started-porkbun-api) |
| GoDaddy | `api.godaddy.com` | Create a personal access token with `domains.domain:read` and, for writes, `domains.dns:update`. GoDaddy must host the authoritative DNS. | A, AAAA, CNAME and SRV with DNS API v3 individual record IDs. TTL 600–86400 seconds. The integration uses v3 PATs. [DNS API](https://developer.godaddy.com/en/docs/api-users/domains/manage/dns) |
| Namecheap | `api.namecheap.com` | Enable API access, create or rotate the API key, and enter your username and allowlisted outbound IPv4 address. Use a zone hosted by Namecheap. | Read-only A, AAAA, CNAME and SRV inventory. `setHosts` replaces the complete host list and can delete unrelated records. [Read API](https://www.namecheap.com/support/api/methods/domains-dns/get-hosts/) · [Write API](https://www.namecheap.com/support/api/methods/domains-dns/set-hosts/) |
| DigitalOcean | `api.digitalocean.com` | Generate a token with `domain:read`. Add `domain:create`, `domain:update` and `domain:delete` for full record management. | A, AAAA, CNAME and SRV through individual record IDs. Use final dots for fully qualified CNAME and SRV targets in the DigitalOcean dashboard. [Domain records API](https://docs.digitalocean.com/reference/api/reference/domain-records/) |
| Hetzner | `api.hetzner.cloud` | Generate a read-only token for the Hetzner Cloud project that hosts the DNS zone. | Read-only A, AAAA, CNAME and SRV inventory. The adapter avoids updating or removing record sets without conditional writes. [Hetzner Cloud API](https://docs.hetzner.cloud/reference/cloud) |
| OVHcloud | `api.eu.ovhcloud.com` | Create an application key, secret and consumer key with GET access to `/domain/zone` and the selected zone's record paths. | Read-only A, AAAA, CNAME and SRV inventory on the European endpoint. The provider refresh operation can publish changes staged by other clients. Zone inspection supports up to 128 records. [DNS zones API](https://developers.eu.ovhcloud.com/reference/network/) |
| deSEC | `desec.io` | Create a long-lived token and restrict it to read access. Use a token policy with no record writes. | Read-only A, AAAA, CNAME and SRV inventory. Full-set replacements and deletes lack the conditional protection this adapter requires. [RRsets API](https://desec.readthedocs.io/en/latest/dns/rrsets.html) |
| Amazon Route 53 | `route53.amazonaws.com` | Enter a scoped AWS access key and secret. Supply the session token for temporary credentials. Grant `ListHostedZones`, `GetHostedZone` and `ListResourceRecordSets`. Add `ChangeResourceRecordSets` restricted to the selected zone, record types and names for writes. | Public zones and simple single-value A, AAAA, CNAME and SRV sets. Updates atomically delete the exact prior set and create its replacement. Aliases and advanced routing policies are protected. Private zones are excluded. [IAM actions and conditions](https://docs.aws.amazon.com/service-authorization/latest/reference/list_route53.html) |
| Google Cloud DNS | `dns.googleapis.com`, `oauth2.googleapis.com` | Enable Cloud DNS and paste the service-account key JSON for the selected project. Give the account managed-zone get/list and record-set list permissions. Grant changes.create and the relevant record-set create/update/delete permissions for writes. | Public zones and simple single-value A, AAAA, CNAME and SRV sets. Updates use atomic Changes whose deletions match the exact existing RRset. Routing policies and private zones are excluded from automation. [Cloud DNS API](https://docs.cloud.google.com/dns/docs/reference/rest) · [Service-account keys](https://developers.google.com/identity/protocols/oauth2/service-account) |
| Microsoft Azure DNS | `management.azure.com`, `login.microsoftonline.com` | Create an Entra app registration and client secret. Enter its client ID, secret and `tenant-ID/subscription-ID/resource-group` in the account form. Grant DNS zone and record read access for that resource group and record writes on the authorized public zones. | Public zones and single-value A, AAAA, CNAME and SRV sets. Creates use an absent-record precondition. Updates and cleanup use an ETag and a persisted ownership marker. Aliases and private zones are excluded from automation. [Azure DNS record sets](https://learn.microsoft.com/azure/dns/dns-zones-records) |

## Minecraft and dynamic DNS examples

- **Fixed address.** Authorize `mc.example.net` and set the ingress IPv4,
  IPv6 or both. If the public listener is on port 25577, put 25577 in
  the public port field to produce Minecraft SRV records.
- **External DDNS.** Enter `home-ddns.example.net` as the CNAME target.
  The DDNS updater continues maintaining its own target. The router manages
  configured Minecraft subdomains such as `survival.mc.example.net`.
- **Wildcard.** Maintain the wildcard through the DNS provider or the
  existing updater. Choose **Existing wildcard DNS** for the zone. Provide a
  public target hostname when generating SRV records for a nonstandard port.
- **Dynamic address from a file.** Mount a directory read-only into the
  container, set `PELICAN_MC_ROUTER_DNS_AUTOMATION_PUBLIC_IP_FILE` to
  an absolute container path in that directory and choose the dynamic
  ingress mode in the zone. Put one public address per line with at most
  one IPv4 and one IPv6 address. Update the file atomically using the same
  mounted directory. The router updates its own DNS records after an
  address change. A missing, invalid or unreadable file pauses changes.
  This mode does not need an external IP service or listen for updates.

Automation follows the Minecraft hostnames already present in the desired
route plan, including manual registrations, aliases and additional panels.
Configure server hostnames or aliases in **Minecraft Servers** before expecting
DNS records for them. Use the UUID displayed in server details to include or
exclude individual servers. The public endpoint fields never derive from
internal Pelican allocations. A complete discovery snapshot is required for
automation, so an outage or incomplete scan pauses automatic DNS changes.
Explicit zone records take precedence for the same hostname and type.
A CNAME colliding with address records requires operator review.

## Ownership, drift and interrupted operations

The controller makes no provider writes during a preview. A save confirms
the reviewed configuration and the account revision. Reconciliation reads the
current provider state again before submitting changes. It preserves unrelated
records even if their values match desired ones. Read-only inspection can
also display infrastructure records without revealing their values.

Providers with durable IDs require the acknowledged ID and the exact last
confirmed record to edit or clean up a record. Cloudflare can use its marker
to recover an ID after a lost response and restore drift. For the ID and
fingerprint providers, external changes or an unacknowledged create can
require review rather than automatic repair. The app does not infer ownership
from matching values. Route 53 and Google Cloud DNS use the unique zone,
hostname and record type tuple as the identifier for a simple RRset. Their
conditional deletion protects changed values. An equivalent value deleted and
recreated by another client at the same tuple cannot be distinguished from
the original. Keep other writers away from the same owned hostname and type.

The service journals each submitted record operation before contacting the
provider. Verification uses the submitted value and provider ID, even if
the desired configuration changes in the meantime. The worker can verify
an earlier write after a restart and continue processing other names.
Four background account slots bound parallel work. Operations for the same
account serialize. Healthy accounts can start their next scheduled pass while a slow account is still working through its zones.

If the provider acknowledges a write before it appears in the zone,
**Verification pending** indicates that readback is outstanding. **Uncertain**
indicates that an operation was submitted without a reliable acknowledgement.
Read the provider records and check provider activity before clearing an
unresolved action:

- For a record that is absent at the provider, remove it from desired
  configuration before choosing **Clear intent**.
- If the original owned record is still exactly as it was before the
  operation, pause the zone before choosing **Clear intent**. Its ownership
  and provider value are retained.
- Resolve unexpected, externally changed or foreign records with their
  owner. Clearing an intent requires an operator and a fresh provider read.
  The recovery action never writes to the provider or adopts an existing
  record.

To clean up a record the router owns, remove the desired record, review the
preview and synchronize the enabled zone. Disabling the account or zone leaves
existing DNS in place.

A zone allows 64 desired records by default. Operators can set the zone limit
from 1 to 256, and generated Minecraft records count toward the same limit.
An installation supports up to 16 accounts and 32 authorized zones. Each
provider read is bounded, and rate limits apply by account. The dashboard
supplies provider-specific TTL defaults and validates manual and generated
record TTLs before preview. DNS failures remain independent of the proxy
route configuration.

## Upgrade and rollback

Migration 0019 moves the existing v2.1.0 singleton into a default Cloudflare
account and zone. It keeps the exact encrypted token, existing ownership
marker, revision, status and record IDs. The migration has no provider
effects. Migration 0020 adds the DNS operation journal and record-level
activity. It preserves known ownership evidence for earlier candidate scopes
that were awaiting verification. Existing enabled synchronization resumes
after restart.

Take an offline SQLite backup and preserve the matching protected keyring
before upgrading. To roll back, stop the candidate and restore that
pre-upgrade database with the v2.1.0 image and matching keyring. The older
binary rejects the newer schema. A database restore does not revert changes
already accepted by a DNS provider. Compare provider audit history and
revert candidate-owned changes explicitly before re-enabling the prior
writer. [Backup and restore procedure](DEPLOYMENT.md) ·
[Release candidate notes](releases/v2.2.0.md)
