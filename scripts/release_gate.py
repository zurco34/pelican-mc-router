#!/usr/bin/env python3
"""Fail-closed release authorization and CI gate. Never prints API payloads."""
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import urllib.error
import urllib.request

REQUEST = ".github/release-request.json"
REQUIRED = ("backend.yml", "container.yml")


def fingerprint(revision="HEAD"):
    tree = subprocess.check_output(["git", "ls-tree", "-r", "--full-tree", revision])
    return hashlib.sha256(b"".join(line for line in tree.splitlines(keepends=True)
                                  if line.split(b"\t", 1)[-1].rstrip(b"\n") != REQUEST.encode())).hexdigest()


def approved(request, actual_fingerprint):
    return (set(request) == {"version", "source_fingerprint"}
            and isinstance(request["version"], str)
            and re.fullmatch(r"[1-9][0-9]*\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)", request["version"]) is not None
            and request["source_fingerprint"] == actual_fingerprint)


def successful(runs, sha):
    # The latest attempt for this exact main push must succeed. An older green
    # result must never mask a pending, failed or cancelled retry.
    matching = [r for r in runs if r.get("head_sha") == sha
                and r.get("head_branch") == "main" and r.get("event") == "push"]
    if not matching:
        return False
    latest = max(matching, key=lambda r: (r["id"], r.get("run_attempt", 1)))
    return latest.get("status") == "completed" and latest.get("conclusion") == "success"


def api(path, missing=False):
    repo = os.environ["GITHUB_REPOSITORY"]
    if not re.fullmatch(r"[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+", repo):
        raise RuntimeError("invalid repository")
    req = urllib.request.Request("https://api.github.com/repos/" + repo + "/" + path,
                                 headers={"Authorization": "Bearer " + os.environ["GH_TOKEN"],
                                          "Accept": "application/vnd.github+json"})
    try:
        with urllib.request.urlopen(req, timeout=30) as response:
            return json.load(response)
    except urllib.error.HTTPError as error:
        if missing and error.code == 404:
            return None
        raise RuntimeError("release API verification failed") from None
    except (OSError, ValueError):
        raise RuntimeError("release API verification failed") from None


def gate(sha, request, actual_fingerprint, read=api):
    if not re.fullmatch(r"[0-9a-f]{40}", sha) or not approved(request, actual_fingerprint):
        return False
    if read("git/ref/heads/main")["object"]["sha"] != sha:
        return False
    for workflow in REQUIRED:
        runs = read(f"actions/workflows/{workflow}/runs?head_sha={sha}&event=push&branch=main")["workflow_runs"]
        if not successful(runs, sha):
            return False
    tag = "v" + request["version"]
    ref = read("git/ref/tags/" + tag, missing=True)
    if ref:
        obj = ref["object"]
        if obj["type"] == "tag":
            obj = read("git/tags/" + obj["sha"])["object"]
        if obj["type"] != "commit" or obj["sha"] != sha:
            raise RuntimeError("release tag already points to another revision")
        if read("releases/tags/" + tag, missing=True):
            return False
    return True


def main():
    sha = os.environ["RELEASE_SHA"]
    request = json.loads(Path(REQUEST).read_text())
    eligible = gate(sha, request, fingerprint())
    if os.environ.get("GITHUB_EVENT_NAME") == "push" and os.environ.get("GITHUB_REF_NAME") != "v" + request["version"]:
        eligible = False
    values = {"eligible": str(eligible).lower()}
    if eligible:
        values.update(version=request["version"], sha=sha)
    with open(os.environ["GITHUB_OUTPUT"], "a") as output:
        for key, value in values.items():
            output.write(f"{key}={value}\n")
    print("Release authorization and CI gate: " + ("eligible" if eligible else "not eligible"))


if __name__ == "__main__":
    try:
        main()
    except Exception:
        raise SystemExit("Release gate failed closed; inspect non-sensitive CI state.") from None
