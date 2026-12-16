#!/usr/bin/env python3
"""Boot the real production image with ephemeral state and fail-closed auth."""
import argparse
import json
import socket
import subprocess
import time
import urllib.error
import urllib.request


def smoke(engine, image, version, revision, platform, measure=False):
    def run(*args, check=True):
        result = subprocess.run([engine, *args], capture_output=True, text=True, timeout=90)
        if check and result.returncode:
            raise RuntimeError("container engine failed: " + result.stderr)
        return result
    # Locally built PR images already exist. Digest references are always
    # pulled, ensuring post-publication verification reads registry content.
    if "@sha256:" in image:
        run("pull", "--platform", platform, image)
    info = json.loads(run("image", "inspect", image).stdout)[0]
    assert info["Architecture"] == platform.split("/")[1], "image architecture mismatch"
    assert info["Config"]["User"] == "10001:10001", "production user changed"
    labels = info["Config"]["Labels"]
    assert labels["org.opencontainers.image.version"] == version, "image version mismatch"
    assert labels["org.opencontainers.image.revision"] == revision, "image revision mismatch"
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        port = listener.getsockname()[1]
    args = ["run", "--detach", "--platform", platform, "--network=host", "--read-only",
            "--cap-drop=ALL", "--security-opt=no-new-privileges", "--tmpfs=/tmp:rw,nosuid,nodev,noexec,size=16m",
            "--tmpfs=/app/data:rw,mode=1777,size=32m",
            "--tmpfs=/run/secrets/pelican-mc-router:ro,mode=755,size=1m",
            "--env=PELICAN_MC_ROUTER_SERVER_HOST=127.0.0.1",
            f"--env=PELICAN_MC_ROUTER_SERVER_PORT={port}", image]
    container = run(*args).stdout.strip()
    def request(path):
        try:
            response = urllib.request.urlopen(f"http://127.0.0.1:{port}{path}", timeout=2)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            return response.code, response.headers, response.read()
    try:
        deadline = time.monotonic() + 60
        while True:
            try:
                status, _, body = request("/health")
                assert status == 200 and body.strip() == b"OK"
                break
            except (OSError, urllib.error.URLError):
                if time.monotonic() >= deadline:
                    raise RuntimeError("production image failed to become live") from None
                time.sleep(0.2)
        assert request("/ready")[0] == 503, "unconfigured image claimed readiness"
        status, headers, body = request("/setup")
        assert status == 200 and b"<form" in body
        assert headers.get("Cache-Control") == "no-store"
        assert headers.get("Content-Security-Policy")
        assert request("/api/v1/inventory")[0] == 503, "management auth did not fail closed"
        assert request("/status")[0] == 404, "public status was exposed without explicit publication"
        state = json.loads(run("inspect", container).stdout)[0]
        assert state["HostConfig"]["ReadonlyRootfs"]
        # Podman expands ALL into individual capability names. Verify actual
        # kernel state, including the bounding set, on both engines.
        status = dict(line.split(":", 1) for line in run("exec", container, "cat", "/proc/self/status").stdout.splitlines() if ":" in line)
        assert all(int(status[key].strip(), 16) == 0 for key in ("CapEff", "CapPrm", "CapBnd"))
        assert status["NoNewPrivs"].strip() == "1"
        assert run("exec", container, "id", "-u").stdout.strip() == "10001"
        print(f"{platform}: image identity, non-root boot, liveness, unconfigured readiness, setup security and private management passed")
        if measure:
            process = dict(line.split(":", 1) for line in run("exec", container, "cat", "/proc/1/status").stdout.splitlines() if ":" in line)
            print(f"{platform}: image {info['Size']} bytes, fresh idle process RSS {process['VmRSS'].strip()}, peak RSS {process['VmHWM'].strip()}")
    finally:
        run("rm", "--force", container, check=False)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--engine", choices=("docker", "podman"), default="docker")
    parser.add_argument("--image", required=True)
    parser.add_argument("--version", required=True)
    parser.add_argument("--revision", required=True)
    parser.add_argument("--platform", required=True, choices=("linux/amd64", "linux/arm64"))
    parser.add_argument("--measure", action="store_true")
    args = parser.parse_args()
    smoke(args.engine, args.image, args.version, args.revision, args.platform, args.measure)
