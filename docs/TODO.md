# To do later

Parked work, written so any person or agent can pick an item up cold. Nothing here is started.
Pick one only when the owner asks. Do not commit or push without their go-ahead.

State when this was written (2026-12-22): `main` is green on GitHub CI (tests, gosec, gitleaks, k8s-check,
integration, all six images, digests). The browser suite passes 47 of 47 on the local Compose stack.

Rules that apply to every item (see also `docs/BUILD-BRIEF.md`):
- No hard-coded values; settings come from environment or config files.
- No workarounds or database forcing to make a check pass. If blocked, stop and say what blocks it.
- Go is not installed on the host. Run it with `GO_NETWORK=host scripts/go-container.sh go ...`.
- The local stack is `make up`; browser tests are in `tests/e2e` (see its README for the environment variables).

---

## 1. Test the deploy workflow on a throwaway local cluster

**Why:** `.github/workflows/deploy.yml` and `docs/runbooks/deploy.md` have only been linted (`actionlint`) and
the manifests only validated offline (`make k8s-check`). Nothing has run against a real cluster, so expect small
fixes on the first real run. The NetworkPolicies (default deny) have also never run on a network plugin that enforces them.

**What to cover:**
- Apply order: migration Jobs run and finish first, then the rest.
- Rollout waits, then the smoke check.
- Rollback when the rollout or smoke check fails (force a failure on purpose, for example a bad image digest).
- The `not_before` wait: input must be UTC and end in `Z`; check a future time waits and a malformed one is refused.
- The environment approval gate, and that `production` refuses a commit with no successful `staging` deployment.
- NetworkPolicies: the allowed edges work (gateway to services, services to Postgres and NATS, collections to dispute
  only on the rehearsal branch) and everything else is blocked. The default `kind` network plugin does not enforce
  policies; use a cluster with one that does (for example install Calico or Cilium).

**How (suggested):**
1. Create a `kind` cluster with an enforcing network plugin. Install an ingress controller.
2. Provide the shared services the runbook lists (Postgres with a database and role per service, NATS with
   JetStream, an OTel collector, an SMTP relay) and the secrets listed in `docs/runbooks/deploy.md`.
   Example secret shapes: `deploy/k8s/examples/secrets.example.yaml` (test values only).
3. Load the six images into the cluster (CI publishes them to GHCR tagged with the git sha; or build locally).
4. Apply `deploy/k8s/overlays/staging` first by hand with `kubectl apply -k`, then run the workflow steps
   (or `act`) against it. The overlays use the reserved `.example` hostnames; replace them for the test.

**Done when:** a staging deploy, a forced rollback and a `not_before` wait have each run on the cluster; the policy
checks above pass; `docs/runbooks/deploy.md` has its "have not been run" note replaced with what was learned;
fixes are in a PR.

---

## 2. Re-run two unconfirmed eventbus mutation checks

**Why:** a mutation check breaks the code on purpose and expects a test to fail. If no test fails, the test
suite is missing a case. Two checks on `pkg/platform/eventbus` were started but their results were never confirmed.

**Method (from `docs/BUILD-BRIEF.md` rule 4):** copy the file into your own private folder made with `mktemp -d`
(never a shared or fixed name), apply the change, run the package tests and see them fail, restore the file and
confirm with `diff`. A break that changes nothing proves nothing.

**Check A: `SubjectMatches` in `pkg/platform/eventbus/memory.go`.**
The `>` wildcard branch is `return i == len(p)-1 && len(s) > i`. Mutate it by removing `&& len(s) > i`, then run
`GO_NETWORK=host scripts/go-container.sh go test ./pkg/platform/eventbus/...`.
Expected: `TestSubjectMatches` (in `eventbus_test.go`) fails, because `>` must match one or more tokens, so a
pattern `orders.>` must NOT match the subject `orders`. If the tests still pass, add that case to the test.

**Check B: correlation id carried in `NewEnvelope` in `pkg/platform/eventbus/envelope.go`.**
`NewEnvelope` copies the request's correlation id into the envelope's baggage so it survives the broker hop
(the block starting `if id := reqctx.CorrelationID(ctx); id != ""`). Mutate it by skipping that carry, then run
the same test command. Expected: a test fails because the envelope no longer holds the correlation id. If the
tests still pass, add a test that creates an envelope from a context holding a correlation id and asserts the id
is present on the envelope, and that a consumer sees it.

**Done when:** each mutation is shown failing (or a new test makes it fail), each file is restored and `diff`
shows no change, and `go test ./pkg/platform/eventbus/...` ends with `ok`. Report the exact commands and closing lines.

---

## 3. Merge `main` into `rehearsal/dispute-policy` before the demo

**Why:** `main` deliberately keeps the baseline gap: payment reminders go to disputed invoices. The demo story adds
the fix (a `DisputePolicy` in the collections service). The branch `rehearsal/dispute-policy` holds that finished
change so the demo can be rehearsed. It was last merged with `main` at commit `a6ee695`, so it lacks later work on
`main` (browser tests, CI fixes, the runtime-config web image, and more).

**Steps:**
1. `git fetch origin && git switch rehearsal/dispute-policy && git merge origin/main`.
2. Resolve conflicts if any. Expected hot spots: `tests/e2e/journey.spec.ts`, `scripts/demo-check-e3.sh` (the branch
   asserts post-feature behaviour, `main` asserts the baseline; keep the branch's version of those assertions).
3. Run `make test`, then `make test-integration`, then `make k8s-check`. The branch adds an extra NetworkPolicy edge
   (collections to dispute) that `k8s-check` must still accept.
4. With the stack up on the branch, run `make demo-reset && make demo-check`: e3 must show one mail sent (INV-1042,
   disputed, is suppressed), and `make test-feature` must pass.
5. Run the browser suite (`tests/e2e`). `journey.spec.ts` on this branch must assert the post-feature behaviour.

**Done when:** all of the above pass on the branch and the merge is pushed. **`main` must not change** (it must
keep the baseline gap), and the baseline test that proves the gap exists stays deleted on the branch only.

**Ask the owner before pushing the branch.**
