#!/usr/bin/env bash
# Poison-message drill on the running local stack: a consumer must not be blocked by a bad event.
# It publishes two bad dispute.resolved messages (not JSON; a valid envelope whose payload breaks
# the schema), checks both land in the DLQ stream, and then resolves a real dispute to prove the
# invoice service still consumes good events afterwards. Resets demo data at the start and end.
# Needs bash, curl, docker. Settings (defaults in brackets): NATS_HOST_URL [nats://127.0.0.1:54222]
#   DISPUTE_URL [http://127.0.0.1:8082]  INVOICE_URL [http://127.0.0.1:8081]  WAIT_SECONDS [90]
set -euo pipefail

NATS_HOST_URL="${NATS_HOST_URL:-nats://127.0.0.1:54222}"
DISPUTE_URL="${DISPUTE_URL:-http://127.0.0.1:8082}"
INVOICE_URL="${INVOICE_URL:-http://127.0.0.1:8081}"
WAIT_SECONDS="${WAIT_SECONDS:-90}"
NATS_BOX="${NATS_BOX_IMAGE:-natsio/nats-box:latest}"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
H=(-H 'X-Principal-User: drill' -H 'X-Principal-Tenant: default' -H 'X-Principal-Roles: admin')

fail() { echo "FAIL: $*" >&2; exit 1; }
ok() { echo "ok: $*"; }
nats() { docker run --rm -i --network host "$NATS_BOX" nats -s "$NATS_HOST_URL" "$@"; }
dlq_count() { nats stream info DLQ 2>&1 | sed -n -E 's/^ *Messages: *([0-9,]+).*/\1/p' | tr -d ',' | head -1; }
# wait_for DESCRIPTION CONDITION: the condition is a shell string, evaluated again on every try.
wait_for() { local what="$1" cond="$2"; local d=$((SECONDS + WAIT_SECONDS)); until eval "$cond" >/dev/null 2>&1; do [ "$SECONDS" -lt "$d" ] || fail "timed out waiting for: $what"; sleep 2; done; }
balance() { curl -s "${H[@]}" "$INVOICE_URL/v1/invoices/$1" | sed -n -E 's/.*"balance":\{"amount":([0-9]+).*/\1/p' | sed -n 1p; }

(cd "$root" && GO_NETWORK=host make demo-reset) >/dev/null 2>&1 || fail "make demo-reset failed"
inv_id="$(curl -s "${H[@]}" "$INVOICE_URL/v1/invoices?number=INV-1042" | sed -n -E 's/.*"id":"(inv_[0-9A-Za-z]+)".*/\1/p' | sed -n 1p)"
dsp="$(curl -s "${H[@]}" "$DISPUTE_URL/v1/invoices/$inv_id/dispute-status" | sed -n -E 's/.*"dispute_id":"(dsp_[0-9A-Za-z]+)".*/\1/p')"
[ -n "$inv_id" ] && [ -n "$dsp" ] || fail "could not find INV-1042 and its dispute"
before="$(balance "$inv_id")"
dlq0="$(dlq_count)"
ok "start: DLQ holds $dlq0 message(s); INV-1042 balance $before"

stamp="$$-$(date +%s)"
printf '%s' 'this is not json {' | nats pub dispute.resolved --header "Nats-Msg-Id:poison-json-$stamp" >/dev/null
now="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
printf '{"id":"poison-schema-%s","source":"drill","specversion":"1.0","type":"dispute.resolved","subject":"dispute.resolved","time":"%s","datacontenttype":"application/json","data":{"dispute_id":"%s","invoice_id":"%s","outcome":"settled"}}' \
  "$stamp" "$now" "$dsp" "$inv_id" | nats pub dispute.resolved --header "Nats-Msg-Id:poison-schema-$stamp" >/dev/null
ok "published 2 poisoned dispute.resolved messages (not JSON; settled without a credit)"

wait_for "both poison messages in the DLQ" '[ "$(dlq_count)" -ge "$((dlq0 + 2))" ]'
ok "DLQ grew from $dlq0 to $(dlq_count)"
[ "$(balance "$inv_id")" = "$before" ] || fail "a poison message changed the invoice balance"
ok "the invoice balance is untouched by the bad events"

code="$(curl -s -o /dev/null -w '%{http_code}' -X POST "${H[@]}" -H 'Content-Type: application/json' -H "Idempotency-Key: drill-poison-$stamp" \
  -d '{"outcome":"settled","credit":{"amount":2500,"currency":"USD"}}' "$DISPUTE_URL/v1/disputes/$dsp/resolve")"
[ "$code" = 200 ] || fail "resolving the real dispute answered $code"
wait_for "the good event to credit the invoice" '[ "$(balance "$inv_id")" = "$((before - 2500))" ]'
ok "a good event after the poison was consumed: balance $before -> $((before - 2500))"

(cd "$root" && GO_NETWORK=host make demo-reset) >/dev/null 2>&1 || fail "final demo-reset failed"
echo "PASS: drill-poison"
