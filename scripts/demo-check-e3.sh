#!/usr/bin/env bash
# Demo check for epic E3 (reminders as they are today): reset, run reminders as admin, find the two
# reminders in the mail catcher, and see that the feature scenario fails.
# Needs bash, curl, grep, sed and make.
#
# Settings (environment, defaults in brackets):
#   COLLECTIONS_URL  collections API base URL        [http://127.0.0.1:8083]
#   MAILPIT_URL      mail catcher API base URL       [http://127.0.0.1:8025]
#   PRINCIPAL_USER   X-Principal-User header         [demo-admin]
#   PRINCIPAL_TENANT X-Principal-Tenant header       [default]
#   PRINCIPAL_ROLES  X-Principal-Roles header        [admin]
#   MAIL_WAIT_SECONDS  longest wait for mails        [30]
#   MAIL_POLL_SECONDS  pause between polls           [1]
set -euo pipefail

COLLECTIONS_URL="${COLLECTIONS_URL:-http://127.0.0.1:8083}"
MAILPIT_URL="${MAILPIT_URL:-http://127.0.0.1:8025}"
PRINCIPAL_USER="${PRINCIPAL_USER:-demo-admin}"
PRINCIPAL_TENANT="${PRINCIPAL_TENANT:-default}"
PRINCIPAL_ROLES="${PRINCIPAL_ROLES:-admin}"
MAIL_WAIT_SECONDS="${MAIL_WAIT_SECONDS:-30}"
MAIL_POLL_SECONDS="${MAIL_POLL_SECONDS:-1}"

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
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

# Step 1: reset the data.
(cd "$root" && make demo-reset) >"$tmp/reset" 2>&1 || fail "make demo-reset failed: $(tail -n 1 "$tmp/reset")"
ok "demo data reset"
call DELETE "$MAILPIT_URL/api/v1/messages"
[ "$HTTP_CODE" = 200 ] || fail "clearing the mail catcher answered $HTTP_CODE, want 200"
ok "mail catcher cleared"

# Step 2: put the clock inside business hours (12:00 UTC today) and start a reminder run.
now="$(date -u +%Y-%m-%dT12:00:00Z)"
call PUT "$COLLECTIONS_URL/v1/admin/clock" -H 'Content-Type: application/json' -d "{\"now\":\"$now\"}"
[ "$HTTP_CODE" = 200 ] || fail "setting the clock answered $HTTP_CODE, want 200"
ok "clock set to $now"
call POST "$COLLECTIONS_URL/v1/admin/reminder-runs"
case "$HTTP_CODE" in 200|201|202) ;; *) fail "reminder run answered $HTTP_CODE, want 200" ;; esac
ok "reminder run started"

# Step 3: wait for the mails, then there must be exactly two.
deadline=$((SECONDS + MAIL_WAIT_SECONDS))
while :; do
  call GET "$MAILPIT_URL/api/v1/messages"
  [ "$HTTP_CODE" = 200 ] || fail "mail catcher answered $HTTP_CODE, want 200"
  subjects="$(printf '%s' "$BODY" | grep -o '"Subject":"[^"]*"' || true)"
  count=0
  [ -z "$subjects" ] || count="$(printf '%s\n' "$subjects" | wc -l)"
  [ "$count" -ge 2 ] && break
  [ "$SECONDS" -lt "$deadline" ] || break
  sleep "$MAIL_POLL_SECONDS"
done
[ "$count" -eq 2 ] || fail "the mail catcher holds $count reminders, want exactly 2"
for number in INV-1041 INV-1042; do
  printf '%s\n' "$subjects" | grep -q "$number" || fail "no reminder has a subject naming $number"
  ok "a reminder names $number"
done

# Step 4: the feature scenario must fail, for the stated reason.
if (cd "$root" && make test-feature) >"$tmp/feature" 2>&1; then
  fail "make test-feature passed, but it must fail"
fi
grep -q 'disputed invoice INV-1042 was reminded' "$tmp/feature" \
  || fail "make test-feature failed, but not with 'disputed invoice INV-1042 was reminded'"
ok "make test-feature fails with: disputed invoice INV-1042 was reminded"
echo "PASS: demo-check-e3"
