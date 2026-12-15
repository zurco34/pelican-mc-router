# ADR-0013 — Transactional web management

Accepted for the v1.6.0 candidate. Extends ADR-0007 through ADR-0012.

The HTTP layer renders shared Settings, Activity, About and bootstrap forms.
`internal/management` owns non-secret document models, operational-option storage
and bounded transaction history. `internal/runtime` coordinates candidate
validation, backend synchronization, atomic persistence and publication under
the existing refresh lock. Store-specific transaction helpers keep SQL ownership
in settings, discovery and routepolicy packages.

A configuration fingerprint protects against concurrent and legacy API edits.
A preview token binds the complete request and freshly generated routes. Apply
repeats discovery, planning and ownership validation. It commits all durable
configuration together only after synchronization, with bounded compensation on
failure. Published routing rebinds to the live policy store. Pending attempts
become failed on interrupted startup; post-commit recovery-snapshot failures
remain explicitly applied rather than misreported as rolled back.

Operational discovery/monitoring options are persisted and applied live. Network
policy, OIDC, mounted secrets and backend choice remain deployment authority.
Monitoring consumes immutable per-scan option snapshots and invalidates stale
findings after option changes. No new runtime service or frontend dependency is
introduced.

The empty `/setup` form is a public bootstrap entry point only while uninitialized.
It exposes no configuration. Data and mutations remain mounted-token protected;
mutations additionally require CSRF. Activation preserves pending-generation
promotion and locks every bootstrap path. Normal management requires verified
OIDC roles. No browser session, token persistence or arbitrary proxy trust is added.

Browser-selected Pelican endpoints require deployment CIDRs and DNS suffixes.
All answers are checked and pinned; redirects and environment proxies are refused.
Existing API behavior remains compatible when this optional deployment policy is
absent, while new browser endpoint operations fail closed. Credentials and current
secret references are never returned or exported. Configuration history contains
bounded states and revisions, rather than identities or sensitive field values.

SQLite uses one shared serialized connection so operational option reads cannot race bootstrap transaction lock upgrades. This matches the supported single-writer deployment contract.
