#!/usr/bin/env python3
"""Verify immutable artifacts, then create the authorized tag and release."""
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

import release_gate as gate


def run(args, **kwargs):
    return subprocess.run(args, capture_output=True, text=True, check=True, timeout=180, **kwargs)


def identity():
    request = json.loads(Path(gate.REQUEST).read_text())
    sha = os.environ["RELEASE_SHA"]
    if not gate.gate(sha, request, gate.fingerprint()):
        raise RuntimeError("release source or CI no longer eligible")
    image = "ghcr.io/" + os.environ["GITHUB_REPOSITORY"].lower()
    return request["version"], sha, image


def inspect(image):
    result = subprocess.run(["docker", "buildx", "imagetools", "inspect", image], capture_output=True, text=True, timeout=60)
    if result.returncode:
        error = result.stderr.lower()
        if ("not found" in error or "manifest unknown" in error) and not any(word in error for word in ("unauthorized", "denied", "forbidden")):
            return None
        raise RuntimeError("registry lookup failed; refusing to assume absence")
    digest = re.search(r"^Digest:\s+(sha256:[0-9a-f]{64})\s*$", result.stdout, re.MULTILINE)
    if not digest:
        raise RuntimeError("registry did not return a manifest digest")
    return digest[1]


def verify(image, digest, version, sha):
    reference = image + "@" + digest
    manifest = json.loads(run(["docker", "buildx", "imagetools", "inspect", reference, "--raw"]).stdout)
    platforms = {(item.get("platform", {}).get("os"), item.get("platform", {}).get("architecture")) for item in manifest.get("manifests", [])}
    if not {("linux", "amd64"), ("linux", "arm64")} <= platforms:
        raise RuntimeError("required release platforms missing")
    for platform in ("linux/amd64", "linux/arm64"):
        # Use the platform child digest to avoid a daemon choosing a cached
        # native platform when both architectures share an index reference.
        architecture = platform.split("/")[1]
        child = next(item["digest"] for item in manifest["manifests"]
                     if item.get("platform", {}).get("os") == "linux"
                     and item.get("platform", {}).get("architecture") == architecture)
        if not re.fullmatch(r"sha256:[0-9a-f]{64}", child):
            raise RuntimeError("invalid platform child digest")
        subprocess.run([sys.executable, "scripts/image-smoke-test.py", "--image", image + "@" + child,
                        "--version", version, "--revision", sha, "--platform", platform], check=True, timeout=180)


def write_api(path, payload):
    return json.loads(run(["gh", "api", "--method", "POST", "repos/" + os.environ["GITHUB_REPOSITORY"] + "/" + path, "--input", "-"], input=json.dumps(payload)).stdout)


def prepare():
    version, sha, image = identity()
    digest = inspect(image + ":" + version)
    if digest:
        # A retry can reuse exact verified artifacts; never overwrite a version.
        verify(image, digest, version, sha)
    with open(os.environ["GITHUB_OUTPUT"], "a") as output:
        output.write("needs_build=" + str(digest is None).lower() + "\n")
        output.write("digest=" + (digest or "") + "\n")


def finish():
    version, sha, image = identity()
    digest = os.environ["RELEASE_DIGEST"]
    if not re.fullmatch(r"sha256:[0-9a-f]{64}", digest) or inspect(image + ":" + version) != digest:
        raise RuntimeError("versioned image digest mismatch")
    verify(image, digest, version, sha)
    # Recheck after the potentially lengthy build and runtime tests.
    identity()
    tag = "v" + version
    if not gate.api("git/ref/tags/" + tag, missing=True):
        obj = write_api("git/tags", {"tag": tag, "message": "Pelican MC Router " + tag,
                                     "object": sha, "type": "commit"})
        write_api("git/refs", {"ref": "refs/tags/" + tag, "sha": obj["sha"]})
    identity()  # Existing tag must dereference to this exact source commit.
    # Preserve the existing moving-alias contract only after exact artifacts
    # verify. Exact version tags remain immutable; production should pin them.
    major, minor, _ = version.split(".")
    aliases = (major + "." + minor, major, "latest")
    run(["docker", "buildx", "imagetools", "create", *[value for alias in aliases for value in ("--tag", image + ":" + alias)], image + "@" + digest])
    if any(inspect(image + ":" + alias) != digest for alias in aliases):
        raise RuntimeError("published alias digest mismatch")
    with tempfile.TemporaryDirectory() as directory:
        manifest = Path(directory) / "release-manifest.json"
        manifest.write_text(json.dumps({"version": version, "revision": sha, "image": image,
                                        "digest": digest, "platforms": ["linux/amd64", "linux/arm64"],
                                        "source_fingerprint": gate.fingerprint(), "aliases": list(aliases)}, indent=2) + "\n")
        notes = Path(directory) / "notes.md"
        notes.write_text(Path("docs/releases/" + tag + ".md").read_text() +
                         f"\nVerified revision: `{sha}`\n\nContainer digest: `{image}@{digest}`\n")
        run(["gh", "release", "create", tag, str(manifest), "--verify-tag", "--title", "Pelican MC Router " + tag,
             "--notes-file", str(notes), "--latest", "--repo", os.environ["GITHUB_REPOSITORY"]])
    release = gate.api("releases/tags/" + tag)
    if release.get("tag_name") != tag or not release.get("published_at") or release.get("draft") or release.get("prerelease"):
        raise RuntimeError("release publication verification failed")
    print("Verified versioned image, annotated tag and GitHub release for " + tag + " at " + sha)
    with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as output:
        output.write(f"## Verified release {tag}\n\nRevision: `{sha}`\n\nImage: `{image}@{digest}`\n\nBoth platforms passed production runtime smoke checks.\n")


if __name__ == "__main__":
    try:
        {"prepare": prepare, "finish": finish}[sys.argv[1]]()
    except Exception:
        raise SystemExit("Release publication stopped safely; no existing version is overwritten. Inspect CI checks and artifact state before retrying.") from None
