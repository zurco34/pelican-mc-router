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
