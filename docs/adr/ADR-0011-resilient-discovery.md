# ADR-0011 — Resilient discovery

Accepted for the v1.4.0 candidate. Extends ADR-0002 and ADR-0004.

Discovery records complete, partial and failed attempts with bounded reason
codes and a timestamp for each observation. Egg tags remain the default.
Configured egg IDs and explicit per-server classification are authoritative.
Name-based suggestions require operator adoption.

A successful paginated server listing must establish completeness before
absence authorizes deletion. Missing metadata, inconsistent totals and page
failures cannot establish deletion. Suspension is explicit evidence and
removes routes even when an allocation cannot be resolved.

Partial discovery carries forward prior facts for unresolved or unconfirmed
absent UUIDs. New valid facts update independently. No raw errors enter
inventory, diagnostics, history or metrics. Published facts and desired routes
are persisted with their settings scope after backend success. Restart can
restore that snapshot during an outage with readiness remaining degraded.

Discovery configuration uses SQLite revisions and the refresh lock. Manual
server linking retains the manual identity, requires the Pelican UUID and
suppresses duplicate automatic routing only after successful candidate
validation. Manual destinations retain the existing network policy.
