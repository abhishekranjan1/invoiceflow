#!/usr/bin/env bash
# Demo check for epic E2 (disputes): resolve a dispute on INV-1042 and see both events on the
# DISPUTE stream. Needs bash, curl, grep, sed and docker (for the NATS client image).
#
# Settings (environment, defaults in brackets):
#   INVOICE_URL      invoice API base URL            [http://127.0.0.1:8081]
#   DISPUTE_URL      dispute API base URL            [http://127.0.0.1:8082]
#   PRINCIPAL_USER   X-Principal-User header         [demo-admin]
#   PRINCIPAL_TENANT X-Principal-Tenant header       [default]
#   PRINCIPAL_ROLES  X-Principal-Roles header        [admin]
#   COMPOSE_NETWORK  Docker network of the stack     [invoiceflow_default]
#   NATS_URL         broker URL inside that network  [nats://nats:4222]
#   NATS_BOX_IMAGE   NATS client image               [natsio/nats-box]
set -euo pipefail

INVOICE_URL="${INVOICE_URL:-http://127.0.0.1:8081}"
DISPUTE_URL="${DISPUTE_URL:-http://127.0.0.1:8082}"
PRINCIPAL_USER="${PRINCIPAL_USER:-demo-admin}"
PRINCIPAL_TENANT="${PRINCIPAL_TENANT:-default}"
PRINCIPAL_ROLES="${PRINCIPAL_ROLES:-admin}"
COMPOSE_NETWORK="${COMPOSE_NETWORK:-invoiceflow_default}"
NATS_URL="${NATS_URL:-nats://nats:4222}"
NATS_BOX_IMAGE="${NATS_BOX_IMAGE:-natsio/nats-box}"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
ok() { echo "ok: $*"; }

# call METHOD URL [curl args...] sets HTTP_CODE and BODY.
call() {
  local method="$1" url="$2"; shift 2
  HTTP_CODE="$(curl -sS -X "$method" -o "$tmp/b" -w '%{http_code}' \
    -H "X-Principal-User: $PRINCIPAL_USER" -H "X-Principal-Tenant: $PRINCIPAL_TENANT" \
    -H "X-Principal-Roles: $PRINCIPAL_ROLES" "$@" "$url")" || fail "$method $url did not answer"
  BODY="$(cat "$tmp/b")"
}

# first_value NAME reads the first "NAME":"value" of BODY.
first_value() { printf '%s' "$BODY" | sed -n -E "s/.*\"$1\":\"([^\"]*)\".*/\1/p" | head -n 1; }

# Step 1: look up the invoice.
call GET "$INVOICE_URL/v1/invoices?number=INV-1042"
[ "$HTTP_CODE" = 200 ] || fail "invoice lookup answered $HTTP_CODE, want 200"
printf '%s' "$BODY" | grep -q '"number":"INV-1042"' || fail "invoice INV-1042 not found"
invoice_id="$(first_value id)"
[ -n "$invoice_id" ] || fail "invoice INV-1042 has no id"
currency="$(printf '%s' "$BODY" | sed -n -E 's/.*"balance":\{"amount":([0-9]+),"currency":"([A-Z]+)"\}.*/\2/p' | head -n 1)"
amount="$(printf '%s' "$BODY" | sed -n -E 's/.*"balance":\{"amount":([0-9]+),"currency":"([A-Z]+)"\}.*/\1/p' | head -n 1)"
ok "found INV-1042 ($invoice_id)"

# Step 2: the dispute status decides what to do.
call GET "$DISPUTE_URL/v1/invoices/$invoice_id/dispute-status"
[ "$HTTP_CODE" = 200 ] || fail "dispute status answered $HTTP_CODE, want 200"
state="$(first_value state)"
dispute_id="$(first_value dispute_id)"
case "$state" in
  open|under_review) ok "INV-1042 has a dispute in state $state" ;;
  none|resolved)
    [ -n "$amount" ] && [ -n "$currency" ] || fail "cannot read the balance of INV-1042 to open a dispute"
    call POST "$DISPUTE_URL/v1/invoices/$invoice_id/disputes" -H 'Content-Type: application/json' \
      -H "Idempotency-Key: demo-check-e2-$(date +%s)-$$" \
      -d "{\"reason\":\"demo check\",\"amount\":{\"amount\":$amount,\"currency\":\"$currency\"}}"
    [ "$HTTP_CODE" = 201 ] || fail "opening a dispute answered $HTTP_CODE, want 201"
    dispute_id="$(first_value id)"
    [ -n "$dispute_id" ] || fail "the opened dispute has no id"
    ok "opened dispute $dispute_id (state was $state)" ;;
  *) fail "dispute status is '$state', want open, under_review, none or resolved" ;;
esac
[ -n "$dispute_id" ] || fail "no dispute id to resolve"

# Step 3: resolve it as rejected and read the status again.
call POST "$DISPUTE_URL/v1/disputes/$dispute_id/resolve" -H 'Content-Type: application/json' \
  -H "Idempotency-Key: demo-check-e2-resolve-$(date +%s)-$$" -d '{"outcome":"rejected"}'
case "$HTTP_CODE" in 200|201) ;; *) fail "resolve answered $HTTP_CODE, want 200" ;; esac
call GET "$DISPUTE_URL/v1/invoices/$invoice_id/dispute-status"
state="$(first_value state)"
[ "$state" = resolved ] || fail "dispute status after resolve is '$state', want resolved"
ok "dispute $dispute_id resolved as rejected"

# Step 4: both events must be on the DISPUTE stream (read the last message per subject).
for event in dispute.opened dispute.resolved; do
  if ! docker run --rm --network "$COMPOSE_NETWORK" "$NATS_BOX_IMAGE" \
    nats -s "$NATS_URL" stream get DISPUTE --last-for "$event" >"$tmp/stream" 2>&1; then
    fail "the DISPUTE stream holds no $event event ($(tail -n 1 "$tmp/stream"))"
  fi
  grep -q "$event" "$tmp/stream" || fail "the DISPUTE stream holds no $event event"
  ok "the DISPUTE stream holds $event"
done
echo "PASS: demo-check-e2"
