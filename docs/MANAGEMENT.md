# Web administration

The shared dashboard now provides Overview, Minecraft Servers, server details,
Routes, Discovery, Diagnostics, Activity, Settings and About. Viewer accounts
can inspect configuration and history. Operators can preview and confirm changes.
Server domains, aliases and destinations remain in the existing server editor;
egg IDs and node fallbacks remain on Discovery.

## Deploy and bootstrap

Keep the mounted-secret, private management-network and verified OIDC setup.
Configure the panel network policy before using browser setup or changing its
endpoint. For example, substitute the actual panel network and DNS suffix:

```dotenv
PELICAN_MC_ROUTER_MANAGEMENT_PANEL_CIDRS=192.168.50.0/24
PELICAN_MC_ROUTER_MANAGEMENT_PANEL_DNS_SUFFIXES=panel.example.net
```

The panel hostname needs both an allowed suffix and permitted addresses. Every
answer is checked and a literal is pinned. Loopback, link-local and known metadata
addresses are denied. Requests bypass environment HTTP proxies, retain TLS
hostname verification and reject redirects. Use the canonical Application API URL,
without userinfo, query parameters or fragments. Prefer HTTPS.

Visit `/setup` while uninitialized. Its public HTML contains an empty form only;
it returns no configuration or credentials and grants no management authority.
Enter the deployment-mounted bootstrap token, Pelican secret filename, panel URL
and base domain. Test connections, preview routes, then confirm activation.
All setup reads and mutations require the bootstrap bearer token; mutations also
require the CSRF header. Activation uses the existing pending-generation record.
The setup form and APIs return 404 after activation, including after restart.
Normal administration then uses the configured OIDC proxy and verified roles.

Never enter an API key in the filename field. Mounted credentials remain on the
server. Tokens are not put in URLs, cookies or localStorage by the application.
Reverse proxies must preserve Authorization for the bootstrap API paths and
forward verified OIDC bearer tokens on normal management paths. Preserve CSP,
no-store, no-referrer and CSRF headers; do not inject scripts into pages.

Existing REST setup remains compatible. When panel policy is configured it also
protects legacy setup validation and periodic discovery. Without the new policy,
existing configured runtime behavior remains available but new browser endpoint
configuration and tests fail closed. Provision OIDC before activation.

## Settings, previews and application

Settings manages the panel endpoint, optional mounted credential rotation, base
domain, discovery interval and monitoring interval/timeout/workers/public-port/DNS
expectations. A blank credential field retains the current credential. Neither
its current filename nor value is returned. Existing legacy credentials can be
retained until explicitly rotated to a mounted file.

Preview performs fresh, complete discovery, validates all server settings and
destination policies, plans the full route set and checks backend ownership.
It makes no backend or active configuration changes. Review the displayed route
count and destinations, then confirm Apply. At most 1,000 preview rows are shown;
the count and omitted-row indicator describe the complete plan.

Application revalidates the configuration revision and exact route preview.
Changes to rules, policies, settings or upstream route facts require a new
preview. A complete candidate is synchronized before settings, policies,
discovery rules and operational options commit in one SQLite transaction.
Existing policy identities advance their editor revisions. Failure attempts
bounded restoration of the previous route plan and retains prior durable settings.
An unavailable backend can prevent restoration; restore connectivity and reconcile.

Pending, applied and failed states describe the last Settings/import transaction,
not a claim that all later independent rule changes are already reconciled.
Activity records bounded transaction and reconciliation history. Failed attempts
can reuse the next revision number. A process interruption leaves pending state
visible as failed after restart. If commit succeeds but the recovery snapshot
cannot be saved, the response explicitly says applied with recovery unavailable.

Saved operational options override their deployment defaults and apply without
restart. The discovery timer resets and monitoring wakes with the new options.
Old monitoring findings are invalidated when their operational configuration
changes. Network allowlists, mounted secrets, OIDC and backend selection remain
deployment-managed and require restart. Imports cannot expand this authority.
Connection tests read configuration; Infrared file readability does not prove
loaded proxy state or end-to-end Minecraft connectivity.

## Import and export

Export downloads a versioned JSON document containing panel URL, domain, operational
options, discovery rules and all persisted server policies/registrations. It
contains private topology, but excludes credential values and mounted-secret
references. Protect the file accordingly. It is not a SQLite or secret backup.

Import loads a candidate into the form. It does not write configuration until
preview and confirmed application succeed. Existing credentials are retained;
provide a mounted filename explicitly when moving to another installation.
Manual identities, overrides and aliases are preserved. Unknown fields,
unsupported versions, denied destinations and conflicts are rejected.

Documents support up to 512 policies and 3 MiB. Requests are bounded to 4 MiB.
Preview/application requests have a 20-second deadline, with bounded compensation
following failure. Very large or slow panels may require fixing connectivity or
using existing narrower administration flows before a full-document change.
No incomplete discovery snapshot is accepted for a full configuration apply.

## Backup, upgrade and recovery

Migration `0011_management.sql` adds operational options and bounded transaction
history. Stop the writer and take a verified offline database backup before
upgrading. Retain the data volume and prior pinned image. Back up mounted secrets
separately; never add them to configuration exports or Git.

Rollback requires stopping the candidate and restoring the pre-upgrade database
and matching image together. Do not open a migrated database with an older binary.
After restoring, review backend state and reconcile. A JSON configuration import
cannot restore ownership journals, history, secret files or the complete database.
Use the existing offline recovery tools and [deployment guide](DEPLOYMENT.md).

Results and history remain separated: generated routes are desired configuration;
Diagnostics provides timestamped backend and reachability evidence. About shows
build/runtime information without environment variables or credentials.

## Guided setup and Pelican connection

The initial wizard verifies the mounted bootstrap token, shows the deployment's
administrator access configuration, tests the Pelican Application API, checks
the configured routing backend, and guides the operator through the base domain,
discovery preview and activation. Keep the management origin private and reach it
over HTTPS or loopback. OIDC issuer, audience, roles and trusted proxy behavior
remain deployment configuration. The wizard displays the configured backend
and tests its control plane. Backend choice, network policy and DNS authority
belong to the deployment.

Open **Pelican connection** to test, preview and apply a new endpoint or
credential. The test reads nodes, eggs, the complete paginated server inventory
and allocations for nodes represented in that inventory. Authentication,
permission/resource and address-policy failures have separate messages. The
test has a bounded duration and checks at most 128 nodes. Actual routing
preview also checks discovery and ownership. If the panel is empty, the test
cannot establish access to allocations on future nodes. The page shows the
last complete discovery and the last successful reconciliation.

Mounted API key files still work. With the separate encryption keyring
configured, enter a new Application API key directly in the password field.
Enter one credential source at a time. Leave both blank to retain the current
credential. Changing the URL of a browser-provisioned connection requires a
replacement credential because the stored ciphertext is bound to that URL.
Failed validation leaves the active connection intact. The preview token binds
the submitted key via a keyed digest, and exports omit credentials and key
references.

### Keyring provisioning and rotation

Use a separate owner-only directory, mounted read-only at
`PELICAN_MC_ROUTER_SECRETS_ENCRYPTION_KEY_DIRECTORY`. Provide a regular file
named `keyring` with one base64-encoded 32-byte key. For development or a new
dedicated installation, create it with restrictive permissions:

```bash
install -d -m 700 credential-keys
(umask 077 && openssl rand -base64 32 > credential-keys/keyring)
```

Set directory and file ownership for container UID/GID 10001 using the same UID
mapping described in [deployment](DEPLOYMENT.md). Keep the keyring separate
from the SQLite volume, mounted API secrets, Git, backups of the database,
and configuration exports. Use protected keyring backups and keep them apart
from encrypted database backups. The optional Compose file
`docker-compose.credentials.yml` mounts the keyring directory. Include it on
each Compose command for this deployment.

To rotate, add a fresh key as the first line and retain the old key in a
subsequent line. The first key encrypts new values and up to three older
keys remain available for decryption. Restart, enter and validate the panel's
working key, then apply the replacement so it is encrypted with the new key.
Verify discovery after restart before removing the superseded key. Preserve old
key backups for corresponding database backups. If all matching keys are lost,
the ciphertext cannot be recovered. Provision a new keyring and a newly issued
panel API key, or switch to an authorized mounted API secret.

Migration 0013 adds ciphertext support to pending setup. Existing mounted-secret
and legacy records retain compatibility. Backup and rollback still pair the
database with the matching image and independently protected secrets.
