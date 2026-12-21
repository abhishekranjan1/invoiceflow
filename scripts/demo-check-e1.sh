#!/usr/bin/env bash
# Demo check for epic E1 (platform and invoices): the overdue list for Atlas Supply, a refused
# unknown field, and the trace id to look for in Grafana.
# Needs only bash, curl, grep and sed (no JSON tool), so it runs anywhere the stack is reachable.
#
# Settings (environment, defaults in brackets):
#   INVOICE_URL      invoice API base URL            [http://127.0.0.1:8081]
#   PRINCIPAL_USER   X-Principal-User header         [demo-admin]
#   PRINCIPAL_TENANT X-Principal-Tenant header       [default]
#   PRINCIPAL_ROLES  X-Principal-Roles header        [admin]
#   GRAFANA_URL      shown in the final hint         [http://localhost:3000]
set -euo pipefail

INVOICE_URL="${INVOICE_URL:-http://127.0.0.1:8081}"
PRINCIPAL_USER="${PRINCIPAL_USER:-demo-admin}"
PRINCIPAL_TENANT="${PRINCIPAL_TENANT:-default}"
PRINCIPAL_ROLES="${PRINCIPAL_ROLES:-admin}"
GRAFANA_URL="${GRAFANA_URL:-http://localhost:3000}"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
ok() { echo "ok: $*"; }

# call METHOD URL [curl args...] sets HTTP_CODE, BODY and HEADERS (CRs removed).
call() {
  local method="$1" url="$2"; shift 2
  HTTP_CODE="$(curl -sS -X "$method" -D "$tmp/h" -o "$tmp/b" -w '%{http_code}' \
    -H "X-Principal-User: $PRINCIPAL_USER" -H "X-Principal-Tenant: $PRINCIPAL_TENANT" \
    -H "X-Principal-Roles: $PRINCIPAL_ROLES" "$@" "$url")" || fail "$method $url did not answer"
  BODY="$(cat "$tmp/b")"
  HEADERS="$(tr -d '\r' <"$tmp/h")"
}

# Step 1: find Atlas Supply.
call GET "$INVOICE_URL/v1/customers?query=Atlas"
[ "$HTTP_CODE" = 200 ] || fail "customer search answered $HTTP_CODE, want 200"
customer_id="$(printf '%s' "$BODY" | sed -n -E 's/.*"id":"([^"]+)","name":"Atlas Supply".*/\1/p')"
[ -n "$customer_id" ] || fail "customer Atlas Supply not found"
ok "found Atlas Supply ($customer_id)"

# Step 2: the overdue list must hold both invoices.
call GET "$INVOICE_URL/v1/invoices?customer_id=$customer_id&overdue=true"
[ "$HTTP_CODE" = 200 ] || fail "overdue list answered $HTTP_CODE, want 200"
for number in INV-1041 INV-1042; do
  printf '%s' "$BODY" | grep -q "\"number\":\"$number\"" || fail "overdue list for Atlas Supply is missing $number"
  ok "overdue list holds $number"
done

# Step 3: an unknown field must be refused as a problem document with a request id.
call POST "$INVOICE_URL/v1/invoices" -H 'Content-Type: application/json' -d '{"unknown_field":true}'
case "$HTTP_CODE" in 400|422) ;; *) fail "unknown field answered $HTTP_CODE, want 400 or 422" ;; esac
printf '%s\n' "$HEADERS" | grep -i -q '^content-type: *application/problem+json' \
  || fail "refusal is not application/problem+json"
printf '%s' "$BODY" | grep -q '"request_id":"[^"]\+"' || fail "refusal has no request_id field"
ok "unknown field refused with $HTTP_CODE as a problem document with a request_id"

# Step 4: the trace to look for.
trace_id="$(printf '%s\n' "$HEADERS" | sed -n -E 's/^[Xx]-[Tt]race-[Ii]d: *(.+)$/\1/p' | head -n 1)"
[ -n "$trace_id" ] || fail "the refusal carries no X-Trace-Id header"
echo "trace id: $trace_id (search it in Grafana: $GRAFANA_URL, Explore, Tempo)"
echo "PASS: demo-check-e1"
