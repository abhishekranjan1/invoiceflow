#!/usr/bin/env bash
# Writes the image digests recorded by CI into one overlay's kustomization.yaml.
# Usage: scripts/deploy/set-digests.sh <staging|production> <image-digests.json> [repo-root]
# image-digests.json is the CI artifact: [{"image":"<registry/repo>","name":"<service>","digest":"sha256:...","sha":"..."}, ...]
# Also copies the file to overlays/<env>/image-digests.json as the record of what that environment runs.
# Refuses anything that is not exactly the six expected images with a real sha256 digest.
# Tools: kustomize from PATH, else its public container image (as check-manifests.sh does).
set -euo pipefail

ENVIRONMENT="${1:?usage: set-digests.sh <staging|production> <image-digests.json> [repo-root]}"
FILE="${2:?usage: set-digests.sh <staging|production> <image-digests.json> [repo-root]}"
ROOT="${3:-$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)}"
KUSTOMIZE_IMAGE="${KUSTOMIZE_IMAGE:-registry.k8s.io/kustomize/kustomize:v5.4.3}"
TOOL_PULL="${TOOL_PULL:-missing}"
EXPECTED="collections dispute gateway invoice notification web"

case "$ENVIRONMENT" in staging|production) ;; *) echo "environment must be staging or production" >&2; exit 1;; esac
OVERLAY="$ROOT/deploy/k8s/overlays/$ENVIRONMENT"
test -f "$OVERLAY/kustomization.yaml" || { echo "no overlay at $OVERLAY" >&2; exit 1; }
test -f "$FILE" || { echo "no digests file at $FILE" >&2; exit 1; }

got="$(jq -r '[.[].name] | sort | join(" ")' "$FILE")"
test "$got" = "$EXPECTED" || { echo "digests file names [$got], expected [$EXPECTED]" >&2; exit 1; }
jq -e 'all(.[]; (.digest | test("^sha256:[0-9a-f]{64}$")) and (.digest != "sha256:" + ("0" * 64)) and (.image | test("^[a-z0-9./_-]+$")))' "$FILE" >/dev/null \
  || { echo "a digest is malformed or is the all-zero placeholder, or an image name is not plain" >&2; exit 1; }

edit() {
  if command -v kustomize >/dev/null 2>&1; then
    (cd "$OVERLAY" && kustomize edit set image "$@")
  else
    docker run --rm --pull "$TOOL_PULL" -u "$(id -u):$(id -g)" -v "$OVERLAY:/overlay" -w /overlay "$KUSTOMIZE_IMAGE" edit set image "$@"
  fi
}

while read -r pair; do edit "$pair"; done < <(jq -r '.[] | "invoiceflow/\(.name)=\(.image)@\(.digest)"' "$FILE")
# Keep the record next to the overlay: what is deployed, and which commit built it. Kustomize ignores this file.
cp "$FILE" "$OVERLAY/image-digests.json"
echo "set $(jq length "$FILE") digests in overlays/$ENVIRONMENT"
