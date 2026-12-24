# InvoiceFlow v2: staging and production on one Hetzner server

Status: draft for discussion, 2026-12-23. Branch `v2` (the code as first built is on `v1`). Nothing here is committed.
This replaces the host, environment and shared-service decisions in `deployment-gitops.md`. The CI, Argo CD, promotion
and Traefik work in that document still stands, unchanged: the overlay and workflow names stay `staging`.

## 1. Decisions

| Topic | Decision | Source |
|---|---|---|
| Branches | `v1` = code as first built (pushed from `main`, 1fa5a25). All deployment work goes on `v2` | owner |
| Environments | `staging` and `production`, two Kubernetes namespaces on one server (`invoiceflow-staging`, `invoiceflow-production`) | owner |
| Replicas | One of everything. No replica sets of two or three, no autoscaler, no disruption budgets | owner |
| Host | One server running k3s. Now a Google Cloud Compute Engine VM paid from the 90-day $300 trial credit (2026-12-23); Hetzner CX23/CX33 after the trial. The layout is the same on both | owner |
| Flow | A merge to `main` deploys to staging by itself. Production changes only when a person merges a promotion pull request | owner |
| Data | Own Postgres, NATS and mail catch-all in each environment's namespace | owner |
| Telemetry | Services send to one shared OTel collector that only logs a summary (nothing stored) | owner, earlier |

## 2. Picture

```
GitHub Actions (CI)                           Hetzner server (k3s, one node)
 build, test, scan, push images  --digest-->   Argo CD (watches main)
 commit digests into overlays/staging                 |-- namespace invoiceflow-staging
 promote workflow: pull request into              |     app (6 pods) + own Postgres, NATS, Mailpit, Dex
   overlays/production (person merges)            |-- namespace invoiceflow-production
                                                  |     app (6 pods) + own Postgres, NATS, Mailpit, Dex
                                                  |-- shared: Traefik, cert-manager, Sealed Secrets,
                                                  |     OTel collector (observability), Argo CD
```

## 3. What changes from what is in the working tree today

| Change | Why |
|---|---|
| Replicas 1 in both overlays; delete `hpa-gateway.yaml` and `pdb.yaml` | One replica; a disruption budget on one pod blocks node maintenance |
| Postgres, NATS, Mailpit, Dex move from shared namespaces (`postgres`, `nats`, `mail`) into each environment's namespace | Separate data per environment |
| NetworkPolicies: databases, NATS and mail are now in the app's own namespace, so those rules select pods, not namespaces | Policy must match the new layout |
| `deploy/platform/` splits: cluster-wide pieces (Traefik, cert-manager, Sealed Secrets, OTel collector, issuer) stay; per-environment services become a base with a `staging` and a `production` overlay | One definition, two copies |
| Hostnames: one wildcard DNS record `*.<your-subdomain>`; staging uses `app-staging`, `api-staging`, `idp-staging`; production uses `app`, `api`, `idp` | One record covers both |
| Image pull and Hetzner: images are x86, no multi-arch work | Chosen server type is x86 |

## 4. Server size

**On Google Cloud (trial):** e2-standard-2 (2 vCPU, 8 GB), Ubuntu 24.04 x86, 60 GB balanced disk, one static IP, about USD 55 to 60 a month, so about USD 170 for 90 days (confirm in the console; the credit is USD 300). Commands: `gcp-trial-steps.md`. The 8 GB size gives headroom the 4 GB Hetzner plan lacks.

**On Hetzner (after the trial):**

Start on a Hetzner **CX23** (shared x86, 2 vCPU, 4 GB, 40 GB disk, about EUR 5 to 6 a month plus EUR 0.50 for IPv4; confirm on the order page).
Few people will use the demo, so idle memory is what counts. Estimates, to be measured with `kubectl top` after the first deploy:

| Part | RAM |
|---|---|
| Operating system | about 0.3 GB |
| k3s, Traefik, cert-manager, Sealed Secrets, OTel collector | about 0.9 GB |
| Argo CD, trimmed to its core parts (no own Dex, notifications or ApplicationSet) | about 0.6 GB |
| Each environment: six Go and web pods, Postgres, NATS, Mailpit, Dex | about 0.5 to 0.6 GB |
| Total, both environments | about 2.8 to 3.1 GB |

That leaves about 1 GB of headroom, so: a memory limit on every pod, 2 GB of swap on the server as a safety net, image and log cleanup
on the 40 GB disk, and a measurement before anyone relies on it. If it is too tight, resize to the 8 GB CX33 (CPU and RAM only, a short
reboot, reversible). Scaling staging to zero when idle frees about 0.5 GB and is the next lever.

## 5. Risks of this layout, stated plainly

- **One machine, one failure.** If the server dies, both environments are down until rebuilt from Git, the sealing key and the Postgres dump.
- **Staging can starve production** for memory or disk. Mitigation: memory requests and limits on every pod, a namespace quota on staging, and an alert at 80% disk.
- **Production is a demo.** One replica means a rollout has a short gap. Acceptable, say so in the demo.
- **Backups:** Postgres dumps must leave the server (Hetzner Object Storage or another place). Open question below.
- **4 GB is tight.** Out-of-memory kills are the main risk; the limits, swap and measurement above are the mitigation.

## 6. Build steps, small and checkable

1. Replicas to 1 in both overlays; remove the autoscaler and disruption budgets. Check: `make k8s-check`, `actionlint`.
2. Per-environment shared services as a Kustomize base with two overlays. Update NetworkPolicies. Check: render both, kubeconform, the policy checker.
3. Argo CD Applications: two for the apps, two for the per-environment services, one for cluster-wide pieces. Check: `helm template` and kustomize renders.
4. Dex per environment with demo users (needs the domain). Check: renders.
5. Server (you): Hetzner account, server, firewall, DNS record. Then k3s, Argo CD install, secrets, first deploy to staging by hand. Needs you.
6. Promotion drill staging to production, rollback by revert, backup and restore drill, runbook update.

## 7. Progress on `v2` (uncommitted)

- Step 1 done 2026-12-23: replicas 1 in the base; autoscaler, all disruption budgets and the production resource bump removed. `make k8s-check` passes (44 resources per overlay, 6 Deployments at 1 replica each).

- Step 2 done 2026-12-23: Postgres, NATS, Mailpit and Dex now live in each environment's own namespace (in `deploy/k8s/base`), with matching NetworkPolicies, the gateway reading in-cluster keys from Dex, and `invoiceflow.digital` hostnames. Migration Jobs became Argo Sync hooks (wave -1) so they run after Postgres is healthy. `make k8s-check` passes (60 resources per overlay, 28 containers).
- Dex demo passwords are NOT in the repository: each environment's `dex-config` Secret is made and sealed by you.

## 8. Open questions

1. Which domain and subdomain, and where is its DNS managed?
2. Which Hetzner location, and is the CX23 offered there?
3. Where do Postgres backups go (Hetzner Object Storage, a Storage Box, or another place)?
4. Should staging be switched off outside working hours (saves memory, loses always-on staging)?
5. Rename the Git remote note: pushes reported `demo-apps-seer/invoiceflow`; is that the new home of the repository?
