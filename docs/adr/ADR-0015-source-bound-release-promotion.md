# ADR-0015: Source-bound release promotion

Accepted for v2.0.0 under explicit user authorization to merge, tag and release
the completed milestone after validation. Extends the release gates; does not
change runtime configuration or API compatibility.

## Decision

The connected repository tools can publish commits and merge PRs but do not
provide tag/release creation. Keep release credentials in GitHub Actions and
implement auditable promotion from validated main rather than workstation tokens.
A reviewed request binds the version to a fingerprint of all source paths,
contents and executable modes, excluding only the request itself. The current
main SHA must have successful Backend and Container main-push CI. Only then may
a narrowly permissioned job build and boot both production architectures,
publish and verify immutable registry content, and create the annotated tag and
GitHub release. Tag-triggered publication uses the same gate. No source can
silently inherit approval from an unrelated commit.

## Consequences

A main merge with matching approved intent and successful CI can publish the
release automatically; preparing the request therefore requires explicit release
authorization. Failed or absent CI, stale intent, wrong branch/revision,
ambiguous registry state and conflicting tags fail closed. Image versions and
Git tags are immutable; retries reuse only matching verified artifacts.
Publication evidence lives in the workflow and attached manifest so recording
it does not require modifying the already tagged source. See [RELEASING](../RELEASING.md)
for retry behavior, token trigger semantics and verification steps.
