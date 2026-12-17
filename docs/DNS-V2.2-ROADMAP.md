# v2.2.0 multi-provider DNS development

Development continues on `feat/domeneshop-dns` from v2.1.0. The production
release, image aliases and source-bound authorization are outside this work.
Provider tests use synthetic credentials and mocked HTTP transport. Owner
review is required before merging or using the candidate against live DNS.

| Milestone | Acceptance evidence |
| --- | --- |
| 1. Provider architecture | Bounded provider adapters and capability data, multiple credential accounts and independently managed zones, one planner with safe ownership handling. |
| 2. Cloudflare migration | Upgrade a real v2.1.0 database and validate the existing ciphertext, settings, marker, provider IDs and routes. No provider write during migration. |
| 3. Registrar integrations | Domeneshop, Porkbun, GoDaddy and Namecheap fixture tests. Expose read-only operations whenever the API cannot support safe ownership. |
| 4. Hosting and independent DNS | DigitalOcean, Hetzner, OVHcloud and deSEC API contracts and fixture tests. |
| 5. Enterprise DNS | Route 53, Google Cloud DNS and Azure DNS credential, scope and API contract tests. |
| 6. Dashboard | Account tests and rotation, explicit zone selection, records, previews, activity and accessible responsive states. |
| 7. Minecraft automation | Optional names and SRV from authorized public ingress, independent from private Pelican allocations and proxy route reconciliation. |
| 8. Dynamic DNS | Existing external DDNS and wildcard records remain foreign. Native address updates require explicit authorization and a bounded source. |
| 9. Security and reliability | Ownership-safe mutation, restart recovery, credential isolation, zone boundaries, rate limits and sanitized audit history. |
| 10. Validation | Go, migration/rollback, provider fixtures, Chromium/Firefox, accessibility, Docker and Podman, production amd64/arm64 CI. |
| 11. Documentation | Compatibility and capability matrix, provider guides, migration, rollback, security and screenshots from the fixture dashboard. |
| 12. Review | Candidate commits, draft PR, exact validation results and explicit owner review gate. |

The Cloudflare marker and the existing encrypted token are kept in the migrated
account. APIs that return a durable record ID can use it with a fingerprint of
the last confirmed record. A record found after an unconfirmed create is
treated as uncertain even if its values match the desired record.

## Implementation checklist

- [x] Preserve the v2.1.0 baseline and keep the candidate on its own branch.
- [x] Dispatch provider operations through one DNS service. Scope credentials,
  rate limits, zone authorization and ownership independently.
- [x] Test v2.1.0 Cloudflare migration and exact ciphertext preservation.
  Verify backup, restore, old-binary schema refusal and rollback.
- [x] Exercise all twelve provider adapters with synthetic fixtures.
  Test individual record preflights, protected resource record sets,
  loss of acknowledgement and delayed provider readback.
- [x] Restrict Namecheap, Hetzner, OVHcloud and deSEC to read-only. Explain
  each reason in the dashboard and provider guide.
- [x] Add account testing, credential rotation, domain selection, records,
  filtering, preview and activity to the DNS dashboard.
- [x] Verify opt-in Minecraft DNS using configured public ingress, multi-panel
  routes, CNAME targets, wildcards, SRV and dynamic address file input.
  Pause automatic changes during incomplete discovery.
- [x] Verify authorization, CSRF, secure browser fields, redaction, fixed
  outbound provider origins and pagination constraints.
- [x] Run Go module verification, tests, race tests, vet, build and dependency
  vulnerability scan. Validate Compose and test actual mc-router and Infrared.
- [x] Run Chromium and full Firefox management workflows with axe. Capture
  light, dark and mobile screenshots using synthetic data.
- [x] Update setup, configuration, architecture, threat model, OpenAPI,
  migration, rollback, troubleshooting and the candidate release notes.
- [x] Open [draft PR #142](https://github.com/zurco34/pelican-mc-router/pull/142).
  Check the PR's current commit for CI results and platform validation.
- [ ] Owner reviews the candidate and its fixture-only provider verification
  before release authorization.

Integration testing does not use live DNS accounts. Changing routing or DNS
provider configuration in a running production installation requires the
deployment's normal change controls and release approval.


## Independent review checklist

Review of `4446c18` continued in the same draft pull request.

- [x] Persist DNS recovery per operation and resume unrelated writes after a restart or desired-record change.
- [x] Validate keyring and zone selection before credential preview binding, including controlled API errors.
- [x] Keep bounded record-level audit entries with credential-free previous and new values.
- [x] Serialize per account and allow other providers and dashboard requests to continue.
- [x] Share provider TTL constraints between the API, record validation and the dashboard.
- [ ] Validate against a live isolated Domeneshop subdomain after explicit authorization.
- [ ] Confirm interoperability with the owner's DDNS deployment. Synthetic tests verify preservation of an externally managed target.
- [ ] Verify the final draft head in local regression suites and GitHub Actions.
- [ ] Owner reviews and approves publication.
