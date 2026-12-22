#!/usr/bin/env bash
# Runs every integration-tagged test package against the running Compose stack (make up first).
# Each package gets its own scratch database, because every service's migrations share one
# schema_migrations table: migrating two services into one database would skip the second.
# The scenario tests under tests/scenarios are separate (make test-baseline, make test-feature).
set -euo pipefail
cd "$(dirname "$0")/.."

ENV_FILE=deploy/compose/.env
[ -f "$ENV_FILE" ] || ENV_FILE=deploy/compose/env.example
set -a; . "$ENV_FILE"; set +a

PG_CONTAINER="${PG_CONTAINER:-invoiceflow-postgres-1}"
PG_PORT="${INVOICEFLOW_PG_PORT:-55433}"
export NATS_URL="${NATS_URL:-nats://127.0.0.1:${INVOICEFLOW_NATS_PORT:-54222}}"
# Use a local Go when there is one (CI), else the container script (this project has no local Go).
if [ -z "${GO_CMD:-}" ]; then
  if command -v go >/dev/null 2>&1; then GO_CMD="go"; else GO_CMD="scripts/go-container.sh go"; fi
fi

psql_admin() { docker exec "$PG_CONTAINER" psql -U postgres -q -v ON_ERROR_STOP=1 "$@" 2>&1 | grep -v '^NOTICE' || true; }

mapfile -t PKGS < <(grep -rl --include='*_test.go' '^//go:build integration' pkg services \
  | xargs -n1 dirname | sort -u)
[ "${#PKGS[@]}" -gt 0 ] || { echo "no integration packages found"; exit 1; }

failed=0
for dir in "${PKGS[@]}"; do
  db="it_$(echo "$dir" | tr '/.-' '___' | tail -c 55)"
  psql_admin -c "DROP DATABASE IF EXISTS $db" -c "CREATE DATABASE $db"
  export DATABASE_URL="postgres://postgres:${POSTGRES_ADMIN_PASSWORD}@127.0.0.1:${PG_PORT}/${db}?sslmode=disable"
  echo "==> $dir"
  if ! GO_NETWORK=host $GO_CMD test -count=1 -tags integration "./$dir/"; then failed=1; fi
  psql_admin -c "DROP DATABASE IF EXISTS $db"
done
exit "$failed"
