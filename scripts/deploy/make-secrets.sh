#!/usr/bin/env bash
# Makes new random passwords for ONE environment and writes the Secret files that environment needs.
# Everything is written OUTSIDE the repository, readable only by you. Nothing is printed except file names.
# Usage: scripts/deploy/make-secrets.sh <staging|production> <domain> [output-dir]
#   domain      your domain, for example example.com (the sign-in names are derived from it)
#   output-dir  default: $HOME/invoiceflow-secrets
# Run it where you are the only user (your own computer or Cloud Shell). Then:
#   1. Save passwords.txt in your password manager.
#   2. Seal the *.yaml files with kubeseal (deploy/argocd/README.md); commit only the sealed versions.
#   3. Delete the clear files when sealed and saved.
# Needs: openssl, and htpasswd (apache2-utils) or docker (uses the public httpd image just for htpasswd).
# Optional: DEMO_PASSWORD=... sets one shared sign-in password for the four demo users (type it yourself in your own shell; database passwords stay random).
set -euo pipefail
umask 077

ENVIRONMENT="${1:?usage: make-secrets.sh <staging|production> <domain> [output-dir]}"
DOMAIN="${2:?usage: make-secrets.sh <staging|production> <domain> [output-dir]}"
OUT="${3:-$HOME/invoiceflow-secrets}/$ENVIRONMENT"
case "$ENVIRONMENT" in
  staging) SUF="-staging";;
  production) SUF="";;
  *) echo "environment must be staging or production" >&2; exit 1;;
esac
case "$DOMAIN" in *[!a-z0-9.-]*|"") echo "domain must be lowercase letters, digits, dots and dashes" >&2; exit 1;; esac
APP="app${SUF}.${DOMAIN}"; IDP="idp${SUF}.${DOMAIN}"
if [ -e "$OUT/passwords.txt" ]; then echo "$OUT/passwords.txt exists: move it away first, this script never overwrites passwords" >&2; exit 1; fi
mkdir -p "$OUT"

pw() { openssl rand -base64 33 | tr -d '/+=\n' | cut -c1-32; }   # 32 letters and digits, no characters that need quoting
bcrypt() {
  if command -v htpasswd >/dev/null 2>&1; then printf '%s' "$1" | htpasswd -niBC 10 "" | tr -d ':\n' | sed 's/^\$2y\$/\$2a\$/'
  elif command -v docker >/dev/null 2>&1; then printf '%s' "$1" | docker run --rm -i httpd:2.4-alpine htpasswd -niBC 10 "" | tr -d ':\n' | sed 's/^\$2y\$/\$2a\$/'
  else echo "need htpasswd (apt install apache2-utils) or docker" >&2; return 1; fi
}

PG_ADMIN="$(pw)"; declare -A DB
for s in invoice dispute collections notification; do DB[$s]="$(pw)"; done

: > "$OUT/passwords.txt"
{
  echo "InvoiceFlow $ENVIRONMENT passwords, made $(date -u +%Y-%m-%dT%H:%MZ). Save in a password manager, then delete this file."
  echo "Sign-in (https://$APP):"
} >> "$OUT/passwords.txt"

secret() { # name key=value...   writes <name>.yaml
  local name="$1"; shift
  { echo "apiVersion: v1"; echo "kind: Secret"; echo "metadata: {name: $name}"; echo "type: Opaque"; echo "stringData:"
    for kv in "$@"; do echo "  ${kv%%=*}: \"${kv#*=}\""; done; } > "$OUT/$name.yaml"
}

secret postgres-credentials POSTGRES_PASSWORD="$PG_ADMIN" INVOICE_DB_PASSWORD="${DB[invoice]}" DISPUTE_DB_PASSWORD="${DB[dispute]}" \
  COLLECTIONS_DB_PASSWORD="${DB[collections]}" NOTIFICATION_DB_PASSWORD="${DB[notification]}"
for s in invoice dispute collections notification; do
  secret "$s-database" url="postgres://$s:${DB[$s]}@postgres:5432/$s?sslmode=disable"
done
secret invoiceflow-nats url="nats://nats:4222"

users=(fiona carl vera alex); ids=(1 2 3 4); static=""
for i in 0 1 2 3; do
  u="${users[$i]}"; p="${DEMO_PASSWORD:-$(pw)}"; h="$(bcrypt "$p")"
  echo "  $u@invoiceflow.test  $p" >> "$OUT/passwords.txt"
  static+="      - {email: $u@invoiceflow.test, hash: \"$h\", username: $u, userID: 5f0c1e0a-0000-4000-8000-00000000000${ids[$i]}}"$'\n'
done
{
  echo "Database admin (postgres): $PG_ADMIN"
  for s in invoice dispute collections notification; do echo "Database $s: ${DB[$s]}"; done
} >> "$OUT/passwords.txt"

cat > "$OUT/dex-config.yaml" <<EOF
apiVersion: v1
kind: Secret
metadata: {name: dex-config}
type: Opaque
stringData:
  config.yaml: |
    issuer: https://$IDP
    storage: {type: memory}
    web:
      http: 0.0.0.0:5556
      allowedOrigins: [https://$APP]
    telemetry: {http: 0.0.0.0:5558}
    oauth2:
      skipApprovalScreen: true
      responseTypes: [code]
      grantTypes: [authorization_code, refresh_token]
    staticClients:
      - id: invoiceflow-spa
        name: InvoiceFlow web
        public: true
        redirectURIs: [https://$APP/auth/callback]
    enablePasswordDB: true
    staticPasswords:
$static
EOF
chmod 600 "$OUT"/*
echo "wrote to $OUT:"; ls -1 "$OUT"
