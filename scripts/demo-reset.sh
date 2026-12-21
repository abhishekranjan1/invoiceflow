#!/usr/bin/env bash
# Puts the demo data back to the starting point: empties every service table, reseeds Atlas
# Supply with two overdue invoices (INV-1041, INV-1042) and the open dispute on INV-1042, and
# says how many of each exist. Needs the stack up (make up). Nothing is hard-coded about the
# stack beyond the Compose project and the four database names, which match deploy/compose.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

compose_dir=deploy/compose
env_file="$compose_dir/.env"
[ -f "$env_file" ] || env_file="$compose_dir/env.example"

compose=(docker compose --project-name invoiceflow --env-file "$env_file")
for f in "$compose_dir"/docker-compose*.yml; do compose+=(-f "$f"); done

# The postgres image trusts the local socket inside the container, so the admin user needs no
# password here; POSTGRES_ADMIN_PASSWORD is only for connections from outside the container.
psql_in() { # psql_in <database> [psql args...], SQL on stdin
  local db=$1; shift
  "${compose[@]}" exec -T postgres psql -U postgres -d "$db" -v ON_ERROR_STOP=1 -q "$@"
}

for db in invoice dispute collections notification; do
  echo "demo-reset: emptying database $db"
  psql_in "$db" -f - < scripts/reset/reset.sql
done

echo "demo-reset: reseeding"
# The Go container must reach the published service ports on this machine.
GO_NETWORK=host make seed

overdue=$(psql_in invoice -At -c "SELECT count(*) FROM invoices WHERE status IN ('open','partially_paid') AND due_date < current_date")
disputes=$(psql_in dispute -At -c "SELECT count(*) FROM disputes WHERE state <> 'resolved'")
echo "demo-reset: done. overdue invoices: $overdue, open disputes: $disputes"
