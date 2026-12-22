#!/usr/bin/env bash
# Demo check for sign-in and the gateway: no token is refused, a viewer cannot create an
# invoice, finance can read, a spoofed X-Principal-Roles header is ignored, and the trace id
# to look for in Grafana is printed. Signs in to the local Dex with the authorization code flow
# and PKCE, scripted with curl (the password grant is not enabled).
# Needs bash, curl, openssl, grep and sed. The users and their local test passwords are in
# deploy/compose/dex/README.md.
#
# Settings (environment, defaults in brackets):
#   GATEWAY_URL      gateway base URL                         [http://127.0.0.1:8080]
#   DEX_URL          Dex issuer, exactly as in the tokens     [http://localhost:5556/dex]
#   CLIENT_ID        the SPA's public client                  [invoiceflow-spa]
#   REDIRECT_URI     one of the client's redirect URIs        [http://localhost:3030/auth/callback]
#   VIEWER_USER / FINANCE_USER   login emails                 [vera@invoiceflow.test / fiona@invoiceflow.test]
#   VIEWER_PASSWORD / FINANCE_PASSWORD   local test passwords [<name>-local-test]
#   GRAFANA_URL      shown in the final hint                  [http://localhost:3000]
set -euo pipefail

GATEWAY_URL="${GATEWAY_URL:-http://127.0.0.1:8080}"
DEX_URL="${DEX_URL:-http://localhost:5556/dex}"
CLIENT_ID="${CLIENT_ID:-invoiceflow-spa}"
REDIRECT_URI="${REDIRECT_URI:-http://localhost:3030/auth/callback}"
VIEWER_USER="${VIEWER_USER:-vera@invoiceflow.test}"
VIEWER_PASSWORD="${VIEWER_PASSWORD:-vera-local-test}"
FINANCE_USER="${FINANCE_USER:-fiona@invoiceflow.test}"
FINANCE_PASSWORD="${FINANCE_PASSWORD:-fiona-local-test}"
GRAFANA_URL="${GRAFANA_URL:-http://localhost:3000}"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
ok() { echo "ok: $*"; }

# call METHOD URL [curl args...] sets HTTP_CODE, BODY and HEADERS (CRs removed).
call() {
  local method="$1" url="$2"; shift 2
  HTTP_CODE="$(curl -sS -X "$method" -D "$tmp/h" -o "$tmp/b" -w '%{http_code}' "$@" "$url")" \
    || fail "$method $url did not answer"
  BODY="$(cat "$tmp/b")"
  HEADERS="$(tr -d '\r' <"$tmp/h")"
}

urlencode() { printf '%s' "$1" | sed -e 's/%/%25/g' -e 's/ /%20/g' -e 's/:/%3A/g' -e 's#/#%2F#g' -e 's/@/%40/g'; }

# login EMAIL PASSWORD prints an ID token (a JWT) for the user, using the authorization code flow with PKCE.
login() {
  local email="$1" password="$2" verifier challenge state url redirect code n=0
  verifier="$(openssl rand -base64 48 | tr -d '=+/\n' | cut -c1-64)"
  challenge="$(printf '%s' "$verifier" | openssl dgst -sha256 -binary | openssl base64 -A | tr '+/' '-_' | tr -d '=')"
  state="s$(openssl rand -hex 8)"
  : >"$tmp/jar"
  url="$DEX_URL/auth?client_id=$CLIENT_ID&response_type=code&scope=openid%20email%20profile&state=$state&nonce=n$state&code_challenge=$challenge&code_challenge_method=S256&redirect_uri=$(urlencode "$REDIRECT_URI")"
  # Dex sends the browser to its login form (a few redirects), then, with no consent screen,
  # back to the redirect URI with a code. The redirect URI itself is never fetched.
  form="$url"
  while [ "$n" -lt 6 ]; do
    redirect="$(curl -sS -o /dev/null -w '%{redirect_url}' -c "$tmp/jar" -b "$tmp/jar" "$form")"
    [ -n "$redirect" ] || break
    form="$redirect"
    n=$((n + 1))
  done
  case "$form" in "$DEX_URL"/*) ;; *) fail "Dex did not show its login form (is it up at $DEX_URL?)" ;; esac
  redirect="$(curl -sS -o /dev/null -w '%{redirect_url}' -c "$tmp/jar" -b "$tmp/jar" \
    --data-urlencode "login=$email" --data-urlencode "password=$password" "$form")"
  n=0
  while [ -n "$redirect" ] && [ "${redirect#"$REDIRECT_URI"}" = "$redirect" ] && [ "$n" -lt 6 ]; do
    redirect="$(curl -sS -o /dev/null -w '%{redirect_url}' -c "$tmp/jar" -b "$tmp/jar" "$redirect")"
    n=$((n + 1))
  done
  code="$(printf '%s' "$redirect" | sed -n -E 's/.*[?&]code=([^&]+).*/\1/p')"
  [ -n "$code" ] || fail "login for $email gave no authorization code (wrong password?)"
  curl -sS "$DEX_URL/token" -d grant_type=authorization_code -d "code=$code" -d "client_id=$CLIENT_ID" \
    --data-urlencode "redirect_uri=$REDIRECT_URI" -d "code_verifier=$verifier" >"$tmp/tok" || fail "token request failed"
  sed -n -E 's/.*"id_token" *: *"([^"]+)".*/\1/p' "$tmp/tok" | sed -n 1p
}

# Step 1: no token, no data.
call GET "$GATEWAY_URL/api/v1/invoices"
[ "$HTTP_CODE" = 401 ] || fail "no token answered $HTTP_CODE, want 401"
printf '%s\n' "$HEADERS" | grep -i -q '^www-authenticate: *Bearer' || fail "401 has no WWW-Authenticate: Bearer"
printf '%s\n' "$HEADERS" | grep -i -q '^content-type: *application/problem+json' || fail "401 is not a problem document"
ok "no token: 401 with WWW-Authenticate: Bearer"

# Step 2: sign in as the viewer and the finance user.
viewer_token="$(login "$VIEWER_USER" "$VIEWER_PASSWORD")"
[ -n "$viewer_token" ] || fail "no token for $VIEWER_USER"
finance_token="$(login "$FINANCE_USER" "$FINANCE_PASSWORD")"
[ -n "$finance_token" ] || fail "no token for $FINANCE_USER"
ok "signed in through Dex (authorization code + PKCE) as $VIEWER_USER and $FINANCE_USER"

call GET "$GATEWAY_URL/api/v1/me" -H "Authorization: Bearer $viewer_token"
[ "$HTTP_CODE" = 200 ] || fail "/me answered $HTTP_CODE, want 200: $BODY"
printf '%s' "$BODY" | grep -q '"roles":\["viewer"\]' || fail "/me for the viewer does not show the viewer role: $BODY"
ok "/me for $VIEWER_USER shows roles [viewer]"

# Step 3: a viewer cannot create an invoice; the body is never read by the service.
call POST "$GATEWAY_URL/api/v1/invoices" -H "Authorization: Bearer $viewer_token" \
  -H 'Content-Type: application/json' -H 'Idempotency-Key: demo-auth-viewer' -d '{}'
[ "$HTTP_CODE" = 403 ] || fail "viewer POST /invoices answered $HTTP_CODE, want 403"
ok "viewer POST /api/v1/invoices: 403"

# Step 4: finance can read.
call GET "$GATEWAY_URL/api/v1/invoices?limit=1" -H "Authorization: Bearer $finance_token"
[ "$HTTP_CODE" = 200 ] || fail "finance GET /invoices answered $HTTP_CODE, want 200: $BODY"
ok "finance GET /api/v1/invoices: 200"

invoices_body="$BODY"

# Step 4a: the two list routes the UI screens use, through the gateway.
for path in disputes reminders; do
  call GET "$GATEWAY_URL/api/v1/$path?limit=5" -H "Authorization: Bearer $finance_token"
  [ "$HTTP_CODE" = 200 ] || fail "finance GET /$path answered $HTTP_CODE, want 200: $BODY"
  printf '%s' "$BODY" | grep -q '"items"' || fail "GET /$path has no items array: $BODY"
  ok "finance GET /api/v1/$path: 200 with an items array"
done

# Step 4b: the one-call invoice screen, when there is data (make seed).
inv_id="$(printf '%s' "$invoices_body" | sed -n -E 's/.*"id":"(inv_[0-9A-Za-z]+)".*/\1/p' | sed -n 1p)"
if [ -n "$inv_id" ]; then
  call GET "$GATEWAY_URL/api/v1/invoice-view/$inv_id" -H "Authorization: Bearer $finance_token"
  [ "$HTTP_CODE" = 200 ] || fail "invoice-view answered $HTTP_CODE, want 200: $BODY"
  for sec in customer dispute reminders; do
    printf '%s' "$BODY" | grep -q "\"$sec\":{\"state\":\"" || fail "invoice-view has no $sec section"
  done
  unavailable="$({ printf '%s' "$BODY" | grep -o '"state":"unavailable"' || true; } | wc -l | tr -d ' ')"
  ok "invoice-view for $inv_id: 200 with customer, dispute and reminders sections ($unavailable unavailable)"
else
  echo "skip: no invoices yet, so no invoice-view check (run make seed)"
fi

# Step 5: a spoofed identity header changes nothing.
call GET "$GATEWAY_URL/api/v1/me" -H "Authorization: Bearer $viewer_token" \
  -H 'X-Principal-Roles: admin' -H 'X-Principal-User: someone-else' -H 'X-Principal-Tenant: other'
[ "$HTTP_CODE" = 200 ] || fail "/me with spoofed headers answered $HTTP_CODE"
printf '%s' "$BODY" | grep -q '"roles":\["viewer"\]' || fail "spoofed X-Principal-Roles changed the roles: $BODY"
call POST "$GATEWAY_URL/api/v1/invoices" -H "Authorization: Bearer $viewer_token" -H 'X-Principal-Roles: admin' \
  -H 'Content-Type: application/json' -H 'Idempotency-Key: demo-auth-spoof' -d '{}'
[ "$HTTP_CODE" = 403 ] || fail "spoofed admin header let a viewer POST: $HTTP_CODE"
ok "X-Principal-Roles: admin sent by the viewer is ignored (still viewer, still 403)"

# Step 6: the trace to look for.
trace_id="$(printf '%s\n' "$HEADERS" | sed -n -E 's/^[Xx]-[Tt]race-[Ii]d: *(.+)$/\1/p' | sed -n 1p)"
request_id="$(printf '%s\n' "$HEADERS" | sed -n -E 's/^[Xx]-[Rr]equest-[Ii]d: *(.+)$/\1/p' | sed -n 1p)"
[ -n "$trace_id" ] || fail "the response has no X-Trace-Id header"
echo "trace id: $trace_id (request id: $request_id)"
echo "Look for it in Grafana ($GRAFANA_URL): Explore > Tempo, search by trace id."
echo "All auth checks passed."
