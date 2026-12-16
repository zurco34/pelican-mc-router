#!/usr/bin/env python3
"""Prepare a private, fresh Pelican MC Router Compose deployment."""

import argparse
import base64
import ipaddress
import os
from pathlib import Path
import re
import secrets
import shlex
import shutil
import sys
from urllib.parse import urlsplit


ROOT = Path(__file__).resolve().parents[1]
PREFIX = "PELICAN_MC_ROUTER_"
HOST_LABEL = re.compile(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?")
IDENTIFIER = re.compile(r"[A-Za-z0-9._~:/@+-]+")
IMAGE = re.compile(r"[a-z0-9._:/-]+(?::[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}|@sha256:[0-9a-f]{64})")


def hostname(value):
    return len(value) <= 253 and all(HOST_LABEL.fullmatch(label) for label in value.split("."))


def issuer(value):
    url = urlsplit(value)
    if (not IDENTIFIER.fullmatch(value) or url.scheme != "https" or not url.hostname
            or not hostname(url.hostname.lower()) or url.username is not None
            or url.password is not None or url.query or url.fragment or url.port == 0):
        raise ValueError("Enter the HTTPS issuer URL published by your identity provider.")
    return value


def identifier(value):
    if not IDENTIFIER.fullmatch(value):
        raise ValueError("Use a non-empty identifier without spaces or shell metacharacters.")
    return value


def image_reference(value):
    if not IMAGE.fullmatch(value) or value.rsplit(":", 1)[-1].lower() in {"latest", "stable"}:
        raise ValueError("Enter an explicitly versioned image, a digest or a local candidate tag.")
    return value


def network_list(value):
    prefixes = [ipaddress.ip_network(item.strip(), strict=True) for item in value.split(",")]
    for prefix in prefixes:
        address = prefix.network_address
        if prefix.prefixlen == 0 or address.is_loopback or address.is_link_local or address.is_multicast or address.is_unspecified:
            raise ValueError("Use narrow, routable CIDRs. Panel policy rejects loopback, link-local and metadata addresses.")
    return ",".join(map(str, prefixes))


def suffix_list(value):
    values = [item.strip().lower().strip(".") for item in value.split(",")] if value else []
    if any("." not in item or not hostname(item) for item in values):
        raise ValueError("Enter comma-separated fully qualified DNS suffixes.")
    return ",".join(values)


def ask(label, validate, default=None):
    suffix = f" [{default}]" if default else ""
    while True:
        value = input(f"{label}{suffix}: ").strip()
        try:
            return validate(value if value or default is None else default)
        except ValueError as error:
            print(error, file=sys.stderr)


def prepare(directory, options):
    # Reserve a new path atomically. Exclusive creates and private permissions
    # protect credentials without touching an existing deployment.
    directory.mkdir(mode=0o700)
    try:
        for name, filename, data in (
            ("secrets", "bootstrap-token", secrets.token_urlsafe(48)),
            ("credential-keys", "keyring", base64.b64encode(secrets.token_bytes(32)).decode("ascii")),
        ):
            folder = directory / name
            folder.mkdir(mode=0o700)
            with open(folder / filename, "x", opener=private_file) as output:
                output.write(data + "\n")
        for name in ("docker-compose.yml", "docker-compose.credentials.yml"):
            shutil.copyfile(ROOT / name, directory / name)
        with (directory / ".gitignore").open("x") as output:
            output.write("/.env\n/secrets/\n/credential-keys/\n")
        with open(directory / ".env", "x", opener=private_file) as output:
            output.write("# Generated for a new single-host deployment. Keep management on loopback.\n")
            output.write(f"COMPOSE_PROJECT_NAME=pelican-mc-router-{secrets.token_hex(4)}\n")
            for key, value in options.items():
                output.write(f"{PREFIX}{key}={value}\n")
    except BaseException:
        shutil.rmtree(directory)
        raise


def private_file(path, flags):
    return os.open(path, flags, 0o600)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path, help="new directory for the generated deployment")
    parser.add_argument("--engine", choices=("docker", "podman"), default="docker", help="Podman instructions assume rootless operation")
    args = parser.parse_args()
    if args.directory.exists() or args.directory.is_symlink() or not args.directory.parent.is_dir():
        parser.error("choose a new directory with an existing parent")
    print("Enter the deployment identifiers and narrow panel network policy. The helper generates only local credentials.")
    options = {
        "IMAGE": ask("Image with an exact tag or digest", image_reference),
        "BIND_ADDRESS": "127.0.0.1",
        "DASHBOARD_AUTH_ENABLED": "true",
        "DASHBOARD_AUTH_ISSUER_URL": ask("OIDC HTTPS issuer", issuer),
        "DASHBOARD_AUTH_AUDIENCE": ask("OIDC audience", identifier),
        "DASHBOARD_AUTH_ROLE_CLAIM": ask("OIDC role claim", identifier, "roles"),
        "DASHBOARD_AUTH_REQUIRED_ROLE": ask("Viewer role", identifier, "viewer"),
    }

    def operator_role(value):
        if value == options["DASHBOARD_AUTH_REQUIRED_ROLE"]:
            raise ValueError("Choose a distinct role for operators.")
        return identifier(value)

    options.update({
        "DASHBOARD_AUTH_OPERATOR_ROLE": ask("Operator role", operator_role, "operator"),
        "MANAGEMENT_PANEL_CIDRS": ask("Allowed Pelican panel IP CIDRs", network_list),
        "MANAGEMENT_PANEL_DNS_SUFFIXES": ask("Allowed Pelican DNS suffixes, blank for IP-only", suffix_list),
    })
    try:
        prepare(args.directory, options)
    except (OSError, KeyboardInterrupt) as error:
        parser.exit(1, f"Could not prepare the new deployment: {error}\n")
    owner = "sudo chown" if args.engine == "docker" else "podman unshare chown"
    print(f"\ncd {shlex.quote(str(args.directory))}")
    print(f"{owner} -R 10001:10001 secrets credential-keys")
    compose = f"{args.engine} compose -f docker-compose.yml -f docker-compose.credentials.yml"
    print(f"{compose} config --quiet")
    print(f"{compose} up -d")
    print("Configure the external OIDC provider and the HTTPS authentication proxy before activation.")
    print("Read the owner-only bootstrap-token file privately and open /setup over HTTPS or local loopback.")


if __name__ == "__main__":
    try:
        main()
    except (EOFError, KeyboardInterrupt):
        sys.exit("Installation preparation canceled.")
