# Runbook: deploy

Images are built once by CI (`.github/workflows/ci.yml`) and promoted by digest (`.github/workflows/deploy.yml`).
Nothing is rebuilt per environment. Manifests are `deploy/k8s` (Kustomize: `base`, `overlays/staging`, `overlays/production`).

> The apply, rollout, rollback and smoke steps have only been linted (`actionlint`) and the manifests only
> validated offline (`make k8s-check`). They have **not** been run against a real cluster. Expect to fix small
> things on the first staging run, and do that run before relying on this runbook for production.

## One-time setup per environment

| What | Where | Notes |
|---|---|---|
| GitHub environments `staging`, `production` | repository settings | `production`: add required reviewers (the approval gate) and, if wanted, a wait timer |
| `KUBE_CONFIG_B64` | secret on each GitHub environment | base64 of a kubeconfig for a service account limited to the namespace; never commit one |
| `VITE_API_BASE_URL`, `VITE_OIDC_AUTHORITY`, `VITE_OIDC_CLIENT_ID`, `VITE_OIDC_REDIRECT_URI` (and the optional `VITE_*` in `Dockerfile.web`) | repository **variables** | public values baked into the web bundle. CI refuses to publish the web image on main without them |
| Namespace inputs | cluster | the namespace is created by the overlay; the shared services are not (see below) |
| Secrets in the target namespace | cluster | `invoice-database`, `dispute-database`, `collections-database`, `notification-database` (key `url`), `invoiceflow-nats` (key `url`), TLS secrets `invoiceflow-web-tls`, `invoiceflow-api-tls`. Shape: `deploy/k8s/examples/secrets.example.yaml` (test-only, not applied) |
| Image pull | cluster | if the GHCR packages are private, give the namespace's service accounts an image pull secret |
| Shared services | cluster | Postgres (a database and role per service), NATS with JetStream, an OTel collector, an SMTP relay, an ingress controller. The default NetworkPolicies expect namespaces `postgres`, `nats`, `observability`, `mail`, `ingress-nginx`; change them in `base/networkpolicy.yaml` or patch them in an overlay |
| Hostnames, OIDC issuer/JWKS/audience, flag-set name | `deploy/k8s/overlays/<env>/` | the committed values use the reserved `.example` domain; replace them with the real ones in a reviewed change |

## Promote a version

1. Merge to `main`. The CI run on that commit builds, scans and pushes six images tagged with the git sha and records their digests (artifact `image-digests`).
2. Actions, `deploy`, Run workflow: `environment` = `staging`, `version` = the sha (or a git tag), `not_before` empty.
3. The run resolves the digests from GHCR, then waits for the environment's approval, applies the migration Jobs, waits for them, applies the rest, waits for every rollout, and calls `https://<gateway host>/readyz`.
4. For `production` the same commit must already have a successful `staging` deployment; the run refuses otherwise.

## Schedule a release window

Set `not_before` to an ISO UTC time (`2026-12-22T02:00:00Z`). The check runs after approval: if the time is
within 60 minutes the job waits for it; if it is further away the job refuses to start (waiting burns runner
minutes). So: approve, or start the run, within the hour before the window.

## Verify

- Run summary lists each image digest that was promoted.
- `kubectl -n <namespace> get deploy,job,pods` all ready, Jobs `Complete`.
- `curl https://<gateway host>/readyz` answers 200 (the workflow does this).
- Grafana: error rate and p95 per service (dashboard `service-red`) for ten minutes; the business dashboard still moves.
- Find a request: see [incident-basics.md](incident-basics.md).

## Roll back

Automatic: if a rollout or the smoke check fails, the workflow runs `kubectl rollout undo` on every Deployment.
Migrations are not undone (see [migrations.md](migrations.md)); the previous version must run on the new schema, which the
expand/contract rule guarantees.

Manual, to a known-good version: run `deploy` again with `version` = the previous good sha. It redeploys that commit's
digests. This is the supported rollback ("redeploy the previous digest"). Or by hand:
`kubectl -n <namespace> rollout undo deployment/<name>`.

## Known limits

- The web bundle bakes the OIDC authority and client id at build time, so a web image is specific to the environment whose `VITE_*` values it was built with. CI builds with one set of repository variables; for a second identity provider you need a second build (or a runtime-config change to the web image).
- Images are scanned (Trivy) and an SBOM is stored per image; they are **not** signed yet.
- The notification service speaks plain SMTP without authentication or TLS: point it at an in-cluster relay, not the internet.
