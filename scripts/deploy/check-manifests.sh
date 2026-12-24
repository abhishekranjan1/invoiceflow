#!/usr/bin/env bash
# Validates the Kustomize overlays without a cluster:
#   1. kustomize build for each overlay
#   2. kubeconform -strict over the output (Kubernetes core schemas; the one Traefik Middleware CRD is skipped, it has no schema here)
#   3. scripts/deploy/check_manifests.py: resources, probes, non-root, read-only rootfs, no latest tags,
#      no Secret data, and no collections -> dispute NetworkPolicy edge.
# Usage: scripts/deploy/check-manifests.sh [repo-root]   (default: the repository this script is in)
# Tools: uses kustomize/kubeconform from PATH, else runs their container images (public images only).
set -euo pipefail

ROOT="${1:-$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)}"
SCRIPTS="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
K8S="$ROOT/deploy/k8s"
KUSTOMIZE_IMAGE="${KUSTOMIZE_IMAGE:-registry.k8s.io/kustomize/kustomize:v5.4.3}"
KUBECONFORM_IMAGE="${KUBECONFORM_IMAGE:-ghcr.io/yannh/kubeconform:v0.6.7}"
# These are public tool images, so pull them when missing (a fresh CI runner has neither). Set
# TOOL_PULL=never to forbid registry access.
TOOL_PULL="${TOOL_PULL:-missing}"
K8S_VERSION="${K8S_VERSION:-1.31.0}"
OVERLAYS="${OVERLAYS:-staging production}"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

kustomize_build() {
  if command -v kustomize >/dev/null 2>&1; then
    kustomize build "$1"
  else
    docker run --rm --pull "$TOOL_PULL" -u "$(id -u):$(id -g)" -v "$K8S:/k8s:ro" "$KUSTOMIZE_IMAGE" build "/k8s/${1#"$K8S"/}"
  fi
}
kubeconform_run() {
  if command -v kubeconform >/dev/null 2>&1; then
    kubeconform "$@"
  else
    docker run --rm --pull "$TOOL_PULL" -i "$KUBECONFORM_IMAGE" "$@"
  fi
}

built=()
for o in $OVERLAYS; do
  echo "==> kustomize build overlays/$o"
  mkdir -p "$work/$o"
  kustomize_build "$K8S/overlays/$o" >"$work/$o/built.yaml"
  echo "==> kubeconform -strict overlays/$o"
  kubeconform_run -strict -skip Middleware -summary -kubernetes-version "$K8S_VERSION" -output text - <"$work/$o/built.yaml"
  built+=("$work/$o/built.yaml")
done

echo "==> policy checks"
python3 -I "$SCRIPTS/check_manifests.py" "$K8S" "${built[@]}"
echo "k8s-check: ok"
