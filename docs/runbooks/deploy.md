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
| Web UI addresses | `web-config` in each overlay | `WEB_*` literals (public) the web container turns into `/config.json` at start; no repository variables and no rebuild per environment |
| Namespace inputs | cluster | the namespace is created by the overlay; the shared services are not (see below) |
| Secrets in the target namespace | cluster | `invoice-database`, `dispute-database`, `collections-database`, `notification-database` (key `url`), `invoiceflow-nats` (key `url`), TLS secrets `invoiceflow-web-tls`, `invoiceflow-api-tls`. Shape: `deploy/k8s/examples/secrets.example.yaml` (test-only, not applied) |
| Image pull | cluster | if the GHCR packages are private, give the namespace's service accounts an image pull secret |
| Shared services | cluster | Postgres (a database and role per service), NATS with JetStream, an OTel collector, an SMTP relay, an ingress controller. The default NetworkPolicies expect namespaces `postgres`, `nats`, `observability`, `mail`, `traefik` (the ingress controller); change them in `base/networkpolicy.yaml` or patch them in an overlay |
| Hostnames, OIDC issuer/JWKS/audience, flag-set name | `deploy/k8s/overlays/<env>/` | the committed values use the reserved `.example` domain; replace them with the real ones in a reviewed change |

## Promote with Git (Argo CD flow, not yet run on a cluster)

1. Merge to `main`. CI builds and scans the images, then its `stage` job commits the digests to `deploy/k8s/overlays/staging`
   (files `kustomization.yaml` and `image-digests.json`). Argo CD, once installed, deploys staging from that commit.
2. Check staging works. Then Actions, `promote`, Run workflow, `sha` = the full sha in `overlays/staging/image-digests.json`.
3. The workflow refuses unless staging holds exactly that sha, then opens a pull request that sets the same digests in `overlays/production`.
4. A person reviews and merges the pull request. Merging is the production approval; Argo CD deploys it.
5. Roll back: revert that merge commit. Argo CD syncs production back.

One-time: a person turns on "Allow GitHub Actions to create and approve pull requests" in the repository's Actions settings,
and a protected `main` must allow the CI `stage` job to push. Pull requests opened by the workflow do not start other workflows.
The older push-style `deploy` workflow below stays until Argo CD has run on a real cluster.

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

- The web image is generic: addresses come from the `WEB_*` variables at container start (`/config.json`), so one digest is promoted through every environment.
- Images are scanned (Trivy) and an SBOM is stored per image; they are **not** signed yet.
- The notification service speaks plain SMTP without authentication or TLS: point it at an in-cluster relay, not the internet.
