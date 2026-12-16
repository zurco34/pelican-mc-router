# Releasing

Release approval is explicit and source-bound. The v2.0.0 release was authorized
by the user after approving v1.7.0, including implementation, testing, publication
and tagging. This does not authorize unrelated future releases.

## Preparation and gates

1. Complete the milestone checklist, docs, notes under `docs/releases/vVERSION.md`,
   version pins, API spec and real screenshots. Run Go/race/vulnerability/browser,
   real-engine, upgrade/recovery and Compose gates.
2. Review source and release workflow changes. Production images for both
   linux/amd64 and linux/arm64 must build and pass hardened runtime smoke checks.
3. Stage the complete reviewed tree. Bind `.github/release-request.json` to its
   fingerprint using `scripts/release_gate.py`'s `fingerprint()` function against
   `git write-tree`. Only that request file is excluded from its own hash.
   Every other file's content, executable mode and path participates.
4. Commit, publish and open a focused PR. Verify all final-head Actions before
   merging. Merge/release must already have explicit authorization. Keep main stable.

The request has exactly `version` (for example `2.0.0`) and
`source_fingerprint` (SHA256 of the Git tree listing excluding only itself).
A source, documentation or workflow change invalidates approval until the
reviewed fingerprint is deliberately refreshed. A release is not triggered by
merely changing an image pin or version label.

## Promotion

`Promote approved release` runs after Backend CI or Container CI finishes for a
**main push from this repository**, or can be manually dispatched on main. It
checks the exact current main SHA, request fingerprint, semver and the latest
successful main-push runs of both workflows. Pending/failed/cancelled retries,
other branches, PR events, changed main and API failures never authorize release.
It does not consume untrusted PR artifacts or caches as executable release code.
Write permissions exist only on the gated publication job.

Promotion boots the production build on both platforms before pushing, publishes
the exact version tag to GHCR with SBOM and attestation, pulls the resulting
immutable manifest digest, verifies both platforms/revision/version/hardening,
and boots those registry artifacts again. Only then does it create an annotated
Git tag and GitHub release with complete notes and `release-manifest.json`.
Exact version tags are never overwritten. After artifact verification, moving
major/minor/latest aliases are updated and verified against the same digest,
preserving existing release behavior. Production examples retain exact pins. Existing tag-triggered publication delegates
to the same gate rather than bypassing it.

GitHub's repository token does not recursively trigger tag-push workflows, so
promotion completes image, tag and release publication in the same workflow.
See [GitHub's token trigger behavior](https://docs.github.com/en/actions/how-tos/write-workflows/choose-when-workflows-run/trigger-a-workflow).
No PAT, extra deployment service or workstation token is required.

## Recovery and verification

A failed lookup is not proof an image is absent. Registry authentication/network
errors fail closed. An existing exact version is reusable only after its digest,
revision, version and both runtime platforms verify. An existing Git tag must
resolve to the same source. An already published release makes promotion a no-op.
Concurrent promotions are serialized. Recheck source and CI after long builds.

If the tag exists but release creation failed, rerun promotion on the same main
source: it can finish without moving the tag. If main moved, retain the original
artifacts and investigate rather than retagging another source as the same version.
Use a new explicit request/version for changed source. Never delete a published
version to force a green rerun.

After success independently verify the public tag/release, fetch the annotated
tag, compare its peeled commit with tested main, inspect GHCR's manifest and
compare digest/platforms/OCI labels with the attached manifest. Run the published
image smoke and representative disposable lifecycle. Record final workflow,
commit, image digest and release links in the handoff. The persistent milestone
file records preparation gates; live final publication evidence is the workflow
and release manifest, avoiding a post-release source change to record its own SHA.
