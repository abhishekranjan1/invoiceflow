#!/usr/bin/env bash
# Runs the Go toolchain in a container when Go is not installed on the machine.
# usage: scripts/go-container.sh go test ./...
# IMAGE: any image with Go on PATH (default: the local Shiva Go image); GOCACHE_DIR: module cache on the host.
set -euo pipefail
IMAGE="${GO_IMAGE:-shiva-dev-block-go:6480e1b}"
CACHE="${GOCACHE_DIR:-$HOME/.cache/invoiceflow-go}"
mkdir -p "$CACHE"
exec docker run --rm --entrypoint "" --network "${GO_NETWORK:-bridge}" \
  -v "$PWD":/src -w /src -v "$CACHE":/home/shiva/go \
  -e DATABASE_URL -e NATS_URL -e GOFLAGS="${GOFLAGS:-}" -e GOPROXY="${GOPROXY:-https://proxy.golang.org,direct}" -e CGO_ENABLED="${CGO_ENABLED:-0}" \
  "$IMAGE" "$@"
