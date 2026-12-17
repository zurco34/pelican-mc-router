# Pelican MC Router next-generation candidate

Recommended release version **v2.1.0**. This is an additive release for the
stable `/api/v1` contract. Upgrades use forward-only SQLite migrations.

## Changes since v2.0.0

- Route changes use a durable recovery marker and transactional policy and
  snapshot commits. The dashboard shows degraded applied outcomes and when
  operator reconciliation is required. Independent manual registrations can
  use compatible cached inventory during a Pelican outage.
- Setup guides the operator through authentication, Pelican permissions,
  routing backend checks, domain selection and a route preview. Mounted secrets
  remain supported, and deployments with a dedicated encryption keyring can
  provision and rotate Pelican keys in the browser.
- Monitoring rotates through large inventories and stores bounded observations.
  The monitoring page shows player counts, availability, latency, outages and
  control-plane incident counts across four time ranges.
- Optional Discord and generic HTTPS notifications use encrypted endpoints,
  event rules, batching, cooldowns, retries and delivery history.
- Optional Cloudflare management previews, reconciles and verifies explicitly
  configured A, AAAA, CNAME and SRV records under controller ownership.
- The optional public status page displays selected servers and public connection
  hostnames, with separate controls for player counts and Minecraft versions.
- Up to four additional Pelican connections have independent credentials,
  discovery rules, base domains and discovery status. The primary panel keeps
  its existing identity and the combined inventory supports panel filtering.
- The dashboard groups navigation by task, improves mobile and keyboard
  operation, and keeps the existing Light, Dark and System preferences.

## Install or evaluate locally

The final quality pass covers primary panel connection initialization outages,
secure contexts across credential-entry workflows, and retention of compatible
fresh observations during partial monitoring scans. The optional interactive
[installation helper](../DEPLOYMENT.md#prepare-a-fresh-installation-interactively)
prepares a new private Compose deployment. Configure the identity provider
and HTTPS authentication proxy separately.

Use a disposable copy of the candidate branch and separate local data and secret
paths. Build the test image and point Compose at it.

```bash
git clone --branch candidate/next-generation https://github.com/zurco34/pelican-mc-router.git
cd pelican-mc-router
docker build --file docker/Dockerfile --tag pelican-mc-router:candidate-local .
export PELICAN_MC_ROUTER_IMAGE=pelican-mc-router:candidate-local
docker compose --file docker-compose.yml config --quiet
```

With Podman, use `podman build --format docker` and `podman compose`.
Prepare the mounted bootstrap secret, private management ingress and OIDC
using the deployment guide. Add the credential Compose overlay and a separate
keyring to enter API keys through the browser. Start the selected Compose
model, then open `/setup`. For a self-contained test with synthetic
configuration, run `./scripts/compose-lifecycle-test.sh` on a host with a
working Compose engine. [Deployment guide](../DEPLOYMENT.md)

## Upgrade and rollback

1. Stop the v2.0.0 controller, then use its recovery tool or the candidate
   recovery tool to make and verify an offline SQLite backup. Retain the
   v2.0.0 image, deployment configuration and mounted secrets.
2. Back up the credential keyring separately if the deployment uses encrypted
   credentials. Restore the original keyring with any backup containing its
   ciphertext.
3. Start the candidate against a copy of the database and review readiness,
   inventory, desired routes and backend observations. Migrations 0012–0018
   add recovery state, encrypted credentials, history, notifications, DNS
   ownership, public status and additional panel settings.
4. To roll back, stop the candidate and restore the pre-upgrade backup to a
   fresh database path. Start the matching older image against the restored
   database and its original deployment settings. Review candidate-created
   panel routes and DNS records before rollback. Earlier images cannot
   interpret candidate DNS ownership or open the upgraded schema.

For v1.1.0, the same procedure applies and the candidate also runs migrations
0008–0011. Rehearse the two paths with `scripts/upgrade-recovery-test.sh v1.1.0`
and `scripts/upgrade-recovery-test.sh v2.0.0`.
[Offline backup and recovery](../DEPLOYMENT.md) · [API compatibility](../API-COMPATIBILITY.md)

## Operational boundaries

- The controller uses one writer per routing ownership boundary. Secondary
  panels require the mounted keyring and deployment-authorized panel endpoints
  and Minecraft destinations. Settings export covers the primary configuration
  and server policies. Back up SQLite to keep additional panel identities and
  credentials, and store the keyring separately.
- Monitoring reports control-plane samples and cached state. It retains up to
  250,000 five-minute buckets across the inventory. At high cardinality, the
  oldest buckets can expire before the configured retention window. Infrared
  file evidence does not establish that a proxy has loaded the configuration.
- Generic and Discord webhook delivery is supported. A lost response can cause
  a retry after the receiving service already accepted the event.
- DNS automation manages the configured records with scoped credentials.
  The project tests provider writes against a fixture. Public status displays
  the selected hostnames and publication fields.

[Testing and performance](../TESTING.md) · [Screenshots](../DESIGN-SYSTEM.md#next-generation-candidate-screenshots) · [Threat model](../THREAT-MODEL.md)
