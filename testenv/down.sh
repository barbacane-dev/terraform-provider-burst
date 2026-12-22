#!/usr/bin/env bash
# Stops what testenv/up.sh started and removes its data.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
compose="${COMPOSE:-docker compose}"
if [ -f "$here/.state/burst.pid" ]; then
  kill "$(cat "$here/.state/burst.pid")" 2>/dev/null || true
fi
$compose -f "$here/compose.yaml" down -v
rm -rf "$here/.state" "$here/.env"
