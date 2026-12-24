# Deployment design: GitHub Actions for CI, Argo CD for CD

Status: design agreed in outline (2026-12-23). Nothing here is built. Not committed.

## 1. Goal and scope

An always-on demo of InvoiceFlow for SFOS.ai client demos. Staging and production are two namespaces in one
small cluster. It must show the full path: pull request, CI, image, staging, approved promotion, production,
rollback, with every step on the record. It is not built for real customer traffic or high availability.

Decisions made with the owner:

| Topic | Decision |
|---|---|
| Purpose | Always-on demo, not real production |
| Host | Not chosen yet (owner, 2026-12-23). Hetzner CX33 was the plan; only the 2 vCPU / 4 GB CX23 was offered, too small. The code is written host-independent; a GCP, AWS, Azure or other host is chosen later. See section 5 for costs |
| Git layout | Same repository; CI opens a promotion pull request |
| Shared services | Postgres, NATS, OTel collector and mail relay run in the cluster, with scheduled backups |
| Secrets in Git | Sealed Secrets: committed encrypted, decrypted by a controller in the cluster |
| Sign-in | Dex in the cluster with demo users, as in the local Compose stack |
| Production promotion | Pull request approval; Argo syncs after merge. `not_before` is dropped for now |
| Repository | Public: simple image pulls, unlimited Actions minutes. Keep demo data and secrets out of the repo |

## 2. How it fits together

```
 developer PR --> GitHub Actions CI (test, scan, build) --> images in GHCR, one digest each
                                   |
                       merge to main: CI commits the new digests
                       into deploy/k8s/overlays/staging (a bot commit)
                                   |
                              Argo CD (in the cluster) sees the commit
                                   |
            staging namespace syncs automatically  --> smoke check
                                   |
        "Promote" workflow opens a pull request that sets the same digests
        in deploy/k8s/overlays/production; a person reviews and merges
                                   |
        production Argo app syncs (automatic after merge, or manual sync as a second gate)
```

CI never holds a cluster credential. Argo CD pulls from Git, so the only thing that can change the cluster is
a commit on `main`. Git history is the deployment history.

## 3. What changes in the repo

| Today | With Argo CD |
|---|---|
| `deploy.yml` runs `kubectl` using `KUBE_CONFIG_B64` | `deploy.yml` becomes a promoter: it writes digests into an overlay and opens a pull request. The kubeconfig secret goes away. |
| Approval = GitHub environment required reviewers | Approval = pull request review on the production overlay (CODEOWNERS already marks `deploy/**` high risk). The `production` Argo app can also stay on manual sync. |
| `not_before` wait inside the workflow | The promotion pull request is merged at the chosen time, or the promoter waits before opening it. Decide in section 9. |
| Rollback by redeploying the previous digest | Revert the promotion commit; Argo syncs back. |
| Migration Jobs applied first by the workflow | Migration Jobs become Argo hooks (Sync, wave -1), so they run and finish before the new pods roll. |
| "production needs a successful staging deploy of the same commit" | The promoter refuses unless the staging overlay already holds that digest set and the staging Argo app is Healthy. |

CI keeps building, scanning, running tests and recording `image-digests.json`. The host is x86, so
no multi-arch build is needed. If we ever move to an ARM host, add `linux/arm64` to the image builds then.

## 4. Components in the cluster

- k3s (single node) with its bundled Traefik as the ingress controller. ingress-nginx was retired by the Kubernetes
  project in March 2026 (no more fixes), so we do not build on it. The change is small: `deploy/k8s/base/ingress.yaml`
  (the class name and two `nginx.ingress.kubernetes.io` annotations), the ingress namespace in
  `base/networkpolicy.yaml`, and `docs/runbooks/deploy.md`. k3s also enforces NetworkPolicies itself.
- cert-manager with Let's Encrypt for the two TLS secrets the overlays expect.
- Argo CD: two Applications (`invoiceflow-staging`, `invoiceflow-production`) pointing at the overlays, plus an
  app-of-apps or ApplicationSet to keep them in Git.
- Shared services, one namespace each, as the default NetworkPolicies expect: `postgres`, `nats` (JetStream),
  `observability` (OTel collector), `mail` (SMTP relay; a catch-all inbox for the demo).
- An identity provider for sign-in. Compose uses Dex with test users; the cluster needs one too (open question).
- Backups: scheduled `pg_dump` per database to object storage, and a tested restore.

## 5. Sizing and cost

Six Go or web images are small. The weight is Postgres, NATS, Argo CD (about 1 GB) and two copies of the app.
Plan for 8 GB RAM and 4 vCPU, 60 GB disk.

| Host | Monthly cost | Note |
|---|---|---|
| Hetzner CX33, 4 vCPU and 8 GB (chosen) | about EUR 10.10 plus EUR 0.50 for IPv4, excluding VAT | Hetzner raised prices on 15 June 2026 and sources disagree on the exact figure. Confirm on the order page before paying. Billed hourly, so it can be deleted any time. |
| Oracle Always Free (not chosen) | 0 | Capacity lottery, idle reclaim, arm64 images needed. |
| Domain | 0 extra | A subdomain of a domain you already own, with one wildcard DNS record. |
| GitHub Actions | 0 (public repository) | |
| Argo CD, k3s, cert-manager | 0 | |

Prices were gathered on 2026-12-23 from public pages and third-party summaries. Verify before buying.

## 6. Security and governance

- No cluster credential in GitHub. Argo CD holds read access to the repository (a deploy key or token, scoped to read).
- Secrets cannot live in Git as plain text. Sealed Secrets encrypts them for one cluster, so only encrypted files are
  committed. Back up the controller's sealing key, or a rebuilt cluster cannot read old secrets.
- The repository is public: no real secret, customer data or internal hostname goes in it, sealed or not.
- Argo CD UI behind SSO or kept private; never exposed with the default admin password.
- GHCR images: public, so no image pull secret is needed.
- Production overlay changes need review by the security owner (existing CODEOWNERS rule for `deploy/**`).
- The audit trail comes for free: commit history, pull request approvals, Argo sync history, image digests.

## 7. Build in small steps

1. Cluster: host, k3s, domain and DNS, cert-manager, ingress, shared services, backups. Stack runs by hand
   with `kubectl apply -k` for staging (this is parked item 1 in `docs/TODO.md`, with the same learning).
2. Image publishing check in CI (x86 only, so nothing new to build).
3. Argo CD install, the two Applications, PreSync migration hooks. Staging syncs from Git.
4. CI commits staging digests. Smoke check runs after sync.
5. Promoter workflow and production pull request flow, with rollback by revert. Update `docs/runbooks/deploy.md`.
6. Demo hardening: seed data and reset command, a short "show the audit trail" script, restore drill.

Each step ends with a check you can watch, and nothing is pushed or committed without your go-ahead.

## 8. Risks

- Hetzner price changes again; billing is hourly, so we can resize or leave. Backups still go off the server (task 1.12).
- The deploy workflow and manifests have never run on a real cluster. Expect small fixes (parked item 1).
- Moving from ingress-nginx to Traefik touches the ingress manifest, one NetworkPolicy and the runbook (section 4).
- One node is a single point of failure. Acceptable for a demo; say so in the demo.
- Backups only count after a restore has been tried.

## 9. Open questions

Settled on 2026-12-23: secrets (Sealed Secrets), sign-in (Dex), production promotion (pull request, then automatic sync),
`not_before` (dropped for now), repository (public).

Also settled: the domain is a subdomain of one you already own; ingress is Traefik (ingress-nginx is retired); the
Sealed Secrets key backup goes in your password manager (you export it once, I never see it).

Also settled: Postgres is a plain StatefulSet with a `pg_dump` CronJob. I get no access to the machine or your cloud
account: I give you the commands and you paste back the output.

Still open:
1. Which domain, and where its DNS is managed (needed at task 1.2).

## 10. Step 1 in detail: a cluster running staging by hand

Done when: staging is reachable over HTTPS, a demo user can sign in and create an invoice, the migration Jobs ran,
the policies block what they should, a forced bad rollout rolls back, and a backup has been restored.

| # | Task | Who |
|---|---|---|
| 1.1 | Create the Hetzner account and the CX33 server, with a firewall for ports 80, 443 and SSH. Checklist: `step1-hetzner-checklist.md`. | You |
| 1.2 | Add one wildcard DNS record under your subdomain, pointing at the machine's address. | You |
| 1.3 | Install k3s with Traefik. Check the node is Ready and policies are enforced. | Me, with you |
| 1.4 | Install cert-manager and a Let's Encrypt issuer (HTTP-01 per host). | Me |
| 1.5 | Install the shared services in their namespaces: Postgres (one database and role per service), NATS with JetStream, the OTel collector, a mail catch-all (Mailpit, so demo emails are visible), and Dex with demo users. | Me |
| 1.6 | Install Sealed Secrets. You export the sealing key and store it in your password manager. | Me, then you |
| 1.7 | Change the manifests for Traefik, set the staging hostnames in the overlay (a reviewed change), and seal the secrets. | Me |
| 1.8 | Check the published images are linux/amd64 and pull on the server (replaces the multi-arch task). | Me |
| 1.9 | Apply `overlays/staging` by hand with `kubectl apply -k`. Check migration Jobs, rollout, smoke check. | Me |
| 1.10 | Run the browser journey suite against the staging address. | Me |
| 1.11 | Prove: forced bad digest rolls back; NetworkPolicy allowed edges work and others are blocked. | Me |
| 1.12 | Backup and restore drill for Postgres. Replace the "have not been run" notes in `docs/runbooks/deploy.md` with what we learned. | Me |

Nothing is committed or pushed without your go-ahead. I never type your passwords or handle your account keys.

## 11. Status: code first, host later (2026-12-23)

Done in the repository, uncommitted: Ingress uses class `traefik` with no controller annotations; the NetworkPolicy
allows the `traefik` namespace; the four migration Jobs carry Argo CD PreSync hook annotations; `deploy/argocd/` holds the
project and the two Applications. Checked only for YAML syntax (no kustomize or cluster on this machine).

Also done, checked with actionlint and `make k8s-check` (not run on GitHub): `scripts/deploy/set-digests.sh`, the CI `stage`
job (commits staging digests to main), and `.github/workflows/promote.yml` (opens the production pull request). Old `deploy.yml` kept until Argo CD is proven.
The promoter cannot see Argo CD health (no cluster access from Actions), so a person checks staging before running it.

Platform layer done (`deploy/platform/`, `deploy/argocd/platform/`): Traefik, cert-manager, Sealed Secrets and NATS as pinned Helm
Applications (each rendered with `helm template` to check the values); Postgres, Mailpit, OTel collector (logs only) and the Let's
Encrypt issuer as manifests (kustomize and kubeconform pass). Not run on a cluster.

Still to do: Dex (needs the domain), Postgres backups off the cluster (needs the cloud), a telemetry store, Argo CD's own install,
retiring `deploy.yml`. Needs a host: everything in section 10, task 1.1 onwards.
A managed cloud (GKE, EKS, AKS) changes only the platform layer: storage class, load balancer, and its own control-plane cost.
`step1-hetzner-checklist.md` stays as one option for the host.
