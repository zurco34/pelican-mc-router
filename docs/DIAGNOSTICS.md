# Monitoring and diagnostics

Open **Diagnostics** at `/dashboard/diagnostics`. Viewers read cached results
and export aggregate findings. Operators can test an existing server using
**Test connection**. Page loads, search, filtering and exports never initiate
network checks or Pelican requests. Reload to see scheduled updates.

## Configure probes

Monitoring starts with the application and waits the configured interval after
each scan. Network authorization remains deployment-managed and requires restart. In v1.6.0, Settings persists operational intervals, timeouts, workers and DNS expectations without restart; migration 0011 is described in [web administration](MANAGEMENT.md).

Set narrow networks that contain the backend allocations you want to probe:

```dotenv
PELICAN_MC_ROUTER_MONITORING_CIDRS=192.168.50.0/24,fd42:1234::/64
PELICAN_MC_ROUTER_MONITORING_DNS_SUFFIXES=games.example.net
PELICAN_MC_ROUTER_MONITORING_INTERVAL=60s
PELICAN_MC_ROUTER_MONITORING_TIMEOUT=3s
PELICAN_MC_ROUTER_MONITORING_CONCURRENCY=4
PELICAN_MC_ROUTER_MONITORING_EXPECTED_PROXY_IPS=203.0.113.90,2001:db8::90
PELICAN_MC_ROUTER_MONITORING_PUBLIC_PORT=25565
```

Use actual deployment ranges and public proxy IPs in place of these examples.
Expected proxy IPs are literal comma-separated IPv4/IPv6 addresses. They are
used for comparison and are never dialed. The public port describes the
Minecraft proxy listener, not each server's allocation port.

Empty monitoring CIDRs block TCP and Java probes, producing **unknown** with
a policy explanation. DNS queries for configured public route names still run.
A hostname destination also needs a matching monitoring DNS suffix, and every
DNS answer must pass the network policy. A permitted literal IP is pinned for
the connection. The existing policy denies loopback, link-local, unspecified,
multicast and known metadata addresses, including within configured ranges.

Manual destinations, explicit allocation/classification overrides and node
fallbacks must also pass their existing manual destination policy. The original
manual hostname and pinned destination are revalidated before connecting.
Removing its DNS suffix cannot be bypassed using its cached literal IP.
Changing monitoring authorization never changes routing authorization.

The interval supports 10 seconds through 24 hours. The timeout supports 100 ms
through 10 seconds and covers authorization, TCP, Java response and DNS for
one server together. Concurrency supports 1 through 16 workers. Invalid
monitoring settings fail startup before initial route reconciliation.
Compose forwards all seven settings. Native deployments can use the matching
`monitoring` YAML keys from `backend/configs/config.yaml`.

## Interpret availability

| Availability | Evidence | Next action |
| --- | --- | --- |
| Online | A valid Minecraft Java status response | Inspect player counts, advertised version and status latency |
| Offline | TCP connection failed or timed out | Check allocation, service, firewall and control-plane network path |
| Unknown, TCP reachable | Java status failed, was invalid or is disabled | Check server type and status support; TCP alone does not prove Java availability |
| Unknown, policy denied | Authorization blocked the probe | Review monitoring CIDRs/DNS suffixes and manual destination policy |
| Unknown, pending | No current check or target changed | Wait for monitoring or run an operator test |
| Unknown, disabled | Server is excluded, suspended or has no desired route | Review routing and discovery configuration |

Latency covers TCP connection plus the Java status response, rather than an
ICMP ping or a Minecraft ping/pong exchange. Player counts and version are
server-advertised facts. MOTDs, icons and player identities are discarded.
Malformed or oversized protocol packets remain unknown. Slow status responses
can exhaust the shared per-server budget, leaving DNS findings unknown.

Monitoring uses the **control-plane network**. Both existing routing adapters
lack a proxy-side diagnostic execution interface. Shared Compose networking
does not prove an identical proxy path. Proxy-network and end-to-end verification
are explicitly false. A control-plane failure may coexist with a working proxy
connection. No Docker socket, remote command execution or extra agent is used.

Reachability never participates in route generation, reconciliation, liveness
or readiness. An offline Minecraft server retains its route. Discovery freshness
is shown independently and cached destinations may still be probed during a
Pelican outage. Current probe results are cached in memory and start unknown
after a restart. An incomplete scan keeps still-fresh observations for unchanged
targets within the cache limit. Retained results keep their original timestamps
and do not generate new history or notifications.
Changed destinations, domains, authorization names or discovery freshness
invalidate old observations. Results older than twice the configured interval
become unknown when read. Monitoring does not refresh discovery.

## Compare backend configuration

Each server compares its current desired domains and destination against an
independent read. This never writes to the backend.

- **mc_router_api** reads the actual mc-router control API configuration.
- **infrared_files** reads managed generated files. A file match cannot prove
  which configuration the running Infrared proxy loaded.
- **matched** means all desired domains have the expected destination.
- **missing** or **mismatch** identifies route drift independently of Java status.
- **unknown/unavailable** means observation failed or reconciliation held the
  backend lock. Retry after reconciliation completes.
- **stale/partial** means the aggregate cannot describe a current complete plan.
  Interactive tests update one row, leaving full-plan evidence partial.

The route-difference table retains expected and observed destinations for
missing/mismatched domains and extra managed entries at the last scheduled
scan. Malformed destinations are replaced with a bounded generic label.
Up to 4,096 differences are retained, with an explicit omitted count.

A full scan counts unexpected entries only within recorded mc-router ownership
or the Infrared managed prefix. Foreign entries never count as application
owned and are never modified. A backend mutation during a check can change
configuration after it is observed; timestamps describe observations, not a
transaction spanning the proxy and network.

## Check DNS and SRV

Each desired primary domain and alias has separate address and SRV findings.
They do not change the Java availability state.

- **resolved_unverified** means DNS resolved, but expected proxy IPs were not
  supplied. This cannot establish correct deployment DNS.
- **verified** means every returned address matches an explicitly configured
  expected proxy IP; it does not prove those addresses are reachable.
- **address_mismatch** means at least one address differs. Review A/AAAA records
  and the expected IP list.
- **unresolved**, **lookup_failed** or **target_unresolved** requires checking
  DNS records, resolver connectivity or the SRV target's A/AAAA records.
- **port_mismatch** means an SRV port differs from the configured public port.
- **absent** is normal for the default public port 25565.
- **missing_for_custom_port** means clients need an explicit port or a suitable
  `_minecraft._tcp` SRV record for the custom public listener.
- **unavailable** means an SRV target explicitly disables the service.

An SRV target can have addresses even when the original domain has none. Read
both findings together. SRV targets are resolved for comparison and never
followed for a TCP connection. The service does not manage DNS records.

## Traffic and resource bounds

Scheduled and operator scans share one exclusive gate and one worker pool.
A busy scan rejects interactive requests with HTTP 429. Interactive tests have
a global five-second cooldown and the existing HTTP action limiter. They
accept only cached server IDs; callers cannot submit an arbitrary destination.

One scheduled batch has at most 30 seconds of work, capped by the interval.
Interactive work has at most 12 seconds. Each backend read has at most two
seconds of network budget and fails immediately if its reconciliation lock is
busy. Local Infrared storage must be responsive; OS filesystem stalls cannot
be interrupted by a Go context. Use local storage and the one-writer contract.

Each batch and interactive target selection covers at most 2,048 targets, 64 domains per server and 16 SRV
records per domain. The UI and API report omitted server counts; omitted
servers remain unknown. Protocol frames are bounded to 128 KiB. Infrared
inspection rejects symlinks, inspects at most 10,000 directory entries and
limits managed input to 16 MiB and 32,768 domains. Oversized or ambiguous
backend observations are unavailable, never guessed to match.

## API, export and metrics

- `GET /api/v1/diagnostics`: viewer-authorized cached topology and observations.
- `POST /api/v1/servers/{serverUUID}/diagnostics`: operator-authorized test with
  `X-Pelican-MC-Router-CSRF: 1`. HTTP 200 can contain offline or unknown findings.
- `GET /api/v1/diagnostics/export`: viewer-authorized attachment containing
  aggregate bounded states and counts. It excludes names, IDs, domains,
  destinations, advertised versions, player identities and raw errors.

All management responses use `Cache-Control: no-store`. Export is deliberately
aggregate; use the private interface to associate findings with a server.
Never export a raw authenticated topology response as a sanitized report.

Prometheus adds `pelican_mc_router_monitoring_servers{state}`,
`pelican_mc_router_monitoring_scans_total{result}` and
`pelican_mc_router_monitoring_last_completed_timestamp_seconds`. Labels have
fixed allowlisted values. Server counts describe the latest observed report;
use the timestamp to detect a stalled or stale scheduled monitor. No server,
hostname, destination, URL, version or raw error is a metric label.

## Upgrade and rollback

Take the normal offline SQLite backup and retain the volume and prior image.
There is no v1.5.0 schema migration. New authorization settings require restart.
When rolling back, remove unsupported monitoring configuration and restore the
previous pinned image. Follow the existing database/image compatibility rules
for earlier migrations. Monitoring itself has no durable state to restore.

Screenshots from the real browser workflow with synthetic fixtures:
[Light](screenshots/v1.5.0/diagnostics-light.png) ·
[Dark](screenshots/v1.5.0/diagnostics-dark.png).

Protocol reference: [Minecraft Java Server List Ping](https://minecraft.wiki/w/Java_Edition_protocol/Server_List_Ping).

## Historical monitoring

Open **Monitoring** for one-hour, 24-hour, seven-day and 30-day views. Select a
server for player counts, availability, latency, observed outage duration and
routing discrepancies. Select the system view for routing and discovery
failures. Each view also provides an accessible table of the aggregate data.

The controller aggregates checks into five-minute SQLite buckets and widens
buckets for longer views. Availability is the percentage of online checks
among resolved online/offline checks. Unknown checks and unobserved intervals
do not count as outages. Uptime covers consecutive recent checks, with gaps
and target changes resetting continuity. Sparse history is expected for large
inventories or disabled monitoring. It is not an end-to-end availability SLA.

`PELICAN_MC_ROUTER_MONITORING_RETENTION_DAYS` configures 1–30 days of retention.
A cap of 250,000 aggregate buckets can shorten history in large installations.
A scheduled cleanup runs with monitoring. Old records are removed logically.
Use the offline recovery utility's compact operation to reclaim SQLite file space.
No player names, addresses, protocol text or other player identifiers are stored.
