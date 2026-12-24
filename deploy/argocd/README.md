# Argo CD files

| File | What it is |
|---|---|
| `project.yaml` | Limits the Applications to this repository and the two InvoiceFlow namespaces. |
| `app-staging.yaml` | Keeps `deploy/k8s/overlays/staging` applied. CI commits new image digests there. |
| `app-production.yaml` | Keeps `deploy/k8s/overlays/production` applied. Only a merged promotion pull request changes it. |
| `secrets-staging.yaml`, `secrets-production.yaml` | Apply the sealed Secrets in `deploy/secrets/<environment>/` (see `docs/runbooks/sealed-secrets.md`). |
| `install/argo-cd.yaml` | Installs Argo CD itself through k3s's built-in Helm controller, trimmed for one small node. |

| `platform/project.yaml` | A wider project for the cluster services (charts install cluster-wide resources). |
| `platform/traefik.yaml`, `cert-manager.yaml`, `sealed-secrets.yaml` | Helm charts at pinned versions, installed by Argo CD. |
| `platform/platform-manifests.yaml` | Applies `deploy/platform/`: the OTel collector and the Let's Encrypt issuer. |

Each environment's Postgres, NATS, mail catch-all and Dex are part of its own overlay (`deploy/k8s/base`), in its own namespace.
Sync order inside one Application: namespace (wave -3), databases and services (-2), migration Jobs (-1), the app (0).
Nothing here names a host or a cloud. Values you set when you apply the files (none are stored in the repository):
- The repository URLs name `demo-apps-seer/invoiceflow` and follow branch `v2` while testing; change both when the repository moves or when `v2` merges into `main`.
- `email` in `deploy/platform/cluster-issuer.yaml`: the address Let's Encrypt writes to; change it there if it should differ.
- The hostnames in `deploy/k8s/overlays/*` are `invoiceflow.digital` names (staging: `app-staging`, `api-staging`, `idp-staging`; production: `app`, `api`, `idp`).

Order on a fresh k3s cluster (run on the server):
1. `kubectl apply -f deploy/argocd/install/argo-cd.yaml`, then wait until `kubectl -n argocd get pods` shows all Running.
2. `kubectl apply -f deploy/argocd/platform/project.yaml`, then the other files in `deploy/argocd/platform/`. Traefik, cert-manager and Sealed Secrets install first (wave 0), then the manifests (wave 1).
3. Make the passwords and seal them: `scripts/deploy/make-secrets.sh <environment> <your-domain>` on your own machine, then `docs/runbooks/sealed-secrets.md`.
4. `kubectl apply -f deploy/argocd/project.yaml -f deploy/argocd/secrets-staging.yaml -f deploy/argocd/app-staging.yaml` (production the same way when ready).

The Argo CD web page is not published. Reach it with a tunnel when you need it: `kubectl -n argocd port-forward svc/argo-cd-argocd-server 8080:80`.

Not here yet: Postgres backups to somewhere off the cluster (needs the cloud chosen), a metrics, trace and log store (the collector only logs a summary), and Argo CD's own install (a Helm chart, version chosen when the cluster exists).
