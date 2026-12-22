# ADR 0007: Kustomize overlays and promotion by digest

Status: accepted (design draft 1, 2026-12-20)

## Context
Two environments, staging and production, need the same manifests with different sizes, host names and identity settings, and a release must be exactly what was tested.

## Decision
Plain Kustomize: `deploy/k8s/base` plus `overlays/staging` and `overlays/production`. Images are built once by CI and referenced by digest through the `images:` transformer; the deploy workflow fills the digests (`kustomize edit set image`), so the committed digests are all-zero placeholders that must never be deployed. Migrations run as Jobs applied first and gated. Shared services (Postgres, NATS, OTel collector, SMTP relay, ingress) and all Secrets are inputs, not part of these manifests. No cluster is needed to check the manifests: `make k8s-check`.

## Consequences
- Helm was not chosen: no templating logic is needed and the diff of rendered YAML stays readable.
- Rollback is redeploying the previous digest.
- The environment-specific web bundle (public OIDC values baked at build time) is a known exception to "build once" (deploy runbook, known limits).
- Apply and rollout logic has not been exercised on a real cluster yet.
