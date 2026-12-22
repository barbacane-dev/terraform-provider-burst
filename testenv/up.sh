#!/usr/bin/env bash
# Starts the acceptance test environment: Postgres and the mock identity
# provider in containers, and Burst on the host from BURST_BIN. Writes
# testenv/.env with BURST_URL and BURST_TOKEN for `make testacc`.
#
#   BURST_BIN=/path/to/burst testenv/up.sh
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
: "${BURST_BIN:?set BURST_BIN to a burst binary}"
compose="${COMPOSE:-docker compose}"
pg_port="${TESTENV_PG_PORT:-55432}"
oidc_port="${TESTENV_OIDC_PORT:-59099}"
burst_port="${TESTENV_BURST_PORT:-53000}"
admin_port="${TESTENV_BURST_ADMIN_PORT:-53001}"
state="$here/.state"
mkdir -p "$state"

export TESTENV_PG_PORT="$pg_port" TESTENV_OIDC_PORT="$oidc_port"
$compose -f "$here/compose.yaml" up -d

# Over TCP, pg_isready succeeds only once the server initdb leaves behind is
# up: the temporary server it runs during initialisation takes no TCP.
for _ in $(seq 1 60); do
  $compose -f "$here/compose.yaml" exec -T postgres pg_isready -q -h 127.0.0.1 -U burst && break
  sleep 1
done

issuer="http://127.0.0.1:${oidc_port}/burst"
for _ in $(seq 1 60); do
  curl -fsS "$issuer/.well-known/openid-configuration" >/dev/null 2>&1 && break
  sleep 1
done

BURST_DATABASE_URL="postgres://burst:burst@127.0.0.1:${pg_port}/burst" \
BURST_SERVER_LISTEN="127.0.0.1:${burst_port}" \
BURST_SERVER_ADMIN_LISTEN="127.0.0.1:${admin_port}" \
BURST_AUTH_MODE=oidc \
BURST_AUTH_OIDC_ISSUER_URL="$issuer" \
BURST_AUTH_OIDC_AUDIENCE=burst \
BURST_AUTH_OIDC_GROUPS_CLAIM=roles \
BURST_STORAGE_BACKEND=local \
BURST_STORAGE_LOCAL_PATH="$state/files" \
RUST_LOG="${RUST_LOG:-info}" \
  nohup "$BURST_BIN" >"$state/burst.log" 2>&1 &
echo $! >"$state/burst.pid"

url="http://127.0.0.1:${burst_port}"
ready() { [ "$(curl -s -o /dev/null -w '%{http_code}' "$url/api/version" || true)" != "000" ]; }
for _ in $(seq 1 60); do
  ready && break
  if ! kill -0 "$(cat "$state/burst.pid")" 2>/dev/null; then
    cat "$state/burst.log"
    echo "Burst exited" >&2
    exit 1
  fi
  sleep 1
done
ready || { cat "$state/burst.log"; echo "Burst did not start" >&2; exit 1; }

token="$(curl -fsS -X POST "$issuer/token" \
  -d grant_type=client_credentials -d client_id=terraform -d client_secret=unused -d scope=openid \
  | sed -n 's/.*"access_token" *: *"\([^"]*\)".*/\1/p')"
test -n "$token" || { echo "no token from the mock identity provider" >&2; exit 1; }

printf 'export BURST_URL=%s\nexport BURST_TOKEN=%s\n' "$url" "$token" >"$here/.env"
echo "Burst $(curl -fsS -H "Authorization: Bearer $token" "$url/api/version") at $url"
