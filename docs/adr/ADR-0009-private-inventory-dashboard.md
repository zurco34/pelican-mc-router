# ADR-0009 — Private inventory in the dashboard

## Status

Accepted for the v1.2.0 candidate. Supersedes the prohibition in ADR-0005
on rendering topology and server identifiers **only in authorized management
views**. Extends the read endpoint list in ADR-0007. The remaining restrictions
in ADR-0005 through ADR-0008 continue to apply.

## Context

Viewers already have access to discovered servers and desired routes through
the v1 API. Joining separate responses in a browser can mix generations and
obscure suspension, policy exclusion or failure to plan routes.

## Decision

The viewer role, including operators, may read the inventory, details and
desired routes from same-origin HTML and the additive inventory API. Read
published services as a pair. Copy the cached facts and discovery timestamp
under one lock. Use one policy read and the existing planner on that copy.
Only facts needed by the UI enter the response model.

Require verified management authorization before reads. Keep the existing
additional dashboard authorization when configured. Use no-store on management
responses, including denials. Serve only embedded, hash-authorized scripts
and styles, disallow framing and suppress referrers. Do not put topology in
public operational endpoints, metrics, logs, history or browser storage.
Redact UUID path segments from deployment access logs.

## Consequences

A valid plan can reflect a policy change before reconciliation. Its first
mapping per server is primary and remaining mappings are aliases. Invalid
plans expose no partial routes. Unreadable policy data yields unknown
exclusion. Cached facts survive a failed refresh for the lifetime of the
published runtime. Process restarts still need successful discovery.

No new write path, storage migration, proxy inspection, connectivity probe
or manual destination is introduced. The operator action remains protected
by authorization, the custom CSRF header, rate limiting and serialization.
