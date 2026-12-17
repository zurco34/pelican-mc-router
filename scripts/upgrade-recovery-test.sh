#!/usr/bin/env bash
# Disposable old-binary -> candidate -> restored-old-binary verification.
set -Eeuo pipefail
root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
engine="${PMR_TEST_ENGINE:?set PMR_TEST_ENGINE=docker or podman}"
[[ "$engine" = docker || "$engine" = podman ]]
legacy="${1:-v1.1.0}"
case "$legacy" in
  v1.1.0) legacy_migrations=7 ;;
  v2.0.0) legacy_migrations=11 ;;
  v2.1.0) legacy_migrations=18 ;;
  *) printf 'Unsupported upgrade fixture %s\n' "$legacy" >&2; exit 2 ;;
esac
work="$(mktemp -d /tmp/pmr-upgrade.XXXXXX)"
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$work/legacy"
# Resolve the actual historical source; shallow CI checkouts must fetch tags.
git -C "$root" archive "$legacy" backend | tar -x -C "$work/legacy"
(
  cd "$work/legacy/backend"
  CGO_ENABLED=0 go build -trimpath -o "$work/old-server" ./cmd/server
)
(
  cd "$root/backend"
  CGO_ENABLED=0 go build -trimpath -o "$work/server" ./cmd/server
  CGO_ENABLED=0 go build -trimpath -o "$work/recovery" ./cmd/sqlite-recovery
)
python3 "$root/scripts/testing/upgrade_recovery.py" "$engine" "$work" "$legacy" "$legacy_migrations"
