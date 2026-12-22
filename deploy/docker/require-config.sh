#!/bin/sh
# Runs before nginx starts (the image runs /docker-entrypoint.d/*.sh in order).
# Refuses to start a web container that would serve a UI with no sign-in settings.
set -eu
for v in WEB_OIDC_AUTHORITY WEB_OIDC_CLIENT_ID WEB_OIDC_REDIRECT_URI; do
  eval "val=\${$v:-}"
  if [ -z "$val" ]; then
    echo "require-config: $v is not set; the web container needs it (see deploy/docker/Dockerfile.web)" >&2
    exit 1
  fi
done
case "${WEB_OIDC_AUTHORITY}${WEB_OIDC_CLIENT_ID}${WEB_OIDC_REDIRECT_URI}${WEB_API_BASE_URL:-}${WEB_OIDC_SCOPE:-}" in
  *\"*|*\'*|*\\*) echo "require-config: a WEB_* value contains a quote or backslash" >&2; exit 1 ;;
esac
