# Troubleshooting

Start with `/health`, `/ready` and the authenticated Overview, Discovery,
Diagnostics and Activity pages. They describe different boundaries; a green
control plane alone does not prove a player can reach Minecraft.

| Symptom | Check and action |
| --- | --- |
| Container exits / liveness unavailable | Inspect generic startup logs, image revision, writable SQLite mount, read-only secret mount, UID 10001 ownership and OIDC provider availability. Do not share environment dumps or credentials. |
| Liveness 200, readiness 503 | Setup may be incomplete or reconciliation failed. Check the readiness reason and Overview. Fix the upstream/backend problem and reconcile; retain the database and working proxy entries. |
| Dashboard/API 503 authentication unavailable | Configure and enable OIDC, issuer and audience. Disabled OIDC deliberately fails closed. It is not a public-access mode. |
| 401 / 403 | Ensure SSO forwards the verified bearer, correct issuer/audience and exact viewer/operator role. Preserve public Host, Origin, Sec-Fetch-Site and the custom CSRF header. Do not add permissive CORS or strip browser metadata. |
| `/setup` is 404 | Activation locks every bootstrap path, including after restart. Use normal authenticated Settings. Do not delete the database to regain setup access. |
| Mounted secret unavailable | Use a filename, not a path or API key. Verify regular file, owner-readable mode 600, directory traversal and UID mapping. Podman uses `podman unshare`; never loosen files to world-readable. |
| Panel connection denied or redirected | Use the final canonical Application API URL without userinfo/query/fragment. Check CIDRs, DNS suffix and every DNS answer. Browser panel operations fail closed without their explicit policy. |
| Missing server | Inspect Discovery's reason, egg ID, suspension and allocation. Add an explicit egg rule or per-server classification override. Use full manual registration where needed. Vague names do not classify a server. |
| Wrong destination | Correct the Pelican allocation or use an explicit authorized override. For wildcard allocations configure a node fallback. The address must be reachable from the proxy network. |
| Domain conflict / ownership conflict | Check all aliases, manual records and foreign backend entries, including Infrared wildcards/nested files. Never delete unrelated routes. Follow the legacy ownership adoption procedure in Manual Servers. |
| Stale inventory during outage | Cached last-known-good data is deliberate. Restore panel connectivity; incomplete listings do not prove deletion. Readiness remains degraded until successful reconciliation. |
| Manual configuration cannot be applied during outage | A new full candidate needs usable current discovery to validate global conflicts. Existing working routes remain. Restore panel connectivity before applying. |
| Minecraft offline / unknown | Read separate TCP, Java, DNS/SRV and routing findings. Authorize monitoring destinations independently. Check firewall, port, Java protocol and stale observations. An offline finding does not remove a route. |
| Proxy reports match but players fail | Diagnostics run from the control plane. Test DNS and traffic from the actual player/proxy networks. Infrared file matches do not prove the reload supervisor consumed the marker. |
| Revision conflict / invalid preview | Reload the form and preview again; another write or upstream route change invalidated the old preview. Do not bypass revision checks. |
| Import fails | Use the current export schema, bounded file size and authorized destinations. Exports omit secrets and are not database backups. Read Settings validation and Activity outcomes. |
| Theme does not persist | Keep the same scheme/host/port, permit site storage and avoid private profiles that clear site data. The key remains `pelican-mc-router-theme`. Blocked storage supports current-page appearance only. |
| SQLite migration/checksum/future schema failure | Stop the writer. Retain all files and the prior image. Verify an offline backup and restore a compatible database/image pair to a fresh directory. Never edit migration metadata or reverse SQL by hand. |
| Failed settings compensation | Restore backend connectivity, inspect private backend state and retry reconciliation. Pending state after interruption becomes failed; preserve the candidate database for investigation. |

For a support report include the version/revision from About, platform/engine,
sanitized state/reason codes and the Diagnostics aggregate export. Exclude keys,
tokens, secret filenames, panel URLs and private topology unless deliberately
sharing through a private support channel. See [support policy](DEPLOYMENT-SUPPORT-POLICY.md).

Backup/restore instructions and the tested v1.1.0 upgrade path are in
[deployment](DEPLOYMENT.md), [release notes](releases/v2.0.0.md) and
[hardening evidence](HARDENING.md). Stop before recovery, retain the original
main/WAL/SHM set, and restore the verified standalone snapshot to a fresh location.


## DNS accounts and synchronization

A denied provider connection usually means the provider or OAuth hostname
was omitted from the egress policy, credentials lack zone read access, or
the zone uses another authoritative DNS provider. Use **Test connection**
and verify the account's permissions against the provider matrix.

When **Verification pending** persists, inspect DNS activity and read the
records from the provider. Check any disputed record in the provider
console. Review a fresh preview before resuming writes. A matching value
alone gives the router no ownership of a record used by a separate DDNS
client. [Ownership and recovery](DNS-MANAGEMENT.md#ownership-drift-and-interrupted-operations)
