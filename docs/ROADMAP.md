# Roadmap

## Product milestones

See the [product vision](PRODUCT-VISION.md) and the acceptance checklist for each milestone.
The v1.1.0 release is the starting point. The v1.2.0 milestone is approved and merged through [PR #124](https://github.com/zurco34/pelican-mc-router/pull/124).
The v1.3.0 milestone is approved and merged through [PR #125](https://github.com/zurco34/pelican-mc-router/pull/125).
The v1.4.0 milestone is approved and merged through [PR #126](https://github.com/zurco34/pelican-mc-router/pull/126).
The v1.5.0 milestone is approved and merged through [PR #127](https://github.com/zurco34/pelican-mc-router/pull/127).
The v1.6.0 milestone is approved and merged through [PR #128](https://github.com/zurco34/pelican-mc-router/pull/128).
The v1.7.0 milestone is approved and merged through [PR #129](https://github.com/zurco34/pelican-mc-router/pull/129).
The v2.0.0 milestone is complete and [released](https://github.com/zurco34/pelican-mc-router/releases/tag/v2.0.0) under explicit user approval.
[Publication verification](releases/v2.0.0-verification.md) records the exact tested source, immutable image digest and successful workflows. All seven v2.0.0 milestones are complete. See the [next-generation checklist](NEXT-GENERATION.md) for the current release candidate and its review gate.
A checkmark indicates completed implementation and validation. See the
changelog for published releases. Later milestones remain gated.

- [x] [v1.2.0 — Visual overhaul and server inventory](milestones/v1.2.0-interface-overhaul.md)
- [x] [v1.3.0 — Manual server management](milestones/v1.3.0-manual-management.md)
- [x] [v1.4.0 — Intelligent discovery](milestones/v1.4.0-intelligent-discovery.md)
- [x] [v1.5.0 — Monitoring and diagnostics](milestones/v1.5.0-diagnostics.md)
- [x] [v1.6.0 — Complete management interface](milestones/v1.6.0-management-interface.md)
- [x] [v1.7.0 — Production hardening](milestones/v1.7.0-production-hardening.md)
- [x] [v2.0.0 — Feature-complete release](milestones/v2.0.0-release.md)

## Delivery gates

The owner authorized all ten next-generation milestones on a single candidate
branch with review after release-candidate validation. The historical approval
gates below record the v2.0.0 development process. See the current [candidate
checklist](NEXT-GENERATION.md) and [evaluation guide](releases/next-generation-candidate.md).

1. Read AGENTS.md and relevant docs, inspect the implementation and working
   tree, synchronize with GitHub and branch from current main. Protect local work.
2. Confirm baseline tests and the milestone checklist. Implement one milestone
   with automated tests and a security review, including failure and rollback cases.
3. Run the required Go, browser, integration and applicable Compose gates.
   Record failures and rerun after fixes. Update documentation, examples,
   ADRs, OpenAPI, changelog and acceptance evidence.
4. Use Conventional Commits, push the focused branch, open a PR and verify
   Actions. Report changes, links, test results, limitations and deployment steps.
5. Stop for explicit approval. Merge, release publication and starting the
   next milestone each require authorization. Never release a failing candidate.

## Historical roadmap

Released work is documented in the [changelog](../CHANGELOG.md). The completed milestones below are retained for reference.

## v0.3.0: Secure management plane

- [x] Require verified OIDC roles for management endpoints after bootstrap.
- [x] Protect one-time initial setup with a mounted bootstrap-token secret.
- [x] Accept file-backed Pelican credential references for new setup and
  rotation, while allowing a documented legacy upgrade transition.
- [x] Add bounded sensitive-action rate limits and generic audit events.
- [x] Add `govulncheck` to the backend CI gate.

See [ADR-0007](adr/ADR-0007-management-plane-security.md) for the approved
endpoint, trust-boundary, bootstrap, and credential-transition contract.

## v0.4.0: Route policies

- [x] Define the UUID-keyed route-policy, managed-route ownership, and preview
  contract in [ADR-0008](adr/ADR-0008-route-policy-model.md).
- [x] Persist UUID-keyed route policies.
- [x] Validate stable primary names, aliases, exclusions, and collisions before
  a backend mutation.
- [x] Establish a managed-route boundary for mc-router before expanding backend
  mutations; one active writer remains the supported topology.
- [x] Add authenticated route preview and policy-management APIs.

## v0.5.0: Operational history

- [x] Persist bounded, allowlisted reconciliation and action history.
- [x] Expose authenticated recent-event views and dashboard rendering.
- [x] Publish safe Prometheus alert examples.

## v0.6.0: Recovery and lifecycle

- [x] Formalize migration compatibility and integrity validation.
- [x] Add offline SQLite backup, restore, and recovery tools.
- [x] Add fake-control-plane end-to-end and release lifecycle coverage.

## v1.0.0: Stable contract

- [x] Publish an OpenAPI contract and compatibility/deprecation policy.
- [x] Declare supported topology, database guarantees, and security model.
- [x] Complete threat-model, performance, and lifecycle evidence.
