# Notifications

Use **Notifications** from the private dashboard. Configure a Discord webhook
and a generic HTTPS webhook independently as an operator. Each channel starts
disabled. Choose events and a delay/cooldown, save, then send a test to the
saved endpoint if needed. The dashboard shows delivery outcomes and counts
without revealing the webhook URL.

Provide the separately mounted encryption keyring described in
[management](MANAGEMENT.md#keyring-provisioning-and-rotation). Authorize the
receiver network and hostname using narrowly scoped
`PELICAN_MC_ROUTER_NOTIFICATIONS_CIDRS` and
`PELICAN_MC_ROUTER_NOTIFICATIONS_DNS_SUFFIXES`. For a hostname, every DNS answer
must be allowed. HTTPS retains normal certificate verification and each
connection pins its resolved address. Redirects and environment proxies are
disabled. Discord accepts only the official `discord.com/api/webhooks/` endpoint.
Generic HTTPS endpoints receive `event`, `count` and `source` JSON fields. The
payload omits names, topology and provider responses.

The supported events cover Minecraft offline/recovered, Pelican
unavailable/recovered, routing failure, DNS mismatch, three consecutive
synchronization failures and recovery required. Unknown, stale and timed-out
cycle entries do not count as offline. Repeated observations of the same state
do not produce more events. Notifications report endpoint-specific evidence
starting from the first applicable observation after enablement.

The durable queue groups events by channel and event class. Delay schedules
each group, cooldown bounds repeated delivery, and each dispatch processes at
most one group. Transient transport/provider errors and HTTP 429 use bounded
delayed retries. A provider that accepts a request but loses its response can
receive the same aggregate on retry. Delivery history is bounded. Saving new
channel settings discards its previous queue so an obsolete endpoint cannot
receive pending incidents. Optional email is outside this candidate stage.
