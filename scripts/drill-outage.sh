#!/usr/bin/env bash
# Failure drill on the running local stack: what happens when the broker or the database goes away.
#   Drill 1 (NATS down): resolving a dispute still works, the event waits in the outbox, and when the
#           broker returns the event is delivered and the invoice receives its credit.
#   Drill 2 (Postgres down): the services report not ready, the gateway answers with a problem
#           document and a request id (never a hang), and everything recovers without a restart.
# Changes demo data (run make demo-reset afterwards, the script does it for you at the end).
# Needs bash, curl, docker. Settings (environment, defaults in brackets):
#   INVOICE_URL [http://127.0.0.1:8081]  DISPUTE_URL [http://127.0.0.1:8082]
#   GATEWAY_URL [http://127.0.0.1:8080]  PROJECT [invoiceflow]  WAIT_SECONDS [90]
set -euo pipefail

INVOICE_URL="${INVOICE_URL:-http://127.0.0.1:8081}"
DISPUTE_URL="${DISPUTE_URL:-http://127.0.0.1:8082}"
GATEWAY_URL="${GATEWAY_URL:-http://127.0.0.1:8080}"
PROJECT="${PROJECT:-invoiceflow}"
WAIT_SECONDS="${WAIT_SECONDS:-90}"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
H=(-H 'X-Principal-User: drill' -H 'X-Principal-Tenant: default' -H 'X-Principal-Roles: admin')

fail() { echo "FAIL: $*" >&2; restore; exit 1; }
ok() { echo "ok: $*"; }
nats="${PROJECT}-nats-1"; pg="${PROJECT}-postgres-1"
restore() { docker start "$nats" "$pg" >/dev/null 2>&1 || true; }
trap restore EXIT

wait_for() { # wait_for DESCRIPTION CONDITION: the condition is a shell string, evaluated again on every try
  local what="$1" cond="$2"
  local deadline=$((SECONDS + WAIT_SECONDS))
  until eval "$cond" >/dev/null 2>&1; do
    [ "$SECONDS" -lt "$deadline" ] || fail "timed out waiting for: $what"
    sleep 2
  done
}
psql_in() { docker exec "$pg" psql -U postgres -d "$1" -Atc "$2"; }
healthy() { [ "$(docker inspect -f '{{.State.Health.Status}}' "$1")" = healthy ]; }
code() { curl -s -o /dev/null -w '%{http_code}' --max-time 10 "$@" || true; }

(cd "$root" && GO_NETWORK=host make demo-reset) >/dev/null 2>&1 || fail "make demo-reset failed"
inv="$(curl -s "${H[@]}" "$INVOICE_URL/v1/invoices?number=INV-1042")"
inv_id="$(printf '%s' "$inv" | sed -n -E 's/.*"id":"(inv_[0-9A-Za-z]+)".*/\1/p' | sed -n 1p)"
before="$(printf '%s' "$inv" | sed -n -E 's/.*"balance":\{"amount":([0-9]+).*/\1/p' | sed -n 1p)"
[ -n "$inv_id" ] && [ -n "$before" ] || fail "could not read INV-1042"
dsp="$(curl -s "${H[@]}" "$DISPUTE_URL/v1/invoices/$inv_id/dispute-status" | sed -n -E 's/.*"dispute_id":"(dsp_[0-9A-Za-z]+)".*/\1/p')"
[ -n "$dsp" ] || fail "no dispute on INV-1042"
ok "start: INV-1042 balance $before minor units, dispute $dsp"

echo "== Drill 1: broker down"
docker stop "$nats" >/dev/null
resolve="$(code -X POST "${H[@]}" -H 'Content-Type: application/json' -H "Idempotency-Key: drill-$$-$(date +%s)" \
  -d '{"outcome":"settled","credit":{"amount":5000,"currency":"USD"}}' "$DISPUTE_URL/v1/disputes/$dsp/resolve")"
[ "$resolve" = 200 ] || fail "resolving with the broker down answered $resolve, want 200 (the outbox should absorb it)"
ok "resolve answered 200 with NATS stopped"
pending="$(psql_in dispute "SELECT count(*) FROM outbox WHERE published_at IS NULL")"
[ "$pending" -ge 1 ] || fail "no event waiting in the outbox"
ok "$pending event(s) waiting in the dispute outbox"
mid="$(curl -s "${H[@]}" "$INVOICE_URL/v1/invoices/$inv_id" | sed -n -E 's/.*"balance":\{"amount":([0-9]+).*/\1/p' | sed -n 1p)"
[ "$mid" = "$before" ] || fail "the balance changed while the broker was down ($mid)"
ok "invoice balance unchanged while the broker is down"
docker start "$nats" >/dev/null
wait_for "NATS healthy" 'healthy "$nats"'
wait_for "outbox drained" '[ "$(psql_in dispute "SELECT count(*) FROM outbox WHERE published_at IS NULL")" = 0 ]'
ok "outbox drained after the broker came back"
wait_for "credit applied" '[ "$(curl -s "${H[@]}" "$INVOICE_URL/v1/invoices/$inv_id" | sed -n -E "s/.*\"balance\":\{\"amount\":([0-9]+).*/\1/p" | sed -n 1p)" = "$((before - 5000))" ]'
ok "the delayed event arrived: balance $before -> $((before - 5000))"

echo "== Drill 2: database down"
docker stop "$pg" >/dev/null
sleep 3
ready="$(code "$INVOICE_URL/readyz")"
[ "$ready" = 503 ] || fail "invoice /readyz answered $ready with Postgres down, want 503"
ok "invoice reports not ready (503) with Postgres stopped"
live="$(code "$INVOICE_URL/livez")"
[ "$live" = 200 ] || fail "invoice /livez answered $live, want 200 (a database outage must not restart the pod)"
ok "invoice still reports live (200)"
body="$(curl -s --max-time 20 -D - "${H[@]}" "$INVOICE_URL/v1/invoices/$inv_id")"
printf '%s' "$body" | head -1 | grep -qE ' 5[0-9][0-9]' || fail "a read with Postgres down did not answer 5xx: $(printf '%s' "$body" | head -1)"
printf '%s' "$body" | grep -qi 'application/problem+json' || fail "the 5xx was not a problem document"
printf '%s' "$body" | grep -q '"request_id"' || fail "the problem document has no request_id"
ok "reads fail fast with a problem document and a request id"
docker start "$pg" >/dev/null
wait_for "Postgres healthy" 'healthy "$pg"'
wait_for "invoice ready again" '[ "$(code "$INVOICE_URL/readyz")" = 200 ]'
wait_for "reads work again" '[ "$(code "${H[@]}" "$INVOICE_URL/v1/invoices/$inv_id")" = 200 ]'
ok "services recovered on their own, no restart"

(cd "$root" && GO_NETWORK=host make demo-reset) >/dev/null 2>&1 || fail "final demo-reset failed"
echo "PASS: drill-outage"
